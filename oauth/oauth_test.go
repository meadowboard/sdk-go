package oauth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"
	"golang.org/x/oauth2"
)

func TestEndpoint(t *testing.T) {
	tests := []struct {
		base, auth, token string
		wantErr           bool
	}{
		{base: "https://example.meadowboard.com/v1", auth: "https://example.meadowboard.com/oauth/authorize", token: "https://example.meadowboard.com/oauth/token"},
		{base: "http://localhost:8080/v1/", auth: "http://localhost:8080/oauth/authorize", token: "http://localhost:8080/oauth/token"},
		{base: "/v1", wantErr: true},
		{base: "://bad", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.base, func(t *testing.T) {
			ep, err := oauth.Endpoint(tt.base)
			if tt.wantErr {
				if err == nil {
					t.Fatal("want error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if ep.AuthURL != tt.auth || ep.TokenURL != tt.token {
				t.Errorf("got %s %s", ep.AuthURL, ep.TokenURL)
			}
		})
	}
}

// server is a minimal API plus token endpoint.
func server(t *testing.T, tokenRequests *atomic.Int32, gotForm *url.Values, gotAPIAuth *string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		tokenRequests.Add(1)
		user, pass, _ := r.BasicAuth()
		_ = r.ParseForm()
		*gotForm = r.PostForm
		gotForm.Set("basic_user", user)
		gotForm.Set("basic_pass", pass)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at-1", "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		*gotAPIAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestClientCredentialsAuthenticatesRequests(t *testing.T) {
	var tokenRequests atomic.Int32
	var form url.Values
	var apiAuth string
	srv := server(t, &tokenRequests, &form, &apiAuth)

	cfg, err := oauth.ClientCredentials(srv.URL+"/v1", "agent-1", "s3cret", "items:read", "items:write")
	if err != nil {
		t.Fatal(err)
	}
	c, err := meadowboard.New(srv.URL+"/v1", meadowboard.WithTokenSource(oauth.TokenSource(cfg.TokenSource(context.Background()))))
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := c.GetMeWithResponse(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	if apiAuth != "Bearer at-1" {
		t.Errorf("Authorization = %q", apiAuth)
	}
	if n := tokenRequests.Load(); n != 1 {
		t.Errorf("token requests = %d, want 1 (token should be cached)", n)
	}
	if form.Get("grant_type") != "client_credentials" || form.Get("scope") != "items:read items:write" {
		t.Errorf("form = %v", form)
	}
	if form.Get("basic_user") != "agent-1" || form.Get("basic_pass") != "s3cret" {
		t.Errorf("client authentication = %q/%q, want HTTP Basic", form.Get("basic_user"), form.Get("basic_pass"))
	}
}

func TestAuthCodeWithPKCE(t *testing.T) {
	var tokenRequests atomic.Int32
	var form url.Values
	var apiAuth string
	srv := server(t, &tokenRequests, &form, &apiAuth)

	cfg, err := oauth.AuthCode(srv.URL+"/v1", "app-1", "", "https://app.example/callback", "items:read")
	if err != nil {
		t.Fatal(err)
	}
	verifier := oauth2.GenerateVerifier()
	authURL, err := url.Parse(cfg.AuthCodeURL("state-1", oauth2.S256ChallengeOption(verifier)))
	if err != nil {
		t.Fatal(err)
	}
	q := authURL.Query()
	if !strings.HasSuffix(authURL.Path, "/oauth/authorize") || q.Get("code_challenge_method") != "S256" ||
		q.Get("code_challenge") == "" || q.Get("client_id") != "app-1" || q.Get("state") != "state-1" {
		t.Errorf("authorization URL = %s", authURL)
	}

	tok, err := cfg.Exchange(context.Background(), "code-1", oauth2.VerifierOption(verifier))
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken != "at-1" {
		t.Errorf("access token = %q", tok.AccessToken)
	}
	if form.Get("code_verifier") != verifier || form.Get("client_id") != "app-1" || form.Get("basic_user") != "" {
		t.Errorf("public client token request = %v", form)
	}
}
