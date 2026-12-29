package apptools

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/meadowboard/sdk-go/webhooks"
)

const callID = "0193c9e2-0000-7000-8000-000000000001"

var key = []byte("a signing key made for this test")

func newHandler(t *testing.T, tool Tool) *Handler {
	t.Helper()
	v, err := webhooks.NewVerifier(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return &Handler{Verifier: v, BaseURL: "http://unused.example/v1", Tools: map[string]Tool{"greet": tool}, Logger: slog.New(slog.DiscardHandler)}
}

func post(h http.Handler, id, body string) *httptest.ResponseRecorder {
	ts := fmt.Sprint(time.Now().Unix())
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	r := httptest.NewRequest(http.MethodPost, "/tools", strings.NewReader(body))
	r.Header.Set(webhooks.HeaderID, id)
	r.Header.Set(webhooks.HeaderTimestamp, ts)
	r.Header.Set(webhooks.HeaderSignature, "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func body(tool, extra string) string {
	return `{"call_id":"` + callID + `","tool":"` + tool + `","arguments":{"name":"Ada"},` +
		`"actor_id":"0193c9e2-0000-7000-8000-0000000000a1","on_behalf_of_actor_id":"0193c9e2-0000-7000-8000-0000000000a2"` + extra + `}`
}

func TestHandler_AnswersACallWithTheCallersClient(t *testing.T) {
	var auth string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer api.Close()
	h := newHandler(t, func(ctx context.Context, c *Call) (*Result, error) {
		var args struct{ Name string }
		if err := c.Decode(&args); err != nil {
			return nil, err
		}
		if c.ActorID == uuid.Nil || c.OnBehalfOfID == uuid.Nil {
			t.Errorf("call = %+v", c)
		}
		client, err := c.Client()
		if err != nil {
			return nil, err
		}
		if _, err := client.GetMeWithResponse(ctx); err != nil {
			return nil, err
		}
		return &Result{Text: "Hello " + args.Name, Structured: map[string]any{"name": args.Name},
			Links: []Link{{URI: "https://example.com/ada", Name: "Ada"}}}, nil
	})
	h.BaseURL = api.URL + "/v1"
	// The app's own token must never win over the call's.
	h.Options = []meadowboard.Option{meadowboard.WithToken("own")}

	w := post(h, callID, body("greet", `,"access_token":"mbc_x"`))
	want := `{"content":[{"type":"text","text":"Hello Ada"},{"type":"resource_link","uri":"https://example.com/ada","name":"Ada"}],"structuredContent":{"name":"Ada"},"isError":false}`
	if w.Code != 200 || w.Body.String() != want {
		t.Errorf("answer = %d %s\nwant %s", w.Code, w.Body, want)
	}
	if auth != "Bearer mbc_x" {
		t.Errorf("Authorization = %q", auth)
	}
}

func TestHandler_RefusesWhatIsNotASignedCall(t *testing.T) {
	h := newHandler(t, func(context.Context, *Call) (*Result, error) {
		t.Error("the tool ran")
		return &Result{}, nil
	})
	for name, c := range map[string]struct {
		w    *httptest.ResponseRecorder
		want int
	}{
		"another id signed":   {post(h, "0193c9e2-0000-7000-8000-000000000002", body("greet", "")), 400},
		"a webhook delivery":  {post(h, callID, `{"id":"`+callID+`","type":"item.created"}`), 400},
		"not JSON":            {post(h, callID, `nope`), 400},
		"larger than allowed": {post(h, callID, strings.Repeat(" ", maxBody+1)), 400},
	} {
		if c.w.Code != c.want {
			t.Errorf("%s: %d, want %d", name, c.w.Code, c.want)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tools", strings.NewReader(body("greet", ""))))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("unsigned: %d, want 401", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tools", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d, want 405", w.Code)
	}
}

func TestHandler_ExplainsErrorsWithoutInternals(t *testing.T) {
	const failed = "The app couldn't finish this call. Try again later."
	for name, c := range map[string]struct {
		tool string
		err  error
		want string
	}{
		"own":           {"greet", fmt.Errorf("wrapped: %w", &Error{Message: "No such file.", ReasonKey: "files.not_found"}), "No such file. (files.not_found)"},
		"problem":       {"greet", &meadowboard.Problem{Status: 404, ReasonKey: "item.not_found"}, "Rejected: item.not_found."},
		"server error":  {"greet", &meadowboard.Problem{Status: 503, ReasonKey: "server.unavailable"}, failed},
		"rejected":      {"greet", &mutations.ResultError{Status: mutations.Rejected, ReasonKey: "agent.paused"}, "Rejected: agent.paused."},
		"conflict":      {"greet", &mutations.ResultError{Status: mutations.Conflict}, "Rejected: the item changed in the meantime."},
		"internal":      {"greet", errors.New("dial postgres://user:secret@db"), failed},
		"no result":     {"greet", nil, failed},
		"unknown tool":  {"other", nil, "The app has no such tool. (app_tool.not_found)"},
		"without token": {"greet", ErrNoAccess, failed},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHandler(t, func(context.Context, *Call) (*Result, error) { return nil, c.err })
			w := post(h, callID, body(c.tool, ""))
			var got toolResult
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if !got.IsError || len(got.Content) != 1 || got.Content[0].Text != c.want {
				t.Errorf("got %+v, want %q", got, c.want)
			}
		})
	}
}

func TestCall_ClientNeedsAToken(t *testing.T) {
	h := newHandler(t, func(_ context.Context, c *Call) (*Result, error) {
		if _, err := c.Client(); !errors.Is(err, ErrNoAccess) {
			t.Errorf("err = %v, want ErrNoAccess", err)
		}
		return &Result{Text: "ok"}, nil
	})
	if w := post(h, callID, body("greet", "")); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}
