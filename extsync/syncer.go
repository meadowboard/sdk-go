package extsync

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/oapi-codegen/nullable"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

// Route connects a Meadowboard project with a container in the tracker.
type Route struct {
	ProjectID uuid.UUID
	Container string
	// CreateIssues copies every new item of the project to a new issue.
	// Leave it off for a public container unless everything in the project
	// may be published.
	CreateIssues bool
	// ImportIssues proposes a new item for every new open issue.
	ImportIssues bool
}

// Syncer keeps linked items and issues in sync. Run it with Run, and call
// IssueChanged and CommentAdded when the tracker reports a change, for
// example from a verified webhook. All methods may be called concurrently;
// the Syncer handles one change at a time.
type Syncer struct {
	Client   *meadowboard.Client
	Tracker  Tracker
	Store    Store
	Messages Messages
	Routes   []Route
	// App is the app's manifest id, the namespace of its custom fields.
	App string
	// IssueField and IssueURLField are custom field keys from the app's
	// manifest. When set, a linked item shows the issue's key (a string
	// field) and its URL (a url field) in them.
	IssueField    string
	IssueURLField string
	// Logger receives failures that are skipped. Defaults to slog.Default.
	Logger *slog.Logger
	// PollInterval is how often the event feed is polled when caught up.
	PollInterval time.Duration
	// MaxBackoff caps the wait between retries of temporary failures.
	// Defaults to 5 minutes.
	MaxBackoff time.Duration
	// NewID makes ids for new items, comments and proposals. Defaults to
	// uuid.NewV7.
	NewID func() (uuid.UUID, error)

	mu         sync.Mutex
	minBackoff time.Duration // overridden in tests
	self       uuid.UUID
	statuses   map[uuid.UUID][]gen.Status
	names      map[uuid.UUID]string
	submit     *mutations.Submitter
}

// Run follows the event feed from the stored cursor and pushes Meadowboard's
// changes to the tracker until ctx is cancelled. Temporary failures are
// retried with backoff; other failures are logged and the event skipped,
// so one broken issue can't stop the sync.
func (s *Syncer) Run(ctx context.Context) error {
	cursor, err := s.Store.Cursor(ctx)
	if err != nil {
		return err
	}
	feed := &events.Feed{
		Client:       s.Client,
		After:        cursor,
		PollInterval: s.PollInterval,
		Checkpoint:   s.Store.SetCursor,
	}
	return feed.Run(ctx, func(ctx context.Context, ev events.Event) error {
		err := s.retry(ctx, func() error { return s.HandleEvent(ctx, ev) })
		if err != nil && ctx.Err() == nil {
			s.logger().ErrorContext(ctx, "extsync: skipped an event that failed",
				"event", ev.Type, "seq", ev.Seq, "error", err)
			return nil
		}
		return err
	})
}

// IssueChanged brings an issue's change into Meadowboard: it reads the
// issue's current state and proposes what changed, or proposes a new item
// for a new issue of a route that imports issues. It retries temporary
// failures until ctx ends, so call it from a goroutine or a queue rather
// than while a webhook sender waits.
func (s *Syncer) IssueChanged(ctx context.Context, key string) error {
	return s.retry(ctx, func() error {
		return s.locked(ctx, func() error { return s.issueChanged(ctx, key) })
	})
}

// CommentAdded copies a new tracker comment to the linked item. It retries
// like IssueChanged.
func (s *Syncer) CommentAdded(ctx context.Context, c Comment) error {
	return s.retry(ctx, func() error {
		return s.locked(ctx, func() error { return s.commentAdded(ctx, c) })
	})
}

// LinkItem links an item with an existing issue and makes the issue match
// the item.
func (s *Syncer) LinkItem(ctx context.Context, itemID uuid.UUID, issueKey string) error {
	return s.locked(ctx, func() error { return s.linkItem(ctx, itemID, issueKey) })
}

// HandleEvent pushes one Meadowboard event to the tracker. Run calls it for
// every event of the feed.
func (s *Syncer) HandleEvent(ctx context.Context, ev events.Event) error {
	return s.locked(ctx, func() error { return s.handleEvent(ctx, ev) })
}

func (s *Syncer) locked(ctx context.Context, f func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.init(ctx); err != nil {
		return err
	}
	return f()
}

func (s *Syncer) init(ctx context.Context) error {
	if s.self != uuid.Nil {
		return nil
	}
	res, err := s.Client.GetMeWithResponse(ctx)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return fmt.Errorf("extsync: read the app's actor: %w", err)
	}
	s.self = res.JSON200.Actor.Id
	s.statuses = map[uuid.UUID][]gen.Status{}
	s.names = map[uuid.UUID]string{}
	s.submit = &mutations.Submitter{Client: s.Client}
	return nil
}

// retry runs f until it succeeds, fails for good or ctx ends. It retries
// temporary failures with backoff.
func (s *Syncer) retry(ctx context.Context, f func() error) error {
	maxBackoff := s.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = 5 * time.Minute
	}
	backoff := s.minBackoff
	if backoff <= 0 {
		backoff = time.Second
	}
	for {
		err := f()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var temp *TemporaryError
		if !errors.As(err, &temp) && !isTransientAPIError(err) {
			return err
		}
		wait := backoff
		if temp != nil && temp.RetryAfter > wait {
			wait = temp.RetryAfter
		}
		wait = min(wait, maxBackoff)
		s.logger().WarnContext(ctx, "extsync: retrying", "error", err, "wait", wait)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func isTransientAPIError(err error) bool {
	var p *meadowboard.Problem
	return errors.As(err, &p) && (p.Status == 429 || p.Status >= 500)
}

func (s *Syncer) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

func (s *Syncer) newID() (uuid.UUID, error) {
	if s.NewID != nil {
		return s.NewID()
	}
	return uuid.NewV7()
}

func (s *Syncer) routeForProject(id uuid.UUID) (Route, bool) {
	for _, r := range s.Routes {
		if r.ProjectID == id {
			return r, true
		}
	}
	return Route{}, false
}

func (s *Syncer) routeForContainer(c string) (Route, bool) {
	for _, r := range s.Routes {
		if r.Container == c {
			return r, true
		}
	}
	return Route{}, false
}

func (s *Syncer) handleEvent(ctx context.Context, ev events.Event) error {
	switch ev.Type {
	case "item.created", "item.updated":
		return s.itemChanged(ctx, ev)
	case "comment.created":
		return s.commentCreated(ctx, ev)
	case "item.deleted", "access.revoked":
		return s.unlink(ctx, ev)
	case "proposal.approved", "proposal.superseded", "proposal.rejected":
		return s.proposalClosed(ctx, ev.Subject.Id, ev.Type)
	case "status.created", "status.updated", "status.deleted":
		if ev.Subject.ProjectId != nil {
			delete(s.statuses, *ev.Subject.ProjectId)
		}
	}
	return nil
}

func (s *Syncer) itemChanged(ctx context.Context, ev events.Event) error {
	if ev.Subject.Kind != gen.EventSubjectKindItem {
		return nil
	}
	link, err := s.Store.LinkByItem(ctx, ev.Subject.Id)
	if err != nil {
		return err
	}
	if link != nil && link.requested() {
		return nil // starts when its proposal is approved
	}
	if link == nil {
		if ev.Type != "item.created" || ev.Actor.Id == s.self || ev.Subject.ProjectId == nil {
			return nil
		}
		route, ok := s.routeForProject(*ev.Subject.ProjectId)
		if !ok || !route.CreateIssues {
			return nil
		}
		return s.createIssue(ctx, route, ev.Subject.Id)
	}

	item, err := s.item(ctx, link.ItemID)
	if errors.Is(err, errItemGone) {
		link.State = Unlinked
		return s.Store.PutLink(ctx, link)
	}
	if err != nil {
		return err
	}
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}

	switch link.State {
	case Pending:
		// The proposed item was approved.
		link.State = Linked
		link.ProjectID = item.ProjectId
		link.Synced = local
		link.Proposed = nil
		if err := s.Store.PutLink(ctx, link); err != nil {
			return err
		}
		if err := s.setIssueFields(ctx, link); err != nil {
			return err
		}
		// The issue may have changed while the proposal waited.
		return s.issueChanged(ctx, link.IssueKey)
	case Linked:
	default:
		return nil
	}

	remote, err := s.Tracker.Issue(ctx, link.IssueKey)
	if errors.Is(err, ErrIssueNotFound) {
		link.State = Unlinked
		return s.Store.PutLink(ctx, link)
	}
	if err != nil {
		return err
	}

	mine := ev.Actor.Id == s.self
	push := false
	want := remote.State
	for _, f := range Fields {
		l, r, synced := get(local, f), get(remote.State, f), get(link.Synced, f)
		switch {
		case l == r:
			set(&link.Synced, f, local)
		case l == synced:
			// Only the tracker changed it; that comes in as a proposal.
		case mine:
			// The app's own change (an approved proposal) that the tracker
			// has changed again since: the tracker's change follows as a
			// new proposal.
		case r != synced && remote.UpdatedAt.After(ev.OccurredAt):
			// Both changed it and the tracker's change is newer.
		default:
			set(&want, f, local)
			push = true
		}
	}
	if link.Proposed != nil && *link.Proposed == link.Synced {
		link.Proposed = nil
	}
	if push {
		updated, err := s.Tracker.UpdateIssue(ctx, link.IssueKey, want)
		if err != nil {
			return err
		}
		for _, f := range Fields {
			if get(updated.State, f) == get(local, f) {
				set(&link.Synced, f, local)
			}
		}
	}
	return s.Store.PutLink(ctx, link)
}

func (s *Syncer) createIssue(ctx context.Context, route Route, itemID uuid.UUID) error {
	item, err := s.item(ctx, itemID)
	if errors.Is(err, errItemGone) {
		return nil
	}
	if err != nil {
		return err
	}
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}
	issue, err := s.Tracker.CreateIssue(ctx, route.Container, local)
	if err != nil {
		return err
	}
	link := &Link{
		ItemID:    item.Id,
		ProjectID: item.ProjectId,
		IssueKey:  issue.Key,
		IssueURL:  issue.URL,
		State:     Linked,
		Synced:    issue.State,
	}
	if err := s.Store.PutLink(ctx, link); err != nil {
		return err
	}
	return s.setIssueFields(ctx, link)
}

func (s *Syncer) linkItem(ctx context.Context, itemID uuid.UUID, key string) error {
	if other, err := s.Store.LinkByIssue(ctx, key); err != nil {
		return err
	} else if other != nil && other.ItemID != itemID && other.State != Unlinked && other.State != Rejected {
		return fmt.Errorf("extsync: issue %s is already linked to item %s", key, other.ItemID)
	}
	item, err := s.item(ctx, itemID)
	if err != nil {
		return err
	}
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}
	issue, err := s.Tracker.Issue(ctx, key)
	if err != nil {
		return err
	}
	if issue.State != local {
		if issue, err = s.Tracker.UpdateIssue(ctx, key, local); err != nil {
			return err
		}
	}
	link := &Link{
		ItemID:    item.Id,
		ProjectID: item.ProjectId,
		IssueKey:  issue.Key,
		IssueURL:  issue.URL,
		State:     Linked,
		Synced:    issue.State,
	}
	if err := s.Store.PutLink(ctx, link); err != nil {
		return err
	}
	return s.setIssueFields(ctx, link)
}

func (s *Syncer) issueChanged(ctx context.Context, key string) error {
	link, err := s.Store.LinkByIssue(ctx, key)
	if err != nil {
		return err
	}
	if link != nil && link.State != Linked {
		return nil // pending, rejected or unlinked
	}
	remote, err := s.Tracker.Issue(ctx, key)
	if errors.Is(err, ErrIssueNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if link == nil {
		return s.proposeItem(ctx, remote)
	}

	item, err := s.item(ctx, link.ItemID)
	if errors.Is(err, errItemGone) {
		link.State = Unlinked
		return s.Store.PutLink(ctx, link)
	}
	if err != nil {
		return err
	}
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}
	return s.proposeChanges(ctx, link, item, local, remote)
}

// proposeChanges proposes what changed in the issue since the last agreed
// state, and stores the link.
func (s *Syncer) proposeChanges(ctx context.Context, link *Link, item *gen.Item, local State, remote *Issue) error {
	var changed []Field
	for _, f := range Fields {
		l, r, synced := get(local, f), get(remote.State, f), get(link.Synced, f)
		switch {
		case l == r:
			set(&link.Synced, f, local)
		case r == synced:
			// Only Meadowboard changed it; the event feed pushes it.
		case l != synced && item.UpdatedAt.After(remote.UpdatedAt):
			// Both changed it and Meadowboard's change is newer.
		case link.Proposed != nil && get(*link.Proposed, f) == r:
			// Already proposed.
		default:
			changed = append(changed, f)
		}
	}
	if len(changed) == 0 {
		return s.Store.PutLink(ctx, link)
	}

	rationale := s.Messages.Rationale(remote)
	version := item.Version
	var fields []Field
	update := gen.UpdateItemFieldsArgs{ItemId: item.Id}
	for _, f := range changed {
		switch f {
		case FieldTitle:
			update.Fields.Title = &remote.Title
			fields = append(fields, f)
		case FieldBody:
			update.Fields.BodyMd = &remote.Body
			fields = append(fields, f)
		}
	}
	if len(fields) > 0 {
		id, err := s.propose(ctx, mutations.NameUpdateItemFields, update, rationale, &version)
		if err != nil {
			return err
		}
		link.Proposals = append(link.Proposals, Proposal{ID: id, Fields: fields})
	}
	if slices.Contains(changed, FieldClosed) {
		status, err := s.statusFor(ctx, item, remote.State)
		if err != nil {
			return err
		}
		if status != uuid.Nil {
			id, err := s.propose(ctx, mutations.NameSetStatus,
				gen.SetStatusArgs{ItemId: item.Id, StatusId: status}, rationale, &version)
			if err != nil {
				return err
			}
			link.Proposals = append(link.Proposals, Proposal{ID: id, Fields: []Field{FieldClosed}})
		}
	}
	proposed := remote.State
	link.Proposed = &proposed
	return s.Store.PutLink(ctx, link)
}

func (s *Syncer) proposeItem(ctx context.Context, issue *Issue) error {
	route, ok := s.routeForContainer(issue.Container)
	if !ok || !route.ImportIssues || issue.Closed {
		return nil
	}
	itemID, err := s.newID()
	if err != nil {
		return err
	}
	title := issue.Title
	args := gen.CreateItemArgs{ItemId: itemID, ProjectId: route.ProjectID, Title: title}
	if issue.Body != "" {
		args.BodyMd = &issue.Body
	}
	id, err := s.propose(ctx, mutations.NameCreateItem, args, s.Messages.Rationale(issue), nil)
	if err != nil {
		return err
	}
	proposed := issue.State
	return s.Store.PutLink(ctx, &Link{
		ItemID:    itemID,
		ProjectID: route.ProjectID,
		IssueKey:  issue.Key,
		IssueURL:  issue.URL,
		State:     Pending,
		Proposed:  &proposed,
		Proposals: []Proposal{{ID: id, Fields: Fields}},
	})
}

func (s *Syncer) propose(ctx context.Context, name string, args any, rationale string, version *int) (uuid.UUID, error) {
	id, err := s.newID()
	if err != nil {
		return uuid.Nil, err
	}
	res, err := s.submit.Propose(ctx, mutations.Proposal{
		ID:              id,
		Name:            name,
		Args:            args,
		Rationale:       rationale,
		BaseItemVersion: version,
	})
	if err := check(res, err); err != nil {
		return uuid.Nil, fmt.Errorf("extsync: propose %s: %w", name, err)
	}
	return id, nil
}

func (s *Syncer) proposalClosed(ctx context.Context, proposalID uuid.UUID, event string) error {
	link, err := s.Store.LinkByProposal(ctx, proposalID)
	if err != nil || link == nil {
		return err
	}
	if link.requested() {
		return s.requestClosed(ctx, link, event == "proposal.approved")
	}
	i := slices.IndexFunc(link.Proposals, func(p Proposal) bool { return p.ID == proposalID })
	fields := link.Proposals[i].Fields
	link.Proposals = slices.Delete(link.Proposals, i, i+1)
	if event != "proposal.rejected" {
		return s.Store.PutLink(ctx, link)
	}
	if link.State == Pending {
		link.State = Rejected
		link.Proposed = nil
		return s.Store.PutLink(ctx, link)
	}
	if link.State != Linked {
		return s.Store.PutLink(ctx, link)
	}

	// Meadowboard keeps its version: write it back to the issue.
	item, err := s.item(ctx, link.ItemID)
	if errors.Is(err, errItemGone) {
		link.State = Unlinked
		return s.Store.PutLink(ctx, link)
	}
	if err != nil {
		return err
	}
	local, err := s.itemState(ctx, item)
	if err != nil {
		return err
	}
	remote, err := s.Tracker.Issue(ctx, link.IssueKey)
	if err != nil {
		return err
	}
	want := remote.State
	for _, f := range fields {
		set(&want, f, local)
	}
	if want != remote.State {
		if remote, err = s.Tracker.UpdateIssue(ctx, link.IssueKey, want); err != nil {
			return err
		}
	}
	for _, f := range fields {
		if get(remote.State, f) == get(local, f) {
			set(&link.Synced, f, local)
		}
	}
	if len(link.Proposals) == 0 {
		link.Proposed = nil
	}
	return s.Store.PutLink(ctx, link)
}

func (s *Syncer) unlink(ctx context.Context, ev events.Event) error {
	var links []*Link
	switch ev.Subject.Kind {
	case gen.EventSubjectKindItem:
		l, err := s.Store.LinkByItem(ctx, ev.Subject.Id)
		if err != nil || l == nil {
			return err
		}
		links = []*Link{l}
	case gen.EventSubjectKindProject:
		var err error
		if links, err = s.Store.ProjectLinks(ctx, ev.Subject.Id); err != nil {
			return err
		}
	}
	for _, l := range links {
		if l.State == Linked || l.State == Pending {
			l.State = Unlinked
			if err := s.Store.PutLink(ctx, l); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Syncer) commentCreated(ctx context.Context, ev events.Event) error {
	if ev.Actor.Id == s.self {
		return nil
	}
	p, err := events.DecodePayload(ev)
	if err != nil {
		return err
	}
	created, ok := p.(*gen.CommentCreatedPayload)
	if !ok {
		return nil
	}
	c := created.Comment
	seenKey := "meadowboard:" + c.Id.String()
	if seen, err := s.Store.SeenComment(ctx, seenKey); err != nil || seen {
		return err
	}
	link, err := s.Store.LinkByItem(ctx, c.ItemId)
	if err != nil || link == nil || link.State != Linked {
		return err
	}
	author, err := s.actorName(ctx, c.AuthorActorId)
	if err != nil {
		return err
	}
	key, err := s.Tracker.AddComment(ctx, link.IssueKey, s.Messages.CommentToTracker(author, c.BodyMd))
	if err != nil {
		return err
	}
	if err := s.Store.MarkComment(ctx, "tracker:"+key); err != nil {
		return err
	}
	return s.Store.MarkComment(ctx, seenKey)
}

func (s *Syncer) commentAdded(ctx context.Context, c Comment) error {
	if c.Mine {
		return nil
	}
	seenKey := "tracker:" + c.Key
	if seen, err := s.Store.SeenComment(ctx, seenKey); err != nil || seen {
		return err
	}
	link, err := s.Store.LinkByIssue(ctx, c.IssueKey)
	if err != nil || link == nil || link.State != Linked {
		return err
	}
	id, err := s.newID()
	if err != nil {
		return err
	}
	res, err := s.submit.AddComment(ctx, gen.AddCommentArgs{
		CommentId: id,
		ItemId:    link.ItemID,
		BodyMd:    s.Messages.CommentFromTracker(c),
	})
	if err := check(res, err); err != nil {
		return fmt.Errorf("extsync: copy comment %s: %w", c.Key, err)
	}
	if err := s.Store.MarkComment(ctx, "meadowboard:"+id.String()); err != nil {
		return err
	}
	return s.Store.MarkComment(ctx, seenKey)
}

func (s *Syncer) setIssueFields(ctx context.Context, link *Link) error {
	values := map[string]string{s.IssueField: link.IssueKey, s.IssueURLField: link.IssueURL}
	for key, value := range values {
		if key == "" || value == "" {
			continue
		}
		res, err := s.submit.SetCustomFieldValue(ctx, gen.SetCustomFieldValueArgs{
			ItemId: link.ItemID,
			App:    s.App,
			Key:    key,
			Value:  nullable.NewNullableWithValue[any](value),
		})
		if err := check(res, err); err != nil {
			// The link works without the field, so don't stop for it.
			s.logger().WarnContext(ctx, "extsync: couldn't set a custom field", "item", link.ItemID, "key", key, "error", err)
		}
	}
	return nil
}

var errItemGone = errors.New("extsync: item gone")

func (s *Syncer) item(ctx context.Context, id uuid.UUID) (*gen.Item, error) {
	return readItem(ctx, s.Client, id)
}

func readItem(ctx context.Context, c *meadowboard.Client, id uuid.UUID) (*gen.Item, error) {
	res, err := c.GetItemWithResponse(ctx, id)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	var p *meadowboard.Problem
	if errors.As(err, &p) && p.Status == 404 {
		return nil, errItemGone
	}
	if err != nil {
		return nil, err
	}
	return &res.JSON200.Item, nil
}

// itemState is an item as the tracker sees it.
func (s *Syncer) itemState(ctx context.Context, item *gen.Item) (State, error) {
	statuses, err := s.projectStatuses(ctx, item.ProjectId, false)
	if err != nil {
		return State{}, err
	}
	i := slices.IndexFunc(statuses, func(st gen.Status) bool { return st.Id == item.StatusId })
	if i < 0 {
		// A status created since the statuses were read.
		if statuses, err = s.projectStatuses(ctx, item.ProjectId, true); err != nil {
			return State{}, err
		}
		if i = slices.IndexFunc(statuses, func(st gen.Status) bool { return st.Id == item.StatusId }); i < 0 {
			return State{}, fmt.Errorf("extsync: item %s has unknown status %s", item.Id, item.StatusId)
		}
	}
	cat := statuses[i].Category
	return State{
		Title:      item.Title,
		Body:       item.BodyMd,
		Closed:     cat == gen.StatusCategoryDone || cat == gen.StatusCategoryCancelled,
		NotPlanned: cat == gen.StatusCategoryCancelled,
	}, nil
}

// statusFor picks the item's new status for an issue state: the first
// status of the matching category. It returns uuid.Nil when the item's
// status already fits.
func (s *Syncer) statusFor(ctx context.Context, item *gen.Item, want State) (uuid.UUID, error) {
	statuses, err := s.projectStatuses(ctx, item.ProjectId, false)
	if err != nil {
		return uuid.Nil, err
	}
	var cats []gen.StatusCategory
	switch {
	case want.Closed && want.NotPlanned:
		cats = []gen.StatusCategory{gen.StatusCategoryCancelled, gen.StatusCategoryDone}
	case want.Closed:
		cats = []gen.StatusCategory{gen.StatusCategoryDone}
	default:
		cats = []gen.StatusCategory{gen.StatusCategoryTodo, gen.StatusCategoryBacklog, gen.StatusCategoryInProgress}
	}
	for _, st := range statuses {
		if st.Id == item.StatusId && slices.Contains(cats, st.Category) {
			return uuid.Nil, nil
		}
	}
	for _, cat := range cats {
		for _, st := range statuses { // ordered by position
			if st.Category == cat {
				return st.Id, nil
			}
		}
	}
	return uuid.Nil, nil
}

func (s *Syncer) projectStatuses(ctx context.Context, projectID uuid.UUID, refresh bool) ([]gen.Status, error) {
	if st, ok := s.statuses[projectID]; ok && !refresh {
		return st, nil
	}
	res, err := s.Client.GetProjectWithResponse(ctx, projectID)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, fmt.Errorf("extsync: read project %s: %w", projectID, err)
	}
	st := slices.Clone(res.JSON200.Statuses)
	slices.SortStableFunc(st, func(a, b gen.Status) int { return a.Position - b.Position })
	s.statuses[projectID] = st
	return st, nil
}

// actorName returns an actor's display name, or "" when the app can't
// read it (without members:read).
func (s *Syncer) actorName(ctx context.Context, id uuid.UUID) (string, error) {
	if name, ok := s.names[id]; ok {
		return name, nil
	}
	for a, err := range meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.ActorListEntry, nullable.Nullable[string], error) {
		res, err := s.Client.ListActorsWithResponse(ctx, &gen.ListActorsParams{Cursor: cursor})
		if err == nil {
			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
		}
		if err != nil {
			return nil, nullable.Nullable[string]{}, err
		}
		return res.JSON200.Actors, res.JSON200.NextCursor, nil
	}) {
		var p *meadowboard.Problem
		if errors.As(err, &p) && p.Status == 403 {
			s.names[id] = ""
			return "", nil
		}
		if err != nil {
			return "", err
		}
		s.names[a.Id] = a.DisplayName
	}
	return s.names[id], nil
}

func check(res *mutations.Result, err error) error { return mutations.Check(res, err) }

func get(s State, f Field) State {
	switch f {
	case FieldTitle:
		return State{Title: s.Title}
	case FieldBody:
		return State{Body: s.Body}
	default:
		return State{Closed: s.Closed, NotPlanned: s.Closed && s.NotPlanned}
	}
}

func set(dst *State, f Field, from State) {
	switch f {
	case FieldTitle:
		dst.Title = from.Title
	case FieldBody:
		dst.Body = from.Body
	default:
		dst.Closed = from.Closed
		dst.NotPlanned = from.Closed && from.NotPlanned
	}
}
