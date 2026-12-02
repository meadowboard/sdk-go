package mutations

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

type recorded struct {
	ClientMutationID string         `json:"client_mutation_id"`
	Name             string         `json:"name"`
	Version          int            `json:"version"`
	Args             map[string]any `json:"args"`
	Base             map[string]any `json:"base"`
	Evidence         map[string]any `json:"evidence"`
}

// server answers POST /v1/mutations with the scripted statuses, then with result.
func server(t *testing.T, statuses []int, result string) (*meadowboard.Client, *[]recorded) {
	t.Helper()
	var mu sync.Mutex
	var got []recorded
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != "/v1/mutations" {
			http.NotFound(w, r)
			return
		}
		var m recorded
		_ = json.NewDecoder(r.Body).Decode(&m)
		got = append(got, m)
		if len(statuses) > 0 {
			s := statuses[0]
			statuses = statuses[1:]
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(s)
			_, _ = w.Write([]byte(`{"title":"x","reason_key":"test.status"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(result))
	}))
	t.Cleanup(srv.Close)
	c, err := meadowboard.New(srv.URL + "/v1")
	if err != nil {
		t.Fatal(err)
	}
	return c, &got
}

type setStatusArgs struct {
	ItemID   string `json:"item_id"`
	StatusID string `json:"status_id"`
}

func TestSubmitBuildsTheEnvelope(t *testing.T) {
	c, got := server(t, nil, `{"status":"applied","seq":42}`)
	base := 41
	res, err := Submit(context.Background(), c, Request{
		Name:            "setStatus",
		Version:         1,
		Args:            setStatusArgs{ItemID: "i1", StatusID: "s1"},
		BaseItemVersion: &base,
		Evidence:        evidence(t, `{"links":[{"url":"https://example.test/pr/1"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != Applied || res.Seq == nil || *res.Seq != 42 {
		t.Errorf("result = %+v", res)
	}
	m := (*got)[0]
	id, err := uuid.Parse(m.ClientMutationID)
	if err != nil || id.Version() != 7 {
		t.Errorf("client_mutation_id = %q, want a UUIDv7", m.ClientMutationID)
	}
	if m.Name != "setStatus" || m.Version != 1 || m.Args["item_id"] != "i1" || m.Args["status_id"] != "s1" {
		t.Errorf("envelope = %+v", m)
	}
	links, _ := m.Evidence["links"].([]any)
	if m.Base["item_version"] != float64(41) || len(links) != 1 {
		t.Errorf("base/evidence = %v / %v", m.Base, m.Evidence)
	}
}

func TestSubmitRetriesWithTheSameID(t *testing.T) {
	c, got := server(t, []int{503, 429}, `{"status":"proposed","proposal_id":"0193c9e2-0000-7000-8000-000000000009"}`)
	s := &Submitter{Client: c, minBackoff: time.Millisecond}
	res, err := s.Submit(context.Background(), Request{Name: "assign", Version: 1, Args: map[string]any{"item_id": "i1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != Proposed || res.ProposalId == nil {
		t.Errorf("result = %+v", res)
	}
	if len(*got) != 3 {
		t.Fatalf("attempts = %d, want 3", len(*got))
	}
	for _, m := range *got {
		if m.ClientMutationID != (*got)[0].ClientMutationID {
			t.Fatalf("client_mutation_id changed between retries: %v", *got)
		}
	}
}

func TestSubmitKeepsACallerID(t *testing.T) {
	c, got := server(t, nil, `{"status":"applied"}`)
	id := uuid.MustParse("0193c9e2-0000-7000-8000-0000000000aa")
	if _, err := Submit(context.Background(), c, Request{Name: "addLabel", Version: 1, ClientMutationID: id}); err != nil {
		t.Fatal(err)
	}
	if (*got)[0].ClientMutationID != id.String() {
		t.Errorf("client_mutation_id = %s, want %s", (*got)[0].ClientMutationID, id)
	}
	if (*got)[0].Args == nil {
		t.Error("args must be an object even when empty")
	}
}

func TestSubmitErrors(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		req      Request
		attempts int
		check    func(error) bool
	}{
		{
			name: "client error is not retried", statuses: []int{403}, attempts: 1,
			req: Request{Name: "setStatus", Version: 1},
			check: func(err error) bool {
				var p *meadowboard.Problem
				return errors.As(err, &p) && p.Status == 403 && p.ReasonKey == "test.status"
			},
		},
		{
			name: "gives up after MaxAttempts", statuses: []int{500, 500, 500}, attempts: 3,
			req: Request{Name: "setStatus", Version: 1},
			check: func(err error) bool {
				var p *meadowboard.Problem
				return errors.As(err, &p) && p.Status == 500
			},
		},
		{
			name: "missing name", attempts: 0, req: Request{Version: 1},
			check: func(err error) bool { return err != nil },
		},
		{
			name: "args must be an object", attempts: 0, req: Request{Name: "x", Version: 1, Args: []string{"a"}},
			check: func(err error) bool { return err != nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, got := server(t, tt.statuses, `{"status":"applied"}`)
			s := &Submitter{Client: c, MaxAttempts: 3, minBackoff: time.Millisecond}
			_, err := s.Submit(context.Background(), tt.req)
			if !tt.check(err) {
				t.Fatalf("unexpected err: %v", err)
			}
			if len(*got) != tt.attempts {
				t.Errorf("attempts = %d, want %d", len(*got), tt.attempts)
			}
		})
	}
}

func TestSubmitResultsAreNotErrors(t *testing.T) {
	for _, body := range []string{
		`{"status":"conflict","current":{"status_id":"s2"}}`,
		`{"status":"rejected","reason_key":"mutation.not_allowed"}`,
	} {
		c, _ := server(t, nil, body)
		res, err := Submit(context.Background(), c, Request{Name: "setStatus", Version: 1})
		if err != nil {
			t.Fatalf("%s: err = %v", body, err)
		}
		if res.Status != Conflict && res.Status != Rejected {
			t.Errorf("status = %s", res.Status)
		}
	}
}

func evidence(t *testing.T, raw string) *gen.Evidence {
	t.Helper()
	var e gen.Evidence
	if err := json.Unmarshal([]byte(raw), &e); err != nil {
		t.Fatal(err)
	}
	return &e
}

func TestSubmitHonoursRetryAfter(t *testing.T) {
	tests := []struct {
		name       string
		maxBackoff time.Duration
		atLeast    time.Duration
		atMost     time.Duration
	}{
		{name: "waits as long as the server asks", atLeast: 900 * time.Millisecond, atMost: 5 * time.Second},
		{name: "MaxBackoff caps the wait", maxBackoff: 50 * time.Millisecond, atMost: 500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					w.Header().Set("Retry-After", "1")
					w.Header().Set("Content-Type", "application/problem+json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"title":"Too Many Requests","reason_key":"rate_limited"}`))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"status":"applied"}`))
			}))
			defer srv.Close()
			c, err := meadowboard.New(srv.URL + "/v1")
			if err != nil {
				t.Fatal(err)
			}
			s := &Submitter{Client: c, MaxBackoff: tt.maxBackoff, minBackoff: time.Millisecond}

			start := time.Now()
			if _, err := s.Submit(context.Background(), Request{Name: "addLabel", Version: 1}); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d < tt.atLeast || d > tt.atMost {
				t.Errorf("took %v, want between %v and %v", d, tt.atLeast, tt.atMost)
			}
			if calls != 2 {
				t.Errorf("calls = %d, want 2", calls)
			}
		})
	}
}
