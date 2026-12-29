package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const project = `{"id":"0193c9e2-0000-7000-8000-000000000002","key":"APP","name":"Mobile app","visibility":"private","method":"scrum","features":["cycles"],"version":1,
"cycles":[
 {"id":"0193c9e2-0000-7000-8000-0000000000c3","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"Sprint 3","starts_on":"2026-12-28","ends_on":"2027-01-10","version":1},
 {"id":"0193c9e2-0000-7000-8000-0000000000c1","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"Sprint 1","starts_on":"2026-11-30","ends_on":"2026-12-13","version":1},
 {"id":"0193c9e2-0000-7000-8000-0000000000c2","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"Sprint 2","starts_on":"2026-12-14","ends_on":"2026-12-27","version":1}],
"labels":[],"statuses":[]}`

const openItems = `{"items":[
 {"id":"0193c9e2-0000-7000-8000-000000000011","project_id":"0193c9e2-0000-7000-8000-000000000002","number":7,"title":"Offline search","version":4},
 {"id":"0193c9e2-0000-7000-8000-000000000012","project_id":"0193c9e2-0000-7000-8000-000000000002","number":9,"title":"Dark mode icons","version":2}],
"next_cursor":null}`

// fake serves the project and its open items, and records the mutations.
func fake(t *testing.T, items string, mutations *[]map[string]any) *meadowboard.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/projects/0193c9e2-0000-7000-8000-000000000002":
			_, _ = w.Write([]byte(project))
		case "/v1/items/query":
			var query struct {
				Filter struct {
					All []struct {
						Field, Op string
						Value     []any
					} `json:"all"`
				} `json:"filter"`
			}
			_ = json.NewDecoder(r.Body).Decode(&query)
			// The open items of the cycle that ended last.
			if len(query.Filter.All) != 2 || query.Filter.All[0].Value[0] != "0193c9e2-0000-7000-8000-0000000000c2" ||
				query.Filter.All[1].Op != "not_in" || len(query.Filter.All[1].Value) != 2 {
				t.Errorf("item query = %+v", query)
			}
			_, _ = w.Write([]byte(items))
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			*mutations = append(*mutations, m)
			status := `"applied"`
			if len(*mutations) == 2 {
				status = `"conflict"`
			}
			_, _ = w.Write([]byte(`{"status":` + status + `}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

var (
	projectID = uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")
	now       = time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
)

func TestRun_Lists(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, openItems, &submitted)
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, now, false, &out); err != nil {
		t.Fatal(err)
	}
	want := "Sprint 2 left 2 open; run with -apply to move them to Sprint 3:\n#7\tOffline search\n#9\tDark mode icons\n"
	if got := out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if len(submitted) != 0 {
		t.Errorf("listing submitted %v", submitted)
	}
}

func TestRun_Applies(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, openItems, &submitted)
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, now, true, &out); err != nil {
		t.Fatal(err)
	}
	want := "Moving 2 open items from Sprint 2 to Sprint 3:\n#7\tapplied\tOffline search\n#9\tconflict\tDark mode icons\n"
	if got := out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if len(submitted) != 2 {
		t.Fatalf("got %d mutations, want 2", len(submitted))
	}
	m := submitted[0]
	args, _ := m["args"].(map[string]any)
	fields, _ := args["fields"].(map[string]any)
	base, _ := m["base"].(map[string]any)
	if m["name"] != "updateItemFields" || args["item_id"] != "0193c9e2-0000-7000-8000-000000000011" ||
		fields["cycle_id"] != "0193c9e2-0000-7000-8000-0000000000c3" || base["item_version"] != float64(4) {
		t.Errorf("mutation = %v", m)
	}
}

func TestRun_NothingLeft(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, `{"items":[],"next_cursor":null}`, &submitted)
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, now, true, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "Sprint 2 finished everything planned in it.\n" {
		t.Errorf("output = %q", got)
	}
}

func TestCycles(t *testing.T) {
	c := fake(t, openItems, new([]map[string]any))
	for _, tc := range []struct {
		day  time.Time
		want string
	}{
		{time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), "No cycle has ended yet.\n"},
		{time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC), "No cycle comes after Sprint 3.\n"},
	} {
		var out bytes.Buffer
		if err := run(context.Background(), c, projectID, tc.day, false, &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != tc.want {
			t.Errorf("on %s: output = %q, want %q", tc.day.Format(time.DateOnly), out.String(), tc.want)
		}
	}
}
