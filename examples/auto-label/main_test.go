package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/mutations"
)

const feedPage = `{"next_after":3,"events":[
 {"seq":1,"id":"0193c9e2-0000-7000-8000-000000000001","type":"item.created","schema_version":1,"workspace_id":"0193c9e2-0000-7000-8000-0000000000ff","occurred_at":"2026-12-02T17:50:00Z","actor":{"id":"0193c9e2-0000-7000-8000-0000000000a1","kind":"human"},"subject":{"kind":"item","id":"0193c9e2-0000-7000-8000-000000000011"},
  "payload":{"item":{"id":"0193c9e2-0000-7000-8000-000000000011","number":7,"title":"App crashes on login"}}},
 {"seq":2,"id":"0193c9e2-0000-7000-8000-000000000002","type":"item.created","schema_version":1,"workspace_id":"0193c9e2-0000-7000-8000-0000000000ff","occurred_at":"2026-12-02T17:51:00Z","actor":{"id":"0193c9e2-0000-7000-8000-0000000000a1","kind":"human"},"subject":{"kind":"item","id":"0193c9e2-0000-7000-8000-000000000012"},
  "payload":{"item":{"id":"0193c9e2-0000-7000-8000-000000000012","number":8,"title":"Update the docs"}}},
 {"seq":3,"id":"0193c9e2-0000-7000-8000-000000000003","type":"item.teleported","schema_version":1,"workspace_id":"0193c9e2-0000-7000-8000-0000000000ff","occurred_at":"2026-12-02T17:52:00Z","actor":{"id":"0193c9e2-0000-7000-8000-0000000000a1","kind":"human"},"subject":{"kind":"item","id":"0193c9e2-0000-7000-8000-000000000012"},"payload":{}}
]}`

func TestAgentLabelsMatchingItems(t *testing.T) {
	labelID := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000b1")
	var (
		mu        sync.Mutex
		submitted []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/sync/events":
			if r.URL.Query().Get("after") == "0" {
				_, _ = w.Write([]byte(feedPage))
				return
			}
			_, _ = w.Write([]byte(`{"next_after":3,"events":[]}`))
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			submitted = append(submitted, m)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"status":"proposed","proposal_id":"0193c9e2-0000-7000-8000-0000000000c1"}`))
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
		feed:    &events.Feed{Client: c, PollInterval: 10 * time.Millisecond},
		submit:  &mutations.Submitter{Client: c},
		labelID: labelID,
		keyword: "CRASH",
		log:     &out,
	}
	if err := a.run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}

	if got, want := out.String(), "#7 App crashes on login: proposed\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(submitted) != 1 {
		t.Fatalf("got %d mutations, want 1", len(submitted))
	}
	m := submitted[0]
	args, _ := m["args"].(map[string]any)
	if m["name"] != "addLabel" || args["item_id"] != "0193c9e2-0000-7000-8000-000000000011" || args["label_id"] != labelID.String() {
		t.Errorf("mutation = %v", m)
	}
}
