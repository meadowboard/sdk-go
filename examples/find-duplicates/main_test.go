package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/mutations"
)

const (
	item7   = "0193c9e2-0000-7000-8000-000000000011"
	item8   = "0193c9e2-0000-7000-8000-000000000012"
	item9   = "0193c9e2-0000-7000-8000-000000000013"
	itemOld = "0193c9e2-0000-7000-8000-000000000001"
)

func created(seq int, id string, number int, title string) string {
	b, _ := json.Marshal(map[string]any{
		"seq": seq, "id": fmt.Sprintf("0193c9e2-0000-7000-8000-%012d", seq), "type": "item.created",
		"schema_version": 1, "workspace_id": "0193c9e2-0000-7000-8000-0000000000ff",
		"occurred_at": "2026-12-02T17:50:00Z",
		"actor":       map[string]any{"id": "0193c9e2-0000-7000-8000-0000000000a1", "kind": "human"},
		"subject":     map[string]any{"kind": "item", "id": id},
		"payload":     map[string]any{"item": map[string]any{"id": id, "number": number, "title": title}},
	})
	return string(b)
}

func TestAgentProposesDuplicateLinks(t *testing.T) {
	feedPage := `{"next_after":3,"events":[` +
		created(1, item7, 7, "Login crashes on Safari") + "," +
		created(2, item8, 8, "Update the docs") + "," +
		created(3, item9, 9, "Export to CSV") + `]}`

	var (
		mu        sync.Mutex
		searched  []map[string]any
		submitted []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/sync/events":
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("after") == "0" {
				_, _ = w.Write([]byte(feedPage))
				return
			}
			_, _ = w.Write([]byte(`{"next_after":3,"events":[]}`))
		case "/v1/search/similar":
			var q map[string]any
			_ = json.NewDecoder(r.Body).Decode(&q)
			mu.Lock()
			searched = append(searched, q)
			mu.Unlock()
			switch q["item_id"] {
			case item7: // a close match
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"model":"m1","results":[{"score":0.95,"item":{"id":"` + itemOld + `","number":1,"title":"Safari login crash"}}]}`))
			case item8: // nothing close enough
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"model":"m1","results":[]}`))
			default: // no embedding provider
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"title":"Unavailable","reason_key":"search.embeddings_unavailable"}`))
			}
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			submitted = append(submitted, m)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"applied","seq":10}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var out bytes.Buffer
	a := &agent{
		client:   c,
		feed:     &events.Feed{Client: c, PollInterval: 10 * time.Millisecond},
		submit:   &mutations.Submitter{Client: c},
		minScore: 0.9,
		log:      &out,
	}
	if err := a.run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	want := "#7: proposed as a duplicate of #1 (0.95)\n#9: similarity search unavailable, skipped\n"
	if got := out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(searched) != 3 {
		t.Fatalf("got %d searches, want 3", len(searched))
	}
	if q := searched[0]; q["limit"] != float64(1) || q["min_score"] == nil {
		t.Errorf("search = %v, want limit 1 and min_score", q)
	}
	if len(submitted) != 1 {
		t.Fatalf("got %d mutations, want 1", len(submitted))
	}
	m := submitted[0]
	args, _ := m["args"].(map[string]any)
	proposed, _ := args["mutation"].(map[string]any)
	linkArgs, _ := proposed["args"].(map[string]any)
	if m["name"] != "createProposal" || proposed["name"] != "linkItems" || proposed["version"] != float64(1) {
		t.Errorf("mutation = %v", m)
	}
	if linkArgs["from_item_id"] != item7 || linkArgs["to_item_id"] != itemOld || linkArgs["kind"] != "duplicates" {
		t.Errorf("linkItems args = %v", linkArgs)
	}
	if args["rationale_md"] == nil || args["proposal_id"] == nil {
		t.Errorf("proposal = %v, want rationale_md and proposal_id", args)
	}
}
