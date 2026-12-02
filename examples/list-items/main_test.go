package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

func TestRun(t *testing.T) {
	projectID := uuid.MustParse("0193c9e2-0000-7000-8000-000000000002")
	pages := map[string]string{
		"":   `{"items":[{"id":"0193c9e2-0000-7000-8000-000000000011","project_id":"0193c9e2-0000-7000-8000-000000000002","number":1,"title":"First","status_id":"0193c9e2-0000-7000-8000-000000000003","version":1}],"next_cursor":"p2"}`,
		"p2": `{"items":[{"id":"0193c9e2-0000-7000-8000-000000000012","project_id":"0193c9e2-0000-7000-8000-000000000002","number":2,"title":"Second","status_id":"0193c9e2-0000-7000-8000-000000000003","version":1}],"next_cursor":null}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/projects/"+projectID.String()+"/items" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(pages[r.URL.Query().Get("cursor")]))
	}))
	defer srv.Close()

	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(context.Background(), c, projectID, &out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "#1\tFirst\n#2\tSecond\n"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}
