package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRun(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		if id, secret, ok := r.BasicAuth(); !ok || id != "agent-1" || secret != "s3cret" {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at-1","token_type":"Bearer","expires_in":3600}`))
	})
	mux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer at-1" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"agent","display_name":"triage-bot"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	var out bytes.Buffer
	if err := run(context.Background(), srv.URL+"/v1", "agent-1", "s3cret", &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "{\"kind\":\"agent\",\"display_name\":\"triage-bot\"}\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}

	if err := run(context.Background(), srv.URL+"/v1", "agent-1", "wrong", &out); err == nil {
		t.Error("want error for wrong secret")
	}
}
