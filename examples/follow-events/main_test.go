package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const page = `{"events":[
 {"seq":5,"id":"0193c9e2-0000-7000-8000-000000000001","type":"item.created","schema_version":1,"occurred_at":"2026-12-02T17:50:00Z","actor":{"id":"0193c9e2-0000-7000-8000-000000000002","kind":"agent","display_name":"triage-bot"},"subject":{"kind":"item"},"payload":{}},
 {"seq":6,"id":"0193c9e2-0000-7000-8000-000000000003","type":"item.updated","schema_version":1,"occurred_at":"2026-12-02T17:51:00Z","actor":{"id":"0193c9e2-0000-7000-8000-000000000004","kind":"human","display_name":"Ada"},"subject":{"kind":"item"},"payload":{}}
]}`

func TestRunResumesFromSavedCursor(t *testing.T) {
	// The server can still be handling a poll when run returns, so guard
	// the recorded cursors.
	var (
		mu     sync.Mutex
		afters []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		afters = append(afters, r.URL.Query().Get("after"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") == "4" {
			_, _ = w.Write([]byte(page))
			return
		}
		_, _ = w.Write([]byte(`{"events":[]}`))
	}))
	defer srv.Close()

	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	cursorFile := filepath.Join(t.TempDir(), "cursor")
	if err := os.WriteFile(cursorFile, []byte("4\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	err = run(ctx, &events.Feed{Client: c, PollInterval: 10 * time.Millisecond}, cursorFile, &out)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	if got, want := out.String(), "5\titem.created\ttriage-bot\n6\titem.updated\tAda\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	mu.Lock()
	if len(afters) < 2 || afters[0] != "4" || afters[1] != "6" {
		t.Errorf("after values = %v", afters)
	}
	mu.Unlock()
	saved, _ := os.ReadFile(cursorFile)
	if strings.TrimSpace(string(saved)) != "6" {
		t.Errorf("saved cursor = %q, want 6", saved)
	}
}
