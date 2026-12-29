package extsync

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

var linkProposal = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000e1")

// caller is the API as whoever asks for a link sees it.
type caller struct {
	sees      bool
	answer    string
	mutations []map[string]any
}

func (c *caller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.URL.Path == "/v1/mutations":
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		c.mutations = append(c.mutations, m)
		_, _ = w.Write([]byte(c.answer))
	case c.sees:
		_ = json.NewEncoder(w).Encode(map[string]any{"item": gen.Item{Id: itemID, ProjectId: projectID}, "attachments": []any{}, "links": []any{}})
	default:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"reason_key":"item.not_found"}`))
	}
}

const (
	applied  = `{"status":"applied","seq":1}`
	proposal = `{"status":"proposed","proposal_id":"0193c9e2-0000-7000-8000-0000000000e1"}`
)

func requestFixture(t *testing.T, answer string) (*fixture, *caller, LinkRequest) {
	t.Helper()
	f := newFixture(t, Route{ImportIssues: true})
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash", BodyMd: "Steps", StatusId: todo, Version: 3, UpdatedAt: t0})
	f.tracker.issues["org/repo#1"] = &Issue{Key: "org/repo#1", Container: "org/repo", URL: "https://tracker.example/org/repo#1",
		State: State{Title: "It crashes", Body: "Steps"}, UpdatedAt: t0}
	c := &caller{sees: true, answer: answer}
	hs := httptest.NewServer(c)
	t.Cleanup(hs.Close)
	client, err := meadowboard.New(hs.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	return f, c, LinkRequest{Client: client, ItemID: itemID, Container: "org/repo", IssueKey: "org/repo#1"}
}

func (f *fixture) approveField(value any) {
	v := gen.CustomFieldValue(value)
	f.srv.setItem(gen.Item{Id: itemID, ProjectId: projectID, Title: "Crash", BodyMd: "Steps", StatusId: todo, Version: 4, UpdatedAt: t0,
		CustomFields: map[string]map[string]*gen.CustomFieldValue{"com.example.tracker": {"issue": &v}}})
}

// checkStarted checks that the pair is linked, the issue wasn't written and
// its different title was proposed.
func (f *fixture) checkStarted(t *testing.T) {
	t.Helper()
	l, _ := f.store.LinkByItem(f.ctx, itemID)
	if l == nil || l.State != Linked || l.IssueKey != "org/repo#1" {
		t.Fatalf("link = %+v", l)
	}
	if f.tracker.updates != 0 {
		t.Errorf("linking wrote to the issue: %+v", f.tracker.issues["org/repo#1"])
	}
	ms := f.srv.take()
	if len(ms) == 0 {
		t.Fatal("the issue's title wasn't proposed")
	}
	name, args, _ := proposed(t, ms[0])
	fields, _ := args["fields"].(map[string]any)
	if name != mutations.NameUpdateItemFields || len(fields) != 1 || fields["title"] != "It crashes" {
		t.Errorf("proposed %s %v", name, args)
	}
	for _, m := range ms[1:] {
		if m["name"] != "setCustomFieldValue" {
			t.Errorf("unexpected mutation %v", m)
		}
	}
}

func TestRequestLink_AppliedStartsTheLinkWithoutWritingToTheIssue(t *testing.T) {
	f, c, req := requestFixture(t, applied)
	res, err := f.s.RequestLink(f.ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.State != Linked || res.Issue.URL != "https://tracker.example/org/repo#1" {
		t.Errorf("result = %+v", res)
	}
	if len(c.mutations) != 1 || c.mutations[0]["name"] != "setCustomFieldValue" {
		t.Fatalf("caller's mutations = %v", c.mutations)
	}
	if a := c.mutations[0]["args"].(map[string]any); a["key"] != "issue" || a["value"] != "org/repo#1" || a["app"] != "com.example.tracker" {
		t.Errorf("args = %v", a)
	}
	f.checkStarted(t)

	// Asking again changes nothing.
	if res, err := f.s.RequestLink(f.ctx, req); err != nil || res.State != Linked || len(c.mutations) != 1 {
		t.Errorf("again: %+v, %v, %d mutations", res, err, len(c.mutations))
	}
}

func TestRequestLink_ProposedStartsTheLinkOnlyWhenApproved(t *testing.T) {
	f, c, req := requestFixture(t, proposal)
	for range 2 {
		res, err := f.s.RequestLink(f.ctx, req)
		if err != nil || res.State != Pending || res.ProposalID != linkProposal {
			t.Fatalf("result = %+v, %v", res, err)
		}
	}
	if len(c.mutations) != 1 {
		t.Errorf("proposed %d times", len(c.mutations))
	}

	// Nothing syncs while it waits.
	f.event(t, "item.updated", human, itemSubject(itemID), t0, nil)
	if err := f.s.IssueChanged(f.ctx, "org/repo#1"); err != nil {
		t.Fatal(err)
	}
	if l, _ := f.store.LinkByItem(f.ctx, itemID); l.State != Pending {
		t.Fatalf("an unrelated change started the link: %+v", l)
	}
	if m := f.srv.take(); len(m) != 0 || f.tracker.updates != 0 {
		t.Fatalf("synced before the approval: %v, %d updates", m, f.tracker.updates)
	}

	f.approveField("org/repo#1")
	// A tracker that is down doesn't lose the approval.
	f.tracker.fail = Temporary(errors.New("down"), 0)
	if err := f.s.proposalClosed(f.ctx, linkProposal, "proposal.approved"); err == nil {
		t.Fatal("no error while the tracker is down")
	}
	f.event(t, "proposal.approved", human, proposalSubject(linkProposal), t0, nil)
	f.checkStarted(t)
}

func TestRequestLink_NotApprovedNeverStartsTheLink(t *testing.T) {
	for name, c := range map[string]struct {
		event string
		value any
	}{
		"rejected":               {"proposal.rejected", nil},
		"superseded":             {"proposal.superseded", nil},
		"changed again since":    {"proposal.approved", "org/repo#2"},
		"cleared since approval": {"proposal.approved", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f, caller, req := requestFixture(t, proposal)
			if _, err := f.s.RequestLink(f.ctx, req); err != nil {
				t.Fatal(err)
			}
			f.approveField(c.value)
			f.event(t, c.event, human, proposalSubject(linkProposal), t0, nil)
			f.event(t, "item.updated", human, itemSubject(itemID), t0, nil)
			if l, _ := f.store.LinkByItem(f.ctx, itemID); l.State != Unlinked || len(l.Proposals) != 0 {
				t.Errorf("link = %+v", l)
			}
			if m := f.srv.take(); len(m) != 0 || f.tracker.updates != 0 {
				t.Errorf("synced: %v, %d updates", m, f.tracker.updates)
			}
			// It can be asked for again.
			if _, err := f.s.RequestLink(f.ctx, req); err != nil || len(caller.mutations) != 2 {
				t.Errorf("again: %v, %d mutations", err, len(caller.mutations))
			}
		})
	}
}

func TestRequestLink_Refuses(t *testing.T) {
	other := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000d2")
	for name, c := range map[string]struct {
		change func(*fixture, *caller, *LinkRequest)
		want   error
	}{
		"an item the caller can't see": {func(_ *fixture, c *caller, _ *LinkRequest) { c.sees = false }, ErrItemNotFound},
		"an item the app can't see":    {func(f *fixture, _ *caller, _ *LinkRequest) { delete(f.srv.items, itemID) }, ErrItemNotFound},
		"a container without a route": {func(f *fixture, _ *caller, r *LinkRequest) {
			f.tracker.issues["org/secret#1"] = &Issue{Key: "org/secret#1", Container: "org/secret"}
			r.Container, r.IssueKey = "org/secret", "org/secret#1"
		}, ErrNotRouted},
		"an issue outside its container": {func(f *fixture, _ *caller, _ *LinkRequest) {
			f.tracker.issues["org/repo#1"].Container = "org/secret"
		}, ErrIssueNotFound},
		"an unknown issue": {func(_ *fixture, _ *caller, r *LinkRequest) { r.IssueKey = "org/repo#9" }, ErrIssueNotFound},
		"an issue of another item": {func(f *fixture, _ *caller, _ *LinkRequest) {
			_ = f.store.PutLink(f.ctx, &Link{ItemID: other, IssueKey: "org/repo#1", State: Linked})
		}, ErrIssueLinked},
		"an issue proposed as a new item": {func(f *fixture, _ *caller, _ *LinkRequest) {
			_ = f.store.PutLink(f.ctx, &Link{ItemID: other, IssueKey: "org/repo#1", State: Pending, Proposed: &State{}})
		}, ErrIssueLinked},
		"an item with another issue": {func(f *fixture, _ *caller, _ *LinkRequest) {
			_ = f.store.PutLink(f.ctx, &Link{ItemID: itemID, IssueKey: "org/repo#2", State: Linked})
		}, ErrItemLinked},
	} {
		t.Run(name, func(t *testing.T) {
			f, caller, req := requestFixture(t, applied)
			c.change(f, caller, &req)
			if _, err := f.s.RequestLink(f.ctx, req); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if len(caller.mutations) != 0 || len(f.srv.take()) != 0 || f.tracker.updates != 0 {
				t.Error("a refused link changed something")
			}
		})
	}

	f, _, req := requestFixture(t, `{"status":"rejected","reason_key":"agent.paused"}`)
	_, err := f.s.RequestLink(f.ctx, req)
	var re *mutations.ResultError
	if !errors.As(err, &re) || re.ReasonKey != "agent.paused" {
		t.Errorf("err = %v, want the rejection's reason", err)
	}
	if l, _ := f.store.LinkByItem(f.ctx, itemID); l != nil {
		t.Errorf("a rejected request left %+v", l)
	}
}
