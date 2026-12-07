// Package extsync keeps Meadowboard items in sync with issues in an external
// tracker, such as GitHub issues, in both directions.
//
// An app supplies a Tracker (the tracker's API), a Store (where it keeps its
// links between items and issues) and its Messages (the localised text it
// writes), and a Syncer does the rest:
//
//   - Changes made in Meadowboard are pushed to the linked issue: title,
//     description, open or closed, and new comments.
//   - Changes made in the tracker come back as proposals (createProposal), so
//     a person reviews them before they apply. A new open issue in a tracked
//     repository becomes a proposed new item. Comments are copied directly.
//   - Each side's last agreed state is remembered per link, so the Syncer
//     sends only real changes, never echoes its own writes back, and detects
//     when both sides changed the same field. Then the newer change wins.
//   - A rejected proposal keeps Meadowboard's version: the Syncer writes it
//     back to the issue.
//   - Temporary failures are retried with backoff; the event feed resumes
//     from the stored cursor after a restart.
//
// Statuses map through their category, never through a status id or name:
// done and cancelled items are closed issues, everything else is open.
//
// The app's token needs items:read, items:write (which also allows
// proposing), comments:read, comments:write, projects:read and, to name
// comment authors, members:read.
package extsync

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// State is what the Syncer keeps equal on both sides.
type State struct {
	Title string
	// Body is Markdown.
	Body   string
	Closed bool
	// NotPlanned means closed without being done (a cancelled item). It is
	// false while the issue is open.
	NotPlanned bool
}

// Issue is an issue in the tracker.
type Issue struct {
	// Key identifies the issue in the tracker and never changes, for example
	// "owner/repo#12".
	Key string
	// Container is the repository or project that holds the issue. Routes
	// map containers to Meadowboard projects.
	Container string
	// URL is the issue's web page.
	URL string
	State
	// UpdatedAt is when the issue last changed in the tracker.
	UpdatedAt time.Time
}

// Comment is a comment on an issue in the tracker.
type Comment struct {
	// Key identifies the comment in the tracker.
	Key      string
	IssueKey string
	// Author is the name to show for the person who wrote it.
	Author string
	// Body is Markdown.
	Body string
	URL  string
	// Mine is true for a comment the app wrote itself, which is never
	// copied back.
	Mine bool
}

// Tracker is the external tracker's API. Implementations return
// ErrIssueNotFound for an issue that doesn't exist or can't be seen, and
// wrap temporary failures (rate limits, timeouts, 5xx) with Temporary.
type Tracker interface {
	// Issue reads an issue's current state.
	Issue(ctx context.Context, key string) (*Issue, error)
	// CreateIssue creates an issue in a container.
	CreateIssue(ctx context.Context, container string, s State) (*Issue, error)
	// UpdateIssue sets an issue's state and returns the updated issue.
	UpdateIssue(ctx context.Context, key string, s State) (*Issue, error)
	// AddComment adds a comment and returns its key.
	AddComment(ctx context.Context, issueKey, body string) (string, error)
}

// ErrIssueNotFound means the issue doesn't exist or the app can't see it.
var ErrIssueNotFound = errors.New("extsync: issue not found")

// TemporaryError is a failure worth retrying, after RetryAfter if it is set.
type TemporaryError struct {
	Err        error
	RetryAfter time.Duration
}

func (e *TemporaryError) Error() string {
	return fmt.Sprintf("temporary: %v", e.Err)
}

func (e *TemporaryError) Unwrap() error { return e.Err }

// Temporary marks err as worth retrying. retryAfter may be zero.
func Temporary(err error, retryAfter time.Duration) error {
	if err == nil {
		return nil
	}
	return &TemporaryError{Err: err, RetryAfter: retryAfter}
}

// Messages writes the text the Syncer puts on either side, in the app's
// language. Each returns Markdown.
type Messages interface {
	// CommentToTracker is a Meadowboard comment as posted to the issue.
	CommentToTracker(author, body string) string
	// CommentFromTracker is a tracker comment as added to the item.
	CommentFromTracker(c Comment) string
	// Rationale tells the reviewer of a proposal that the change was made
	// in the tracker.
	Rationale(issue *Issue) string
}
