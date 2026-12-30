package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const project = `{"project":{"id":"0193c9e2-0000-7000-8000-000000000002","key":"APP","name":"Mobile app","visibility":"private","method":"kanban","features":[],"version":1},
"statuses":[
 {"id":"0193c9e2-0000-7000-8000-0000000000a1","project_id":"0193c9e2-0000-7000-8000-000000000002","category":"backlog","name":null,"name_key":"status.backlog","position":0,"version":1},
 {"id":"0193c9e2-0000-7000-8000-0000000000a2","project_id":"0193c9e2-0000-7000-8000-000000000002","category":"in_progress","name":"Doing","name_key":null,"position":1,"version":1},
 {"id":"0193c9e2-0000-7000-8000-0000000000a3","project_id":"0193c9e2-0000-7000-8000-000000000002","category":"done","name":null,"name_key":"status.done","position":2,"version":1}],
"labels":[{"id":"0193c9e2-0000-7000-8000-0000000000b1","project_id":"0193c9e2-0000-7000-8000-000000000002","name":"Bug","color":"red","version":1}],
"cycles":[],"releases":[],"latest_update":null}`

const file = `Title,Description,Status,Priority,Labels,Reporter
Crash on start,"Opens, then closes.",In Progress,High,bug;Crash,Ann
Offline search,,doing,2,,Bo
,no title,,,,
Old idea,,Won't do,P9,,Cy
`

func TestRun(t *testing.T) {
	var created []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/projects/0193c9e2-0000-7000-8000-000000000002":
			_, _ = w.Write([]byte(project))
		case "/v1/mutations":
			var m map[string]any
			_ = json.NewDecoder(r.Body).Decode(&m)
			created = append(created, m)
			_, _ = w.Write([]byte(`{"status":"applied","seq":1}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	projectID := uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")

	// A dry run creates nothing and says what doesn't map.
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, strings.NewReader(file), false, &out); err != nil {
		t.Fatal(err)
	}
	want := `row 2: would create "Crash on start" (no label "Crash")
row 3: would create "Offline search"
row 4: skipped, no title
row 5: would create "Old idea" (no status "Won't do", no priority "P9")
`
	if out.String() != want || len(created) != 0 {
		t.Fatalf("dry run =\n%s\nwant\n%s\nmutations: %v", out.String(), want, created)
	}

	out.Reset()
	if err := run(context.Background(), c, projectID, strings.NewReader(file), true, &out); err != nil {
		t.Fatal(err)
	}
	if len(created) != 3 || !strings.HasSuffix(out.String(), "3 items submitted to APP.\n") {
		t.Fatalf("apply = %s, mutations: %v", out.String(), created)
	}
	first := created[0]["args"].(map[string]any)
	id, _ := uuid.Parse(first["item_id"].(string))
	if created[0]["name"] != "createItem" || id.Version() != 7 || first["title"] != "Crash on start" ||
		first["body_md"] != "Opens, then closes." || first["status_id"] != "0193c9e2-0000-7000-8000-0000000000a2" ||
		first["priority"] != float64(2) || first["label_ids"].([]any)[0] != "0193c9e2-0000-7000-8000-0000000000b1" {
		t.Errorf("first item = %v", created[0])
	}
	// "doing" is the custom status's name; the old idea keeps the default.
	if second := created[1]["args"].(map[string]any); second["status_id"] != "0193c9e2-0000-7000-8000-0000000000a2" {
		t.Errorf("second item = %v", second)
	}
	if third := created[2]["args"].(map[string]any); third["status_id"] != nil || third["priority"] != nil {
		t.Errorf("third item = %v", third)
	}
}
