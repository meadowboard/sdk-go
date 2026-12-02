// Package meadowboard is the Go client for the Meadowboard API.
//
// Client embeds the client generated from the pinned specs release, so every
// API operation is available as a method, for example GetItemWithResponse.
// The wrapper adds authentication, a User-Agent and RFC 9457 error handling.
//
//	c, err := meadowboard.New("https://example.meadowboard.com/v1",
//		meadowboard.WithToken(token))
//	res, err := c.GetItemWithResponse(ctx, itemID)
//	if err == nil {
//		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
//	}
package meadowboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// DefaultUserAgent is sent with every request unless WithUserAgent overrides it.
const DefaultUserAgent = "meadowboard-sdk-go"

// TokenSource supplies a bearer token for each request. Implementations must
// be safe for concurrent use and should cache and refresh tokens themselves.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// TokenSourceFunc adapts a function to the TokenSource interface.
type TokenSourceFunc func(ctx context.Context) (string, error)

// Token calls f(ctx).
func (f TokenSourceFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

// StaticToken returns a TokenSource that always returns token.
func StaticToken(token string) TokenSource {
	return TokenSourceFunc(func(context.Context) (string, error) { return token, nil })
}

// Client is a Meadowboard API client. It is safe for concurrent use.
type Client struct {
	*gen.ClientWithResponses
}

type config struct {
	httpClient  gen.HttpRequestDoer
	tokenSource TokenSource
	userAgent   string
}

// Option configures a Client.
type Option func(*config)

// WithHTTPClient sets the HTTP client used for requests. The default is
// http.DefaultClient.
func WithHTTPClient(doer gen.HttpRequestDoer) Option {
	return func(c *config) { c.httpClient = doer }
}

// WithToken authenticates every request with a fixed bearer token.
func WithToken(token string) Option {
	return WithTokenSource(StaticToken(token))
}

// WithTokenSource authenticates every request with a token from ts.
func WithTokenSource(ts TokenSource) Option {
	return func(c *config) { c.tokenSource = ts }
}

// WithUserAgent sets the User-Agent header. Agents and apps should identify
// themselves, for example "triage-bot/1.2 meadowboard-sdk-go".
func WithUserAgent(ua string) Option {
	return func(c *config) { c.userAgent = ua }
}

// New returns a client for the API at baseURL, which includes the version
// prefix, for example "https://example.meadowboard.com/v1".
func New(baseURL string, opts ...Option) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("meadowboard: base URL is required")
	}
	cfg := config{httpClient: http.DefaultClient, userAgent: DefaultUserAgent}
	for _, opt := range opts {
		opt(&cfg)
	}

	editor := func(ctx context.Context, req *http.Request) error {
		req.Header.Set("User-Agent", cfg.userAgent)
		if cfg.tokenSource == nil {
			return nil
		}
		token, err := cfg.tokenSource.Token(ctx)
		if err != nil {
			return fmt.Errorf("meadowboard: get token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		return nil
	}

	inner, err := gen.NewClientWithResponses(baseURL,
		gen.WithHTTPClient(cfg.httpClient),
		gen.WithRequestEditorFn(editor),
	)
	if err != nil {
		return nil, fmt.Errorf("meadowboard: %w", err)
	}
	return &Client{ClientWithResponses: inner}, nil
}
