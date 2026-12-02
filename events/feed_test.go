package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/meadowboard"
)

// fakeServer serves /v1/sync/events from a fixed log, or a scripted status.
type fakeServer struct {
	mu       sync.Mutex
	log      []int64 // seqs
	statuses []int   // statuses to return before serving the log, in order
	afters   []int64 // the after= values received
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	s.afters = append(s.afters, after)

	if len(s.statuses) > 0 {
		status := s.statuses[0]
		s.statuses = s.statuses[1:]
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"title":%q,"reason_key":"test.status"}`, http.StatusText(status))
		return
	}

	events := []map[string]any{}
	for _, seq := range s.log {
		if seq > after && len(events) < limit {
			events = append(events, map[string]any{
				"seq": seq, "id": "0193c9e2-0000-7000-8000-000000000001", "type": "item.updated",
				"schema_version": 1, "occurred_at": "2026-12-02T17:50:00Z",
				"actor":   map[string]any{"id": "0193c9e2-0000-7000-8000-000000000002", "kind": "agent", "display_name": "bot"},
				"subject": map[string]any{"kind": "item"}, "payload": map[string]any{},
			})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"events": events})
}

func newFeed(t *testing.T, srv *fakeServer, after int64) *Feed {
	t.Helper()
	hs := httptest.NewServer(srv)
	t.Cleanup(hs.Close)
	c, err := meadowboard.New(hs.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	return &Feed{Client: c, After: after, Limit: 2, PollInterval: time.Millisecond, minBackoff: time.Millisecond}
}

var errStop = errors.New("stop")

// collect runs the feed until it has seen n events, then stops it.
func collect(f *Feed, n int) ([]int64, error) {
	var got []int64
	err := f.Run(context.Background(), func(_ context.Context, ev Event) error {
		got = append(got, ev.Seq)
		if len(got) == n {
			return errStop
		}
		return nil
	})
	return got, err
}

func TestFeedDeliversInOrderAcrossPages(t *testing.T) {
	srv := &fakeServer{log: []int64{3, 4, 7, 9, 12}}
	f := newFeed(t, srv, 3)
	var checkpoints []int64
	f.Checkpoint = func(_ context.Context, seq int64) error {
		checkpoints = append(checkpoints, seq)
		return nil
	}

	got, err := collect(f, 4)

	if !errors.Is(err, errStop) {
		t.Fatalf("err = %v", err)
	}
	if fmt.Sprint(got) != "[4 7 9 12]" {
		t.Errorf("seqs = %v", got)
	}
	// The stopping event was not acknowledged, so it is not checkpointed.
	if fmt.Sprint(checkpoints) != "[4 7 9]" {
		t.Errorf("checkpoints = %v", checkpoints)
	}
	if f.Cursor() != 9 {
		t.Errorf("cursor = %d, want 9", f.Cursor())
	}
	if fmt.Sprint(srv.afters[:2]) != "[3 7]" {
		t.Errorf("after values = %v", srv.afters)
	}
}

func TestFeedHandlerErrorKeepsCursor(t *testing.T) {
	f := newFeed(t, &fakeServer{log: []int64{1, 2}}, 0)
	boom := errors.New("boom")
	err := f.Run(context.Background(), func(_ context.Context, ev Event) error {
		if ev.Seq == 2 {
			return boom
		}
		return nil
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if f.Cursor() != 1 {
		t.Errorf("cursor = %d, want 1", f.Cursor())
	}
}

func TestFeedErrors(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		wantErr  func(error) bool
		wantSeqs string
	}{
		{
			name:     "gone means cursor too old",
			statuses: []int{http.StatusGone},
			wantErr:  func(err error) bool { return errors.Is(err, ErrCursorTooOld) },
		},
		{
			name:     "forbidden is returned as a problem",
			statuses: []int{http.StatusForbidden},
			wantErr: func(err error) bool {
				var p *meadowboard.Problem
				return errors.As(err, &p) && p.Status == 403 && p.ReasonKey == "test.status"
			},
		},
		{
			name:     "transient failures are retried",
			statuses: []int{http.StatusServiceUnavailable, http.StatusTooManyRequests, http.StatusBadGateway},
			wantErr:  func(err error) bool { return errors.Is(err, errStop) },
			wantSeqs: "[5]",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFeed(t, &fakeServer{log: []int64{5}, statuses: tt.statuses}, 0)
			got, err := collect(f, 1)
			if !tt.wantErr(err) {
				t.Fatalf("unexpected err: %v", err)
			}
			if tt.wantSeqs != "" && fmt.Sprint(got) != tt.wantSeqs {
				t.Errorf("seqs = %v, want %s", got, tt.wantSeqs)
			}
		})
	}
}

func TestFeedStopsOnContextCancel(t *testing.T) {
	f := newFeed(t, &fakeServer{}, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := f.Run(ctx, func(context.Context, Event) error { return nil })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestFeedCheckpointErrorStops(t *testing.T) {
	f := newFeed(t, &fakeServer{log: []int64{1}}, 0)
	boom := errors.New("disk full")
	f.Checkpoint = func(context.Context, int64) error { return boom }
	err := f.Run(context.Background(), func(context.Context, Event) error { return nil })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

func TestFeedRequiresClient(t *testing.T) {
	if err := (&Feed{}).Run(context.Background(), nil); err == nil {
		t.Fatal("want error without a client")
	}
}
