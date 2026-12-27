package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

func TestRun(t *testing.T) {
	projectID := uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	var query struct {
		Filter struct {
			All []struct {
				Field string `json:"field"`
				Op    string `json:"op"`
				Value any    `json:"value"`
			} `json:"all"`
		} `json:"filter"`
		OrderBy struct{ Field, Direction string } `json:"order_by"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/insights/series":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["chart"] != "cycle_time" || body["interval"] != "week" || body["to"] != "2026-12-20" || body["from"] != "2026-09-28" {
				t.Errorf("insight query = %v", body)
			}
			_, _ = w.Write([]byte(`{"chart":"cycle_time","interval":"week","measure":"count","time_zone":"UTC","items":9,"points":[],"summary":{"completed":9,"p50_hours":30,"p85_hours":120}}`))
		case "/v1/items/query":
			_ = json.NewDecoder(r.Body).Decode(&query)
			_, _ = w.Write([]byte(`{"items":[{"id":"0193c9e2-0000-7000-8000-000000000011","project_id":"0193c9e2-0000-7000-8000-000000000002","number":7,"title":"Migrate the billing exports","status_id":"0193c9e2-0000-7000-8000-000000000003","status_changed_at":"2026-12-08T12:00:00Z","version":1}],"next_cursor":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, now, &out); err != nil {
		t.Fatal(err)
	}
	want := "85% of the work finished in the last 12 weeks took 5d or less. Taking longer:\n#7\t12d\tMigrate the billing exports\n"
	if got := out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	// Items in progress or in review since before five days ago, oldest first.
	if len(query.Filter.All) != 3 || query.Filter.All[2].Field != "status_changed_at" || query.Filter.All[2].Value != "2026-12-15T12:00:00Z" ||
		query.OrderBy.Field != "status_changed_at" || query.OrderBy.Direction != "asc" {
		t.Errorf("item query = %+v", query)
	}
}

func TestRun_NothingFinished(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"chart":"cycle_time","interval":"week","measure":"count","time_zone":"UTC","items":0,"points":[],"summary":{"completed":0,"p50_hours":null,"p85_hours":null}}`))
	}))
	defer srv.Close()
	c, _ := meadowboard.New(srv.URL + "/v1")
	var out bytes.Buffer
	if err := run(context.Background(), c, uuid.New(), time.Now(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "No work finished") {
		t.Errorf("output = %q", out.String())
	}
}
