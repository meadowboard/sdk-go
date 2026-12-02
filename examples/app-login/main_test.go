package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is an authorization server and API that checks PKCE.
func fakeServer(t *testing.T) *httptest.Server {
	t.Helper()
	var (
		mu         sync.Mutex
		challenges = map[string]string{} // code -> code_challenge
	)
	mux := http.NewServeMux()
	// The test's "browser" calls this instead of a person signing in.
	mux.HandleFunc("/oauth/authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "cli-app" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		challenges["code-1"] = q.Get("code_challenge")
		mu.Unlock()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=code-1&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		challenge := challenges[r.PostForm.Get("code")]
		mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if challenge == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.PostForm.Get("client_id") != "cli-app" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"human","display_name":"Ada"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestRunSignsInWithPKCE(t *testing.T) {
	srv := fakeServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// The "browser" follows the authorization URL, which redirects back to
	// the app's loopback listener.
	browse := func(u string) error {
		go func() {
			res, err := http.Get(u)
			if err == nil {
				res.Body.Close()
			}
		}()
		return nil
	}
	var out bytes.Buffer
	if err := run(ctx, srv.URL+"/v1", "cli-app", browse, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != `{"kind":"human","display_name":"Ada"}` {
		t.Errorf("output = %q", got)
	}
}

func TestRunRejectsAForeignState(t *testing.T) {
	srv := fakeServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// An attacker's redirect carries a state this sign-in never issued.
	forge := func(u string) error {
		parsed, err := url.Parse(u)
		if err != nil {
			return err
		}
		redirect := parsed.Query().Get("redirect_uri")
		go func() {
			res, err := http.Get(redirect + "?code=code-1&state=forged")
			if err == nil {
				res.Body.Close()
			}
		}()
		return nil
	}
	err := run(ctx, srv.URL+"/v1", "cli-app", forge, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "state mismatch") {
		t.Fatalf("err = %v, want a state mismatch", err)
	}
}
