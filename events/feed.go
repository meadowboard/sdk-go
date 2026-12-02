// Package events consumes the Meadowboard event feed.
//
// Every change in a workspace is an event with a strictly increasing seq.
// A Feed reads events after a cursor, in order, hands each one to a handler
// and advances the cursor only after the handler succeeds, so delivery is
// at-least-once. Persist the cursor (see Feed.Checkpoint) to resume after a
// restart.
package events

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// Event is one entry of the event feed.
type Event = gen.Event

// Handler processes one event. Returning an error stops the feed without
// advancing the cursor past that event.
type Handler func(ctx context.Context, ev Event) error

// ErrCursorTooOld means the server no longer holds events after the cursor
// (its log was compacted). Re-bootstrap from a sync snapshot and start a new
// feed from the snapshot's seq.
var ErrCursorTooOld = errors.New("events: cursor too old, re-bootstrap from a snapshot")

// Default settings for a Feed.
const (
	DefaultLimit        = 500
	DefaultPollInterval = 5 * time.Second
	DefaultMaxBackoff   = time.Minute
)

// Feed reads the event feed through the pull API (GET /sync/events).
type Feed struct {
	// Client is the API client. Required.
	Client *meadowboard.Client
	// After is the cursor: the seq of the last event already processed.
	// Zero starts from the beginning of the retained log.
	After int64
	// Limit is the page size. Defaults to DefaultLimit.
	Limit int
	// PollInterval is how long to wait when the feed is caught up.
	// Defaults to DefaultPollInterval.
	PollInterval time.Duration
	// MaxBackoff caps the wait between retries of transient failures
	// (network errors, 429 and 5xx). Defaults to DefaultMaxBackoff.
	MaxBackoff time.Duration
	// Checkpoint, if set, is called with the new cursor after each event is
	// handled. Store it and pass it as After when you restart. An error stops
	// the feed.
	Checkpoint func(ctx context.Context, seq int64) error

	minBackoff time.Duration // overridden in tests
}

// Cursor returns the seq of the last handled event.
func (f *Feed) Cursor() int64 { return f.After }

// Run reads events and calls handle for each one, in seq order, until ctx is
// cancelled, handle or Checkpoint fails, or the server rejects the request.
// It retries transient failures with exponential backoff. When ctx is
// cancelled it returns ctx.Err().
func (f *Feed) Run(ctx context.Context, handle Handler) error {
	if f.Client == nil {
		return errors.New("events: Feed.Client is required")
	}
	limit := f.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	poll := f.PollInterval
	if poll <= 0 {
		poll = DefaultPollInterval
	}
	maxBackoff := f.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	minBackoff := f.minBackoff
	if minBackoff <= 0 {
		minBackoff = time.Second
	}

	backoff := minBackoff
	for {
		page, err := f.fetch(ctx, limit)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !transient(err) {
				return err
			}
			if err := sleep(ctx, backoff); err != nil {
				return err
			}
			backoff = min(backoff*2, maxBackoff)
			continue
		}
		backoff = minBackoff

		var events []Event
		if page.Events != nil {
			events = *page.Events
		}
		for _, ev := range events {
			if ev.Seq <= f.After {
				continue // already handled
			}
			if err := handle(ctx, ev); err != nil {
				return fmt.Errorf("events: handle seq %d: %w", ev.Seq, err)
			}
			f.After = ev.Seq
			if f.Checkpoint != nil {
				if err := f.Checkpoint(ctx, f.After); err != nil {
					return fmt.Errorf("events: checkpoint seq %d: %w", f.After, err)
				}
			}
		}

		// The server may skip seqs the caller can't see; next_after moves the
		// cursor past them so they aren't scanned again.
		if page.NextAfter != nil && int64(*page.NextAfter) > f.After {
			f.After = int64(*page.NextAfter)
			if f.Checkpoint != nil {
				if err := f.Checkpoint(ctx, f.After); err != nil {
					return fmt.Errorf("events: checkpoint seq %d: %w", f.After, err)
				}
			}
		}

		if len(events) < limit {
			if err := sleep(ctx, poll); err != nil {
				return err
			}
		}
	}
}

func (f *Feed) fetch(ctx context.Context, limit int) (*gen.EventList, error) {
	res, err := f.Client.SyncEventsWithResponse(ctx, &gen.SyncEventsParams{After: f.After, Limit: &limit})
	if err != nil {
		return nil, &transientError{err}
	}
	if res.StatusCode() == http.StatusGone {
		return nil, ErrCursorTooOld
	}
	if err := meadowboard.CheckResponse(res.HTTPResponse, res.Body); err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("events: unexpected response %s", res.Status())
	}
	return res.JSON200, nil
}

type transientError struct{ err error }

func (e *transientError) Error() string { return e.err.Error() }
func (e *transientError) Unwrap() error { return e.err }

func transient(err error) bool {
	var t *transientError
	if errors.As(err, &t) {
		return true
	}
	var p *meadowboard.Problem
	if errors.As(err, &p) {
		return p.Status == http.StatusTooManyRequests || p.Status >= 500
	}
	return false
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
