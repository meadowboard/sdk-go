package main

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

const (
	page1 = `{"entries":[
 {"project_id":"0193c9e2-0000-7000-8000-000000000002","item_ref":"APP-7","item_title":"Offline search","worklog":{"id":"0193c9e2-0000-7000-8000-0000000000b1","item_id":"0193c9e2-0000-7000-8000-000000000011","actor_id":"0193c9e2-0000-7000-8000-0000000000c1","on_behalf_of_actor_id":null,"spent_by_actor_id":"0193c9e2-0000-7000-8000-0000000000c1","minutes":90,"spent_on":"2026-12-03","note":"Index, part 1","created_at":"2026-12-03T16:00:00Z"}}],
"next_cursor":"c2"}`
	page2 = `{"entries":[
 {"project_id":"0193c9e2-0000-7000-8000-000000000002","item_ref":"APP-9","item_title":"Dark mode, icons","worklog":{"id":"0193c9e2-0000-7000-8000-0000000000b2","item_id":"0193c9e2-0000-7000-8000-000000000012","actor_id":"0193c9e2-0000-7000-8000-0000000000c2","on_behalf_of_actor_id":null,"minutes":30,"spent_on":"2026-12-01","note":"","created_at":"2026-12-01T09:00:00Z"}}],
"next_cursor":null}`
)

func TestRun(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/v1/timesheet/entries" || q.Get("from") != "2026-12-01" || q.Get("to") != "2026-12-07" ||
			q.Get("project_id") != "0193c9e2-0000-7000-8000-000000000002" {
			t.Errorf("request = %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		if q.Get("cursor") == "c2" {
			_, _ = w.Write([]byte(page2))
			return
		}
		_, _ = w.Write([]byte(page1))
	}))
	t.Cleanup(srv.Close)
	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	from, _ := time.Parse(time.DateOnly, "2026-12-01")
	to, _ := time.Parse(time.DateOnly, "2026-12-07")
	var out bytes.Buffer
	if err := run(context.Background(), c, from, to, uuid.MustParse("0193c9e2-0000-7000-8000-000000000002"), &out); err != nil {
		t.Fatal(err)
	}
	want := "day,spent_by,item,title,minutes,note\n" +
		"2026-12-03,0193c9e2-0000-7000-8000-0000000000c1,APP-7,Offline search,90,\"Index, part 1\"\n" +
		"2026-12-01,0193c9e2-0000-7000-8000-0000000000c2,APP-9,\"Dark mode, icons\",30,\n"
	if out.String() != want {
		t.Errorf("output =\n%s\nwant\n%s", out.String(), want)
	}
}
