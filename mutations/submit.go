// Package mutations submits named mutations, the only way to change data in
// Meadowboard.
//
// A mutation is an intent such as setStatus or assign. The server re-checks
// permissions and either applies it, turns it into a proposal for a person to
// review, reports a conflict with the current values, or rejects it. Every
// mutation carries a client_mutation_id, which makes it idempotent: Submit
// generates one (a UUIDv7) and reuses it when it retries, so a retry never
// applies a change twice.
//
// Every mutation in the pinned specs has a typed helper generated from them,
// such as SetStatus, which takes the generated gen.SetStatusArgs:
//
//	res, err := mutations.SetStatus(ctx, c, gen.SetStatusArgs{ItemId: item, StatusId: done},
//		mutations.WithBaseItemVersion(item.Version))
//
// Catalog lists each mutation's version, required scopes and events.
//
// Optional nullable args, such as cycle_id in updateItemFields, use
// nullable.Nullable: leave a field unset to keep the current value, use
// nullable.NewNullNullable to clear it. Required nullable args, such as
// assignee_actor_id in assign, must always be set, to a value or to null.
package mutations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// Result is the server's answer to a mutation. Check Status: applied,
// proposed (ProposalId is set), conflict (Current holds the current values)
// or rejected (ReasonKey says why).
type Result = gen.MutationResult

// Result statuses.
const (
	Applied  = gen.MutationResultStatusApplied
	Proposed = gen.MutationResultStatusProposed
	Conflict = gen.MutationResultStatusConflict
	Rejected = gen.MutationResultStatusRejected
)

// Request describes one mutation.
type Request struct {
	// Name and Version identify the mutation, e.g. "setStatus", 1.
	Name    string
	Version int
	// Args are the mutation's arguments: a map or a struct that encodes to a
	// JSON object.
	Args any
	// BaseItemVersion is the item version the change is based on. The server
	// uses it to detect conflicting edits. Nil means "no base".
	BaseItemVersion *int
	// Evidence supports the change, e.g. commits, PRs or test results.
	Evidence *gen.Evidence
	// ClientMutationID identifies the mutation for idempotency. Zero means
	// Submit generates a UUIDv7. Set it yourself to make retries across
	// process restarts idempotent too.
	ClientMutationID uuid.UUID
}

// Defaults for a Submitter.
const (
	DefaultMaxAttempts = 5
	DefaultMaxBackoff  = 30 * time.Second
)

// Submitter sends mutations and retries transient failures.
type Submitter struct {
	Client *meadowboard.Client
	// MaxAttempts bounds the attempts per mutation. Defaults to DefaultMaxAttempts.
	MaxAttempts int
	// MaxBackoff caps the wait between attempts. Defaults to DefaultMaxBackoff.
	MaxBackoff time.Duration

	minBackoff time.Duration // overridden in tests
}

// Submit sends a mutation with a default Submitter.
func Submit(ctx context.Context, c *meadowboard.Client, req Request) (*Result, error) {
	return (&Submitter{Client: c}).Submit(ctx, req)
}

// Submit sends req and returns the server's result. Network errors, 429 and
// 5xx responses are retried with the same client_mutation_id. Other error
// responses are returned as *meadowboard.Problem. A conflict or rejection is
// a result, not an error.
func (s *Submitter) Submit(ctx context.Context, req Request) (*Result, error) {
	if s.Client == nil {
		return nil, errors.New("mutations: Submitter.Client is required")
	}
	body, err := buildBody(req)
	if err != nil {
		return nil, err
	}
	attempts := s.MaxAttempts
	if attempts <= 0 {
		attempts = DefaultMaxAttempts
	}
	maxBackoff := s.MaxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	backoff := s.minBackoff
	if backoff <= 0 {
		backoff = 500 * time.Millisecond
	}

	var lastErr error
	for attempt := 1; ; attempt++ {
		res, err := s.Client.SubmitMutationWithResponse(ctx, body)
		switch {
		case err != nil:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = err
		default:
			if err := meadowboard.CheckResponse(res.HTTPResponse, res.Body); err != nil {
				var p *meadowboard.Problem
				if errors.As(err, &p) && p.Status != http.StatusTooManyRequests && p.Status < 500 {
					return nil, err
				}
				lastErr = err
			} else if res.JSON200 == nil {
				return nil, fmt.Errorf("mutations: unexpected response %s", res.Status())
			} else {
				return res.JSON200, nil
			}
		}
		if attempt >= attempts {
			return nil, fmt.Errorf("mutations: %s failed after %d attempts: %w", req.Name, attempt, lastErr)
		}
		if err := sleep(ctx, meadowboard.RetryDelay(lastErr, backoff, maxBackoff)); err != nil {
			return nil, err
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

func buildBody(req Request) (gen.Mutation, error) {
	if req.Name == "" || req.Version <= 0 {
		return gen.Mutation{}, errors.New("mutations: Name and a positive Version are required")
	}
	args, err := toObject(req.Args)
	if err != nil {
		return gen.Mutation{}, fmt.Errorf("mutations: %s args: %w", req.Name, err)
	}
	id := req.ClientMutationID
	if id == uuid.Nil {
		if id, err = uuid.NewV7(); err != nil {
			return gen.Mutation{}, fmt.Errorf("mutations: generate ID: %w", err)
		}
	}
	env := gen.MutationEnvelope{
		ClientMutationId: id,
		Name:             gen.MutationName(req.Name),
		Version:          req.Version,
		Args:             args,
		Evidence:         req.Evidence,
	}
	if req.BaseItemVersion != nil {
		env.Base = &gen.MutationBase{ItemVersion: req.BaseItemVersion}
	}
	// Mutation is a union keyed by name; the envelope carries every field.
	b, err := json.Marshal(env)
	if err != nil {
		return gen.Mutation{}, fmt.Errorf("mutations: encode %s: %w", req.Name, err)
	}
	var m gen.Mutation
	if err := m.UnmarshalJSON(b); err != nil {
		return gen.Mutation{}, fmt.Errorf("mutations: encode %s: %w", req.Name, err)
	}
	return m, nil
}

// toObject converts args to a JSON object through encoding/json, so structs
// with json tags work as well as maps.
func toObject(args any) (map[string]any, error) {
	if args == nil {
		return map[string]any{}, nil
	}
	if m, ok := args.(map[string]any); ok {
		return m, nil
	}
	b, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return nil, errors.New("must encode to a JSON object")
	}
	return m, nil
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
