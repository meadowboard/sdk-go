package extsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

var (
	self      = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a0")
	human     = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a1")
	projectID = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000b1")
	backlog   = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c1")
	todo      = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c2")
	doing     = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c3")
	done      = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c4")
	cancelled = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000c5")
	itemID    = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000d1")

	t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
)

// fakeServer is the part of the Meadowboard API the Syncer uses.
type fakeServer struct {
	mu        sync.Mutex
	items     map[uuid.UUID]gen.Item
	mutations []map[string]any
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := strings.TrimPrefix(r.URL.Path, "/v1")
	switch {
	case path == "/me":
		fmt.Fprintf(w, `{"actor":{"id":%q,"display_name":"Tracker","kind":"app"},"role":"member","scopes":[]}`, self)
	case path == "/actors":
		fmt.Fprintf(w, `{"actors":[{"id":%q,"display_name":"Ada","kind":"human","status":"active"}],"next_cursor":null}`, human)
	case path == "/projects/"+projectID.String():
		var st []gen.Status
		for i, s := range []struct {
			id  uuid.UUID
			cat gen.StatusCategory
		}{{backlog, "backlog"}, {todo, "todo"}, {doing, "in_progress"}, {done, "done"}, {cancelled, "cancelled"}} {
			// Positions out of order, to check the Syncer sorts them.
			st = append(st, gen.Status{Id: s.id, Category: s.cat, Position: 10 - i, ProjectId: projectID})
		}
		slices.Reverse(st)
		_ = json.NewEncoder(w).Encode(map[string]any{"project": map[string]any{"id": projectID}, "statuses": st})
	case strings.HasPrefix(path, "/items/"):
		id, _ := uuid.Parse(strings.TrimPrefix(path, "/items/"))
		it, ok := f.items[id]
		if !ok {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"reason_key":"item.not_found","title":"Not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"item": it, "attachments": []any{}, "links": []any{}})
	case path == "/mutations" && r.Method == http.MethodPost:
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		f.mutations = append(f.mutations, m)
		if m["name"] == "createProposal" {
			fmt.Fprintf(w, `{"status":"proposed","proposal_id":%q}`, m["args"].(map[string]any)["proposal_id"])
			return
		}
		_, _ = w.Write([]byte(`{"status":"applied","seq":1}`))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeServer) setItem(it gen.Item) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[it.Id] = it
}

// take returns and forgets the mutations submitted so far.
func (f *fakeServer) take() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.mutations
	f.mutations = nil
	return m
}

// fakeTracker is a tracker in memory.
type fakeTracker struct {
	issues   map[string]*Issue
	comments []string
	updates  int
	fail     error // returned once by the next call
	now      time.Time
	next     int
}

func (t *fakeTracker) takeFail() error {
	err := t.fail
	t.fail = nil
	return err
}

func (t *fakeTracker) Issue(_ context.Context, key string) (*Issue, error) {
	if err := t.takeFail(); err != nil {
		return nil, err
	}
	is, ok := t.issues[key]
	if !ok {
		return nil, ErrIssueNotFound
	}
	c := *is
	return &c, nil
}

func (t *fakeTracker) CreateIssue(_ context.Context, container string, s State) (*Issue, error) {
	t.next++
	key := fmt.Sprintf("%s#%d", container, t.next)
	is := &Issue{Key: key, Container: container, URL: "https://tracker.example/" + key, State: s, UpdatedAt: t.now}
	t.issues[key] = is
	c := *is
	return &c, nil
}

func (t *fakeTracker) UpdateIssue(_ context.Context, key string, s State) (*Issue, error) {
	is := t.issues[key]
	is.State = s
	is.UpdatedAt = t.now
	t.updates++
	c := *is
	return &c, nil
}

func (t *fakeTracker) AddComment(_ context.Context, key, body string) (string, error) {
	t.comments = append(t.comments, key+": "+body)
	return fmt.Sprintf("c%d", len(t.comments)), nil
}

type messages struct{}

func (messages) CommentToTracker(author, body string) string { return author + " wrote: " + body }
func (messages) CommentFromTracker(c Comment) string {
	return c.Author + " wrote on the tracker: " + c.Body
}
func (messages) Rationale(is *Issue) string { return "Changed in " + is.URL }

type fixture struct {
	srv     *fakeServer
	tracker *fakeTracker
	store   *MemoryStore
	s       *Syncer
	ctx     context.Context
}

func newFixture(t *testing.T, route Route) *fixture {
	t.Helper()
	srv := &fakeServer{items: map[uuid.UUID]gen.Item{}}
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	c, err := meadowboard.New(hs.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	route.ProjectID = projectID
	route.Container = "org/repo"
	f := &fixture{
		srv:     srv,
		tracker: &fakeTracker{issues: map[string]*Issue{}, now: t0},
		store:   &MemoryStore{},
		ctx:     context.Background(),
	}
	n := 0
	f.s = &Syncer{
		Client:        c,
		Tracker:       f.tracker,
		Store:         f.store,
		Messages:      messages{},
		Routes:        []Route{route},
		App:           "com.example.tracker",
		IssueField:    "issue",
		IssueURLField: "issue_url",
		NewID: func() (uuid.UUID, error) {
			n++
			return uuid.MustParse(fmt.Sprintf("0193c9e2-0000-7000-8000-%012d", 900+n)), nil
		},
		minBackoff: time.Millisecond,
	}
	return f
}

// linked sets up an item and an issue that are in sync.
func (f *fixture) linked(t *testing.T) {
	t.Helper()
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash", BodyMd: "Steps", StatusId: todo, Version: 3, UpdatedAt: t0})
	f.tracker.issues["org/repo#1"] = &Issue{Key: "org/repo#1", Container: "org/repo", URL: "https://tracker.example/org/repo#1",
		State: State{Title: "Crash", Body: "Steps"}, UpdatedAt: t0}
	if err := f.s.LinkItem(f.ctx, itemID, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	f.srv.take()
	f.tracker.updates = 0
}

func (f *fixture) event(t *testing.T, typ string, actor uuid.UUID, subject gen.EventSubject, at time.Time, payload map[string]any) {
	t.Helper()
	ev := events.Event{Type: typ, Actor: gen.ActorRef{Id: actor}, Subject: subject, OccurredAt: at, Payload: payload}
	if err := f.s.HandleEvent(f.ctx, ev); err != nil {
		t.Fatal(err)
	}
}

func itemSubject(id uuid.UUID) gen.EventSubject {
	p := projectID
	return gen.EventSubject{Kind: gen.EventSubjectKindItem, Id: id, ProjectId: &p}
}

func proposalSubject(id uuid.UUID) gen.EventSubject {
	return gen.EventSubject{Kind: gen.EventSubjectKindProposal, Id: id}
}

func proposed(t *testing.T, m map[string]any) (name string, args map[string]any, id uuid.UUID) {
	t.Helper()
	if m["name"] != "createProposal" {
		t.Fatalf("mutation = %v, want createProposal", m["name"])
	}
	a := m["args"].(map[string]any)
	inner := a["mutation"].(map[string]any)
	return inner["name"].(string), inner["args"].(map[string]any), uuid.MustParse(a["proposal_id"].(string))
}

func TestLinkItem_MakesTheIssueMatchTheItemAndSetsTheFields(t *testing.T) {
	f := newFixture(t, Route{})
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash", BodyMd: "Steps", StatusId: done, Version: 1})
	f.tracker.issues["org/repo#1"] = &Issue{Key: "org/repo#1", URL: "https://tracker.example/org/repo#1", State: State{Title: "old"}}

	if err := f.s.LinkItem(f.ctx, itemID, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	if got, want := f.tracker.issues["org/repo#1"].State, (State{Title: "Crash", Body: "Steps", Closed: true}); got != want {
		t.Errorf("issue = %+v, want %+v", got, want)
	}
	var keys []string
	for _, m := range f.srv.take() {
		if m["name"] != "setCustomFieldValue" {
			t.Errorf("unexpected mutation %v", m["name"])
			continue
		}
		a := m["args"].(map[string]any)
		if a["app"] != "com.example.tracker" {
			t.Errorf("app = %v", a["app"])
		}
		keys = append(keys, fmt.Sprintf("%v=%v", a["key"], a["value"]))
	}
	slices.Sort(keys)
	if want := []string{"issue=org/repo#1", "issue_url=https://tracker.example/org/repo#1"}; !slices.Equal(keys, want) {
		t.Errorf("custom fields = %v, want %v", keys, want)
	}
}

func TestItemChange_IsPushedToTheIssue(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash on login", BodyMd: "Steps", StatusId: cancelled, Version: 4})

	f.event(t, "item.updated", human, itemSubject(itemID), t0.Add(time.Minute), nil)

	want := State{Title: "Crash on login", Body: "Steps", Closed: true, NotPlanned: true}
	if got := f.tracker.issues["org/repo#1"].State; got != want {
		t.Errorf("issue = %+v, want %+v", got, want)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("mutations = %v, want none", m)
	}
	// Seeing the same event again changes nothing.
	f.tracker.updates = 0
	f.event(t, "item.updated", human, itemSubject(itemID), t0.Add(time.Minute), nil)
	if f.tracker.updates != 0 {
		t.Errorf("updated the issue again")
	}
}

func TestItemChange_LosesToANewerChangeOnTheTracker(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Mine", BodyMd: "Steps", StatusId: todo, Version: 4})
	f.tracker.issues["org/repo#1"].Title = "Theirs"
	f.tracker.issues["org/repo#1"].UpdatedAt = t0.Add(2 * time.Minute)

	f.event(t, "item.updated", human, itemSubject(itemID), t0.Add(time.Minute), nil)
	if got := f.tracker.issues["org/repo#1"].Title; got != "Theirs" {
		t.Errorf("title = %q, want the tracker's newer %q", got, "Theirs")
	}

	// And the tracker's newer change is proposed.
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	m := f.srv.take()
	if len(m) != 1 {
		t.Fatalf("got %d mutations, want 1", len(m))
	}
	if name, args, _ := proposed(t, m[0]); name != "updateItemFields" || args["fields"].(map[string]any)["title"] != "Theirs" {
		t.Errorf("proposed %s %v", name, args)
	}
}

func TestItemChange_WinsOverAnOlderChangeOnTheTracker(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Mine", BodyMd: "Steps", StatusId: todo, Version: 4, UpdatedAt: t0.Add(3 * time.Minute)})
	f.tracker.issues["org/repo#1"].Title = "Theirs"
	f.tracker.issues["org/repo#1"].UpdatedAt = t0.Add(time.Minute)

	f.event(t, "item.updated", human, itemSubject(itemID), t0.Add(3*time.Minute), nil)
	if got := f.tracker.issues["org/repo#1"].Title; got != "Mine" {
		t.Errorf("title = %q, want %q", got, "Mine")
	}
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("mutations = %v, want none", m)
	}
}

func TestIssueChange_IsProposedOnce(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Issue)
		want   string // proposed mutation
		check  func(t *testing.T, args map[string]any)
	}{
		{"title", func(is *Issue) { is.Title = "Crash on login" }, "updateItemFields", func(t *testing.T, args map[string]any) {
			if args["fields"].(map[string]any)["title"] != "Crash on login" {
				t.Errorf("args = %v", args)
			}
		}},
		{"closed", func(is *Issue) { is.Closed = true }, "setStatus", func(t *testing.T, args map[string]any) {
			if args["status_id"] != done.String() {
				t.Errorf("status = %v, want done", args["status_id"])
			}
		}},
		{"not planned", func(is *Issue) { is.Closed, is.NotPlanned = true, true }, "setStatus", func(t *testing.T, args map[string]any) {
			if args["status_id"] != cancelled.String() {
				t.Errorf("status = %v, want cancelled", args["status_id"])
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, Route{})
			f.linked(t)
			tt.change(f.tracker.issues["org/repo#1"])
			f.tracker.issues["org/repo#1"].UpdatedAt = t0.Add(time.Minute)

			if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
				t.Fatal(err)
			}
			m := f.srv.take()
			if len(m) != 1 {
				t.Fatalf("got %d mutations, want 1", len(m))
			}
			name, args, _ := proposed(t, m[0])
			if name != tt.want {
				t.Fatalf("proposed %s, want %s", name, tt.want)
			}
			tt.check(t, args)
			base := m[0]["args"].(map[string]any)["mutation"].(map[string]any)["base"]
			if v, _ := base.(map[string]any)["item_version"].(float64); v != 3 {
				t.Errorf("base = %v, want item_version 3", base)
			}

			if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
				t.Fatal(err)
			}
			if m := f.srv.take(); len(m) != 0 {
				t.Errorf("proposed again: %v", m)
			}
		})
	}
}

func TestIssueChange_ApprovedIsNotEchoed(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.tracker.issues["org/repo#1"].Title = "Crash on login"
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	_, _, pid := proposed(t, f.srv.take()[0])

	// A person approves: the change is applied with the app as actor.
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash on login", BodyMd: "Steps", StatusId: todo, Version: 4})
	f.event(t, "proposal.approved", human, proposalSubject(pid), t0.Add(time.Minute), nil)
	f.event(t, "item.updated", self, itemSubject(itemID), t0.Add(time.Minute), nil)

	if f.tracker.updates != 0 {
		t.Errorf("updated the issue %d times, want 0", f.tracker.updates)
	}
	l, _ := f.store.LinkByItem(f.ctx, itemID)
	if l.Synced.Title != "Crash on login" || l.Proposed != nil || len(l.Proposals) != 0 {
		t.Errorf("link = %+v", l)
	}
}

func TestIssueChange_RejectedKeepsMeadowboardsVersion(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.tracker.issues["org/repo#1"].Title = "Spam"
	f.tracker.issues["org/repo#1"].Body = "Edited"
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	_, _, pid := proposed(t, f.srv.take()[0])

	f.event(t, "proposal.rejected", human, proposalSubject(pid), t0.Add(time.Minute), nil)

	if got, want := f.tracker.issues["org/repo#1"].State, (State{Title: "Crash", Body: "Steps"}); got != want {
		t.Errorf("issue = %+v, want %+v", got, want)
	}
}

func TestNewIssue_IsProposedAsAnItemAndLinkedWhenApproved(t *testing.T) {
	f := newFixture(t, Route{ImportIssues: true})
	f.tracker.issues["org/repo#5"] = &Issue{Key: "org/repo#5", Container: "org/repo", URL: "https://tracker.example/org/repo#5",
		State: State{Title: "Docs", Body: "Typo"}, UpdatedAt: t0}

	if err := f.s.IssueChanged(f.ctx, "org/repo#5"); err != nil {
		t.Fatal(err)
	}
	m := f.srv.take()
	if len(m) != 1 {
		t.Fatalf("got %d mutations, want 1", len(m))
	}
	name, args, pid := proposed(t, m[0])
	if name != "createItem" || args["title"] != "Docs" || args["body_md"] != "Typo" || args["project_id"] != projectID.String() {
		t.Fatalf("proposed %s %v", name, args)
	}
	newItem := uuid.MustParse(args["item_id"].(string))

	// Not proposed twice while pending.
	if err := f.s.IssueChanged(f.ctx, "org/repo#5"); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("proposed again: %v", m)
	}

	// Approved: the item is created with the app as actor.
	f.srv.setItem(gen.Item{Id: newItem, ProjectId: projectID, Title: "Docs", BodyMd: "Typo", StatusId: backlog, Version: 1})
	f.event(t, "proposal.approved", human, proposalSubject(pid), t0, nil)
	f.event(t, "item.created", self, itemSubject(newItem), t0, nil)

	l, _ := f.store.LinkByIssue(f.ctx, "org/repo#5")
	if l == nil || l.State != Linked || l.ItemID != newItem {
		t.Fatalf("link = %+v", l)
	}
	fields := 0
	for _, m := range f.srv.take() {
		if m["name"] == "setCustomFieldValue" {
			fields++
		}
	}
	if fields != 2 {
		t.Errorf("set %d custom fields, want 2", fields)
	}
}

func TestNewIssue_RejectedIsNotProposedAgain(t *testing.T) {
	f := newFixture(t, Route{ImportIssues: true})
	f.tracker.issues["org/repo#5"] = &Issue{Key: "org/repo#5", Container: "org/repo", State: State{Title: "Spam"}}
	if err := f.s.IssueChanged(f.ctx, "org/repo#5"); err != nil {
		t.Fatal(err)
	}
	_, _, pid := proposed(t, f.srv.take()[0])
	f.event(t, "proposal.rejected", human, proposalSubject(pid), t0, nil)

	f.tracker.issues["org/repo#5"].Title = "Spam again"
	if err := f.s.IssueChanged(f.ctx, "org/repo#5"); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("proposed again: %v", m)
	}
}

func TestNewIssue_IgnoredWithoutImportOrWhenClosed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		route  Route
		closed bool
	}{
		{"no import", Route{}, false},
		{"closed", Route{ImportIssues: true}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, tt.route)
			f.tracker.issues["org/repo#5"] = &Issue{Key: "org/repo#5", Container: "org/repo", State: State{Title: "Docs", Closed: tt.closed}}
			if err := f.s.IssueChanged(f.ctx, "org/repo#5"); err != nil {
				t.Fatal(err)
			}
			if m := f.srv.take(); len(m) != 0 {
				t.Errorf("mutations = %v, want none", m)
			}
		})
	}
}

func TestNewItem_CreatesAnIssueOnlyWhenTheRouteSaysSo(t *testing.T) {
	for _, create := range []bool{false, true} {
		t.Run(fmt.Sprint(create), func(t *testing.T) {
			f := newFixture(t, Route{CreateIssues: create})
			f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "New", StatusId: backlog, Version: 1})
			f.event(t, "item.created", human, itemSubject(itemID), t0, nil)

			if got := len(f.tracker.issues); got != map[bool]int{false: 0, true: 1}[create] {
				t.Fatalf("issues = %d", got)
			}
			if !create {
				return
			}
			if is := f.tracker.issues["org/repo#1"]; is.Title != "New" {
				t.Errorf("issue = %+v", is)
			}
			if l, _ := f.store.LinkByItem(f.ctx, itemID); l == nil || l.State != Linked {
				t.Errorf("link = %+v", l)
			}
		})
	}
}

func TestComments_AreCopiedBothWaysWithoutEcho(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	commentID := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000e1")
	payload := map[string]any{"comment": map[string]any{
		"id": commentID, "item_id": itemID, "author_actor_id": human, "body_md": "Looking", "created_at": t0,
	}}

	f.event(t, "comment.created", human, gen.EventSubject{Kind: "comment", Id: commentID}, t0, payload)
	f.event(t, "comment.created", human, gen.EventSubject{Kind: "comment", Id: commentID}, t0, payload)
	if want := []string{"org/repo#1: Ada wrote: Looking"}; !slices.Equal(f.tracker.comments, want) {
		t.Errorf("tracker comments = %q, want %q", f.tracker.comments, want)
	}
	// The tracker reports the app's own comment back.
	if err := f.s.CommentAdded(f.ctx, Comment{Key: "c1", IssueKey: "org/repo#1", Author: "app", Body: "Ada wrote: Looking"}); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("echoed: %v", m)
	}

	// A comment written on the tracker.
	c := Comment{Key: "c9", IssueKey: "org/repo#1", Author: "@grace", Body: "Same here"}
	for range 2 {
		if err := f.s.CommentAdded(f.ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	m := f.srv.take()
	if len(m) != 1 || m[0]["name"] != "addComment" {
		t.Fatalf("mutations = %v, want one addComment", m)
	}
	args := m[0]["args"].(map[string]any)
	if args["item_id"] != itemID.String() || args["body_md"] != "@grace wrote on the tracker: Same here" {
		t.Errorf("args = %v", args)
	}
	// The copy comes back from the feed as the app's own comment.
	f.event(t, "comment.created", self, gen.EventSubject{Kind: "comment", Id: uuid.MustParse(args["comment_id"].(string))}, t0, map[string]any{
		"comment": map[string]any{"id": args["comment_id"], "item_id": itemID, "author_actor_id": self, "body_md": args["body_md"], "created_at": t0},
	})
	if len(f.tracker.comments) != 1 {
		t.Errorf("echoed to the tracker: %q", f.tracker.comments)
	}
	if err := f.s.CommentAdded(f.ctx, Comment{Key: "c10", IssueKey: "org/repo#1", Mine: true, Body: "x"}); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("copied the app's own comment: %v", m)
	}
}

func TestDeletedItem_IsUnlinked(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.event(t, "item.deleted", human, itemSubject(itemID), t0, nil)
	if l, _ := f.store.LinkByItem(f.ctx, itemID); l.State != Unlinked {
		t.Errorf("state = %s, want unlinked", l.State)
	}
	f.tracker.issues["org/repo#1"].Title = "Changed"
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 0 {
		t.Errorf("mutations = %v, want none", m)
	}
}

func TestIssueChanged_RetriesTemporaryFailures(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.tracker.issues["org/repo#1"].Title = "Crash on login"
	f.tracker.fail = Temporary(errors.New("rate limited"), time.Millisecond)
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	if m := f.srv.take(); len(m) != 1 {
		t.Errorf("got %d mutations, want 1 after the retry", len(m))
	}

	f.tracker.issues["org/repo#1"].Title = "Other"
	boom := errors.New("bad credentials")
	f.tracker.fail = boom
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); !errors.Is(err, boom) {
		t.Errorf("err = %v, want %v", err, boom)
	}
}

func TestRun_FollowsTheFeedFromTheStoredCursor(t *testing.T) {
	f := newFixture(t, Route{})
	f.linked(t)
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "From the feed", BodyMd: "Steps", StatusId: todo, Version: 4})
	if err := f.store.SetCursor(f.ctx, 41); err != nil {
		t.Fatal(err)
	}

	var afters []string
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sync/events", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		afters = append(afters, r.URL.Query().Get("after"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") != "41" {
			_, _ = w.Write([]byte(`{"next_after":42,"events":[]}`))
			return
		}
		ev := map[string]any{
			"seq": 42, "id": uuid.New(), "type": "item.updated", "schema_version": 1, "workspace_id": uuid.New(),
			"occurred_at": t0.Add(time.Minute), "actor": map[string]any{"id": human, "kind": "human"},
			"subject": itemSubject(itemID), "payload": map[string]any{},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"next_after": 42, "events": []any{ev}})
	})
	mux.Handle("/", f.srv)
	hs := httptest.NewServer(mux)
	defer hs.Close()
	c, _ := meadowboard.New(hs.URL + "/v1")
	f.s.Client = c
	f.s.PollInterval = time.Millisecond

	ctx, cancel := context.WithTimeout(f.ctx, 200*time.Millisecond)
	defer cancel()
	if err := f.s.Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if got := f.tracker.issues["org/repo#1"].Title; got != "From the feed" {
		t.Errorf("title = %q", got)
	}
	if cur, _ := f.store.Cursor(f.ctx); cur != 42 {
		t.Errorf("cursor = %d, want 42", cur)
	}
	mu.Lock()
	defer mu.Unlock()
	if afters[0] != "41" {
		t.Errorf("first after = %s, want 41", afters[0])
	}
}
