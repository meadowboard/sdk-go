package extsync

import (
	"context"
	"slices"
	"sync"

	"github.com/google/uuid"
)

// LinkState is where a link between an item and an issue stands.
type LinkState string

const (
	// Pending: the issue was proposed as a new item, or RequestLink asked
	// to link it with an existing one, and a person hasn't decided yet.
	Pending LinkState = "pending"
	// Linked: the item and the issue are kept in sync.
	Linked LinkState = "linked"
	// Rejected: a person rejected the proposed item. The issue is not
	// proposed again.
	Rejected LinkState = "rejected"
	// Unlinked: the item was deleted or the app can no longer see it. The
	// issue is left as it is.
	Unlinked LinkState = "unlinked"
)

// Field is a part of State that is proposed and synced on its own.
type Field string

const (
	FieldTitle Field = "title"
	FieldBody  Field = "body"
	// FieldClosed covers Closed and NotPlanned together.
	FieldClosed Field = "closed"
)

// Fields lists every Field.
var Fields = []Field{FieldTitle, FieldBody, FieldClosed}

// Proposal is an open proposal the Syncer made for a link.
type Proposal struct {
	ID     uuid.UUID
	Fields []Field
}

// Link connects one item with one issue.
type Link struct {
	ItemID    uuid.UUID
	ProjectID uuid.UUID
	IssueKey  string
	IssueURL  string
	State     LinkState
	// Synced is the last state both sides agreed on.
	Synced State
	// Proposed is the issue's state as last proposed, so the same change
	// isn't proposed twice. It is nil for a Pending link that RequestLink
	// made.
	Proposed *State
	// Proposals are the Syncer's open proposals for this link.
	Proposals []Proposal
}

// live says that the link is in use or may still be.
func (l *Link) live() bool { return l.State == Linked || l.State == Pending }

// requested says that the link waits for the approval of a RequestLink. A
// Pending link that proposes a new item has a Proposed state.
func (l *Link) requested() bool { return l.State == Pending && l.Proposed == nil }

// Store keeps the Syncer's state. Lookups return nil and no error when
// nothing matches. The Syncer calls a Store from one goroutine at a time.
type Store interface {
	LinkByItem(ctx context.Context, itemID uuid.UUID) (*Link, error)
	LinkByIssue(ctx context.Context, key string) (*Link, error)
	LinkByProposal(ctx context.Context, proposalID uuid.UUID) (*Link, error)
	ProjectLinks(ctx context.Context, projectID uuid.UUID) ([]*Link, error)
	// PutLink inserts or replaces the link of l.ItemID. An item has at most
	// one link and an issue at most one.
	PutLink(ctx context.Context, l *Link) error
	// SeenComment and MarkComment record comments already copied, by a key
	// the Syncer chooses.
	SeenComment(ctx context.Context, key string) (bool, error)
	MarkComment(ctx context.Context, key string) error
	// Cursor and SetCursor keep the event feed's position.
	Cursor(ctx context.Context) (int64, error)
	SetCursor(ctx context.Context, seq int64) error
}

// MemoryStore is a Store in memory, for tests and trying things out. It
// forgets everything when the process ends.
type MemoryStore struct {
	mu       sync.Mutex
	links    map[uuid.UUID]*Link
	comments map[string]bool
	cursor   int64
}

var _ Store = (*MemoryStore)(nil)

func (m *MemoryStore) init() {
	if m.links == nil {
		m.links = map[uuid.UUID]*Link{}
		m.comments = map[string]bool{}
	}
}

func copyLink(l *Link) *Link {
	c := *l
	if l.Proposed != nil {
		p := *l.Proposed
		c.Proposed = &p
	}
	c.Proposals = slices.Clone(l.Proposals)
	return &c
}

func (m *MemoryStore) find(match func(*Link) bool) *Link {
	for _, l := range m.links {
		if match(l) {
			return copyLink(l)
		}
	}
	return nil
}

func (m *MemoryStore) LinkByItem(_ context.Context, itemID uuid.UUID) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.find(func(l *Link) bool { return l.ItemID == itemID }), nil
}

func (m *MemoryStore) LinkByIssue(_ context.Context, key string) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.find(func(l *Link) bool { return l.IssueKey == key }), nil
}

func (m *MemoryStore) LinkByProposal(_ context.Context, id uuid.UUID) (*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.find(func(l *Link) bool {
		return slices.ContainsFunc(l.Proposals, func(p Proposal) bool { return p.ID == id })
	}), nil
}

func (m *MemoryStore) ProjectLinks(_ context.Context, projectID uuid.UUID) ([]*Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	var out []*Link
	for _, l := range m.links {
		if l.ProjectID == projectID {
			out = append(out, copyLink(l))
		}
	}
	return out, nil
}

func (m *MemoryStore) PutLink(_ context.Context, l *Link) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	for id, other := range m.links {
		if other.IssueKey == l.IssueKey && id != l.ItemID {
			delete(m.links, id)
		}
	}
	m.links[l.ItemID] = copyLink(l)
	return nil
}

func (m *MemoryStore) SeenComment(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	return m.comments[key], nil
}

func (m *MemoryStore) MarkComment(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	m.comments[key] = true
	return nil
}

func (m *MemoryStore) Cursor(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cursor, nil
}

func (m *MemoryStore) SetCursor(_ context.Context, seq int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cursor = seq
	return nil
}
