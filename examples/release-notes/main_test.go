package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const project = `{"project":{"id":"0193c9e2-0000-7000-8000-000000000002","key":"APP","name":"Mobile app","visibility":"private","method":"kanban","features":["releases"],"version":1},
"releases":[
 {"id":"0193c9e2-0000-7000-8000-0000000000a1","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"1.0","description_md":"","starts_on":null,"target_on":null,"released_at":"2026-12-01T10:00:00Z","version":3},
 {"id":"0193c9e2-0000-7000-8000-0000000000a2","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"1.1","description_md":"","starts_on":null,"target_on":"2027-01-15","released_at":null,"version":1}],
"cycles":[],"labels":[],"statuses":[]}`

const doneItems = `{"items":[
 {"id":"0193c9e2-0000-7000-8000-000000000011","project_id":"0193c9e2-0000-7000-8000-000000000002","number":7,"title":"Offline search","version":4},
 {"id":"0193c9e2-0000-7000-8000-000000000012","project_id":"0193c9e2-0000-7000-8000-000000000002","number":9,"title":"Dark mode icons","version":2}],
"next_cursor":null}`

// fake serves the project and the finished items of 1.1, and records the
// mutations.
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
				OrderBy struct{ Field, Direction string } `json:"order_by"`
			}
			_ = json.NewDecoder(r.Body).Decode(&query)
			// The finished items of release 1.1, oldest first.
			if len(query.Filter.All) != 2 || query.Filter.All[0].Field != "release" ||
				query.Filter.All[0].Value[0] != "0193c9e2-0000-7000-8000-0000000000a2" ||
				query.Filter.All[1].Op != "in" || query.Filter.All[1].Value[0] != "done" ||
				query.OrderBy.Field != "status_changed_at" || query.OrderBy.Direction != "asc" {
				t.Errorf("item query = %+v", query)
			}
			_, _ = w.Write([]byte(items))
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			*mutations = append(*mutations, m)
			_, _ = w.Write([]byte(`{"status":"applied"}`))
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

var projectID = uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")

const notes = "- Offline search (APP-7)\n- Dark mode icons (APP-9)\n"

func TestRun_Prints(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, doneItems, &submitted)
	var out bytes.Buffer
	// Names match ignoring case, as the server compares them.
	if err := run(context.Background(), c, projectID, "1.1", false, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != notes {
		t.Errorf("output = %q, want %q", got, notes)
	}
	if len(submitted) != 0 {
		t.Errorf("printing submitted %v", submitted)
	}
}

func TestRun_Applies(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, doneItems, &submitted)
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, "1.1", true, &out); err != nil {
		t.Fatal(err)
	}
	if want := notes + "Saved as the description of 1.1: applied\n"; out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
	}
	if len(submitted) != 1 {
		t.Fatalf("got %d mutations, want 1", len(submitted))
	}
	m := submitted[0]
	args, _ := m["args"].(map[string]any)
	fields, _ := args["fields"].(map[string]any)
	if m["name"] != "updateRelease" || args["release_id"] != "0193c9e2-0000-7000-8000-0000000000a2" ||
		fields["description_md"] != "- Offline search (APP-7)\n- Dark mode icons (APP-9)" || len(fields) != 1 {
		t.Errorf("mutation = %v", m)
	}
}

func TestRun_NothingFinished(t *testing.T) {
	var submitted []map[string]any
	c := fake(t, `{"items":[],"next_cursor":null}`, &submitted)
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, "1.1", true, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "Nothing in 1.1 is finished yet.\n" {
		t.Errorf("output = %q", got)
	}
	if len(submitted) != 0 {
		t.Errorf("submitted %v", submitted)
	}
}

func TestRun_UnknownRelease(t *testing.T) {
	c := fake(t, doneItems, new([]map[string]any))
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, "2.0", false, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "The project has no release named 2.0.\n" {
		t.Errorf("output = %q", got)
	}
}
