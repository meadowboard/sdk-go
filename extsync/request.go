package extsync

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

// Reasons RequestLink refuses a link. It returns ErrIssueNotFound for an
// issue that doesn't exist or isn't in the request's container.
var (
	// ErrItemNotFound: the caller or the app can't see the item.
	ErrItemNotFound = errors.New("extsync: item not found")
	// ErrNotRouted: no route connects the item's project with the
	// container.
	ErrNotRouted = errors.New("extsync: the item's project isn't connected with this container")
	// ErrItemLinked: the item is already linked with another issue.
	ErrItemLinked = errors.New("extsync: the item is already linked with another issue")
	// ErrIssueLinked: the issue is already linked with another item, or
	// waits for review as a new one.
	ErrIssueLinked = errors.New("extsync: the issue is already linked with another item")
)

// LinkRequest asks to link an item with an issue that already exists.
type LinkRequest struct {
	// Client acts for whoever asks, for example the client of an app tool
	// call. It decides whether they can see the item and whether the link
	// applies or needs a review. It needs items:read and items:write.
	Client *meadowboard.Client
	ItemID uuid.UUID
	// Container and IssueKey name the issue.
	Container string
	IssueKey  string
}

// LinkResult is where a requested link stands.
type LinkResult struct {
	// State is Linked, or Pending until a person approves the proposal.
	State LinkState
	// ProposalID is the proposal of a Pending link.
	ProposalID uuid.UUID
	Issue      *Issue
}

// RequestLink links an item with an existing issue for someone else. The
// request is a change of the item's IssueField, made with the request's
// client, so it is reviewed like any other change of theirs: when it becomes
// a proposal, the link starts once Run sees that a person approved it.
//
// It only links issues in a container that a route connects with the item's
// project. Unlike LinkItem it leaves the issue as it is: what differs from
// the item is proposed as a change of the item. From then on the two are kept
// in sync, so later changes of the item are written to the issue.
func (s *Syncer) RequestLink(ctx context.Context, req LinkRequest) (*LinkResult, error) {
	if s.IssueField == "" {
		return nil, errors.New("extsync: RequestLink needs an IssueField")
	}
	var out *LinkResult
	err := s.locked(ctx, func() error {
		var err error
		out, err = s.requestLink(ctx, req)
		return err
	})
	return out, err
}

func (s *Syncer) requestLink(ctx context.Context, req LinkRequest) (*LinkResult, error) {
	// The caller's view comes first, so nothing about an item they can't
	// see is given away.
	if _, err := readItem(ctx, req.Client, req.ItemID); err != nil {
		return nil, notFound(err)
	}
	item, err := s.item(ctx, req.ItemID)
	if err != nil {
		return nil, notFound(err)
	}
	if !slices.ContainsFunc(s.Routes, func(r Route) bool {
		return r.ProjectID == item.ProjectId && r.Container == req.Container
	}) {
		return nil, ErrNotRouted
	}
	issue, err := s.Tracker.Issue(ctx, req.IssueKey)
	if err != nil {
		return nil, err
	}
	if issue.Container != req.Container {
		// Trackers follow an issue that moved elsewhere.
		return nil, ErrIssueNotFound
	}

	if l, err := s.Store.LinkByIssue(ctx, issue.Key); err != nil {
		return nil, err
	} else if l != nil && l.ItemID != item.Id && l.live() {
		return nil, ErrIssueLinked
	}
	if l, err := s.Store.LinkByItem(ctx, item.Id); err != nil {
		return nil, err
	} else if l != nil && l.live() {
		if l.IssueKey != issue.Key {
			return nil, ErrItemLinked
		}
		res := &LinkResult{State: l.State, Issue: issue}
		if l.requested() && len(l.Proposals) > 0 {
			res.ProposalID = l.Proposals[0].ID
		}
		return res, nil
	}

	res, err := (&mutations.Submitter{Client: req.Client}).SetCustomFieldValue(ctx, gen.SetCustomFieldValueArgs{
		ItemId: item.Id,
		App:    s.App,
		Key:    s.IssueField,
		Value:  nullable.NewNullableWithValue[any](issue.Key),
	})
	if err := check(res, err); err != nil {
		return nil, fmt.Errorf("extsync: request a link: %w", err)
	}
	link := &Link{
		ItemID:    item.Id,
		ProjectID: item.ProjectId,
		IssueKey:  issue.Key,
		IssueURL:  issue.URL,
	}
	if res.Status == mutations.Proposed {
		if res.ProposalId == nil {
			return nil, errors.New("extsync: request a link: the proposal has no id")
		}
		link.State = Pending
		link.Proposals = []Proposal{{ID: *res.ProposalId}}
		if err := s.Store.PutLink(ctx, link); err != nil {
			return nil, err
		}
		return &LinkResult{State: Pending, ProposalID: *res.ProposalId, Issue: issue}, nil
	}
	if err := s.startLink(ctx, link, item, issue); err != nil {
		return nil, err
	}
	return &LinkResult{State: Linked, Issue: issue}, nil
}

// requestClosed starts a requested link when a person approved it, and
// drops it otherwise.
func (s *Syncer) requestClosed(ctx context.Context, link *Link, approved bool) error {
	drop := func() error {
		link.State = Unlinked
		link.Proposals = nil
		return s.Store.PutLink(ctx, link)
	}
	if !approved {
		return drop()
	}
	item, err := s.item(ctx, link.ItemID)
	if errors.Is(err, errItemGone) {
		return drop()
	}
	if err != nil {
		return err
	}
	if item.CustomFields[s.App] == nil || !isValue(item.CustomFields[s.App][s.IssueField], link.IssueKey) {
		return drop() // changed again since
	}
	issue, err := s.Tracker.Issue(ctx, link.IssueKey)
	if errors.Is(err, ErrIssueNotFound) {
		return drop()
	}
	if err != nil {
		return err
	}
	link.Proposals = nil
	return s.startLink(ctx, link, item, issue)
}

// startLink starts syncing an item with an existing issue. Meadowboard's
// version is the agreed one, so the issue's differences are proposed.
func (s *Syncer) startLink(ctx context.Context, link *Link, item *gen.Item, issue *Issue) error {
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}
	link.State = Linked
	link.ProjectID = item.ProjectId
	link.Synced = local
	if err := s.proposeChanges(ctx, link, item, local, issue); err != nil {
		return err
	}
	return s.setIssueFields(ctx, link)
}

func isValue(v *gen.CustomFieldValue, want string) bool {
	if v == nil {
		return false
	}
	got, ok := (*v).(string)
	return ok && got == want
}

func notFound(err error) error {
	if errors.Is(err, errItemGone) {
		return ErrItemNotFound
	}
	return err
}
