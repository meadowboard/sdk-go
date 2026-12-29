// Package apptools answers calls of an app's MCP tools.
//
// An app declares its tools in its manifest (mcp_tools). When an agent calls
// one, the Meadowboard server posts a signed call to the tool's endpoint. A
// Handler verifies the signature, runs the matching Tool and writes its
// Result as an MCP tool result.
//
// A tool that reads or changes workspace data sets act_for_caller in the
// manifest. Its calls carry a short-lived token, and Call.Client returns a
// client that uses it: it sees exactly what the caller sees, and its changes
// are reviewed as the caller's would be. Never answer a call from the app's
// own client, which may see more than the caller. See
// specs/app-manifest.md in meadowboard/server.
package apptools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/meadowboard/sdk-go/webhooks"
)

const (
	// maxBody bounds a call's body.
	maxBody = 1 << 20
	// timeout ends a call just before the server stops waiting for it.
	timeout = 28 * time.Second
)

// Tool answers one tool's calls. The caller sees the message of an *Error, a
// *meadowboard.Problem or a *mutations.ResultError. Any other error is
// logged and the caller is only told that the call failed.
type Tool func(ctx context.Context, c *Call) (*Result, error)

// Call is one call of a tool. Its arguments match the tool's input_schema,
// but what they say is untrusted.
type Call struct {
	ID        uuid.UUID
	Tool      string
	Arguments json.RawMessage
	// ActorID is the caller, usually an agent, and OnBehalfOfID the person
	// it acts for. OnBehalfOfID is uuid.Nil when the call names nobody.
	ActorID      uuid.UUID
	OnBehalfOfID uuid.UUID

	client *meadowboard.Client
}

// Decode reads the arguments into v.
func (c *Call) Decode(v any) error {
	if err := json.Unmarshal(c.Arguments, v); err != nil {
		return &Error{Message: "The arguments are invalid.", ReasonKey: "app_tool.args_invalid"}
	}
	return nil
}

// ErrNoAccess means that a call carries no token: its tool doesn't set
// act_for_caller, or the server is too old to support it.
var ErrNoAccess = errors.New("apptools: the call has no access token; does the tool set act_for_caller?")

// Client returns a client that acts for the caller. It works until shortly
// after the call, so don't keep it.
func (c *Call) Client() (*meadowboard.Client, error) {
	if c.client == nil {
		return nil, ErrNoAccess
	}
	return c.client, nil
}

// Result is a tool's answer.
type Result struct {
	// Text is what the agent reads.
	Text string
	// Structured is the same answer as data. It must encode to a JSON
	// object, or be nil.
	Structured any
	// Links are resources the answer points to.
	Links []Link
}

// Link is a resource_link of a Result.
type Link struct {
	URI         string
	Name        string
	Description string
}

// Error is a failure the caller is told about.
type Error struct {
	// Message says what went wrong, in a sentence.
	Message string
	// ReasonKey is a stable key for it. It may be empty.
	ReasonKey string
}

func (e *Error) Error() string { return e.Message }

// Handler serves the calls of an app's tools. Several tools can share one
// endpoint.
type Handler struct {
	// Verifier holds the app's signing secret.
	Verifier *webhooks.Verifier
	// BaseURL is the API that Call.Client talks to, such as
	// "https://example.meadowboard.com/v1".
	BaseURL string
	// Options configure Call.Client, for example its user agent.
	Options []meadowboard.Option
	// Tools are the tools by their name in the manifest.
	Tools map[string]Tool
	// FailedMessage tells the caller that a call failed for a reason only
	// the log has. The default is in English.
	FailedMessage string
	// Logger defaults to slog.Default.
	Logger *slog.Logger
}

type block struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	URI         string `json:"uri,omitempty"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

type toolResult struct {
	Content           []block `json:"content"`
	StructuredContent any     `json:"structuredContent,omitempty"`
	IsError           bool    `json:"isError"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	id, err := h.Verifier.Verify(r.Header, body)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var in struct {
		CallID       uuid.UUID       `json:"call_id"`
		Tool         string          `json:"tool"`
		Arguments    json.RawMessage `json:"arguments"`
		ActorID      uuid.UUID       `json:"actor_id"`
		OnBehalfOfID *uuid.UUID      `json:"on_behalf_of_actor_id"`
		AccessToken  string          `json:"access_token"`
	}
	// The signed id must be the call's, so that a webhook delivery signed
	// with the same secret can't pass for a call.
	if json.Unmarshal(body, &in) != nil || in.CallID == uuid.Nil || in.CallID.String() != id || in.Tool == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	call := &Call{ID: in.CallID, Tool: in.Tool, Arguments: in.Arguments, ActorID: in.ActorID}
	if in.OnBehalfOfID != nil {
		call.OnBehalfOfID = *in.OnBehalfOfID
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	res, err := h.run(ctx, call, in.AccessToken)
	if err == nil {
		var out []byte
		if out, err = encode(res); err == nil {
			write(w, out)
			return
		}
	}
	out, _ := json.Marshal(toolResult{Content: []block{{Type: "text", Text: h.explain(ctx, call, err)}}, IsError: true})
	write(w, out)
}

func (h *Handler) run(ctx context.Context, call *Call, token string) (*Result, error) {
	tool, ok := h.Tools[call.Tool]
	if !ok {
		return nil, &Error{Message: "The app has no such tool.", ReasonKey: "app_tool.not_found"}
	}
	if token != "" {
		opts := append(append([]meadowboard.Option{}, h.Options...), meadowboard.WithToken(token))
		c, err := meadowboard.New(h.BaseURL, opts...)
		if err != nil {
			return nil, err
		}
		call.client = c
	}
	return tool(ctx, call)
}

func encode(res *Result) ([]byte, error) {
	if res == nil {
		return nil, errors.New("apptools: the tool returned no result")
	}
	out := toolResult{Content: []block{{Type: "text", Text: res.Text}}, StructuredContent: res.Structured}
	for _, l := range res.Links {
		out.Content = append(out.Content, block{Type: "resource_link", URI: l.URI, Name: l.Name, Description: l.Description})
	}
	return json.Marshal(out)
}

func write(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

// explain is an error as the caller sees it: a sentence and the reason key.
func (h *Handler) explain(ctx context.Context, call *Call, err error) string {
	var (
		own      *Error
		problem  *meadowboard.Problem
		mutation *mutations.ResultError
	)
	switch {
	case errors.As(err, &own):
		return sentence(own.Message, own.ReasonKey)
	case errors.As(err, &mutation) && mutation.ReasonKey != "":
		return "Rejected: " + mutation.ReasonKey + "."
	case errors.As(err, &mutation):
		return "Rejected: the item changed in the meantime."
	case errors.As(err, &problem) && problem.Status < 500 && problem.ReasonKey != "":
		return "Rejected: " + problem.ReasonKey + "."
	}
	logger := h.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.ErrorContext(ctx, "apptools: a tool call failed", "tool", call.Tool, "call", call.ID, "error", err)
	if h.FailedMessage != "" {
		return h.FailedMessage
	}
	return "The app couldn't finish this call. Try again later."
}

func sentence(message, reasonKey string) string {
	if reasonKey == "" {
		return message
	}
	return message + " (" + reasonKey + ")"
}
