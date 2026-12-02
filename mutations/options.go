package mutations

import (
	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// Info describes a mutation as the pinned specs define it.
type Info struct {
	// Version is the latest version of the mutation's args.
	Version int
	// Scopes are the OAuth scopes the caller needs. Empty means only humans
	// signed in with a session may submit the mutation.
	Scopes []string
	// Events are the event types an applied mutation emits.
	Events []string
	// Commutative mutations never conflict with concurrent edits.
	Commutative bool
	// Risk is "low" or "high". An agent with autonomy auto_low_risk gets
	// low-risk mutations applied and high-risk ones turned into proposals.
	Risk string
	// Reasons maps each reason_key the mutation can fail with to its HTTP
	// status, so callers can tell which failures to expect.
	Reasons map[string]int
}

// Option sets optional envelope fields on a typed mutation helper.
type Option func(*Request)

// WithBaseItemVersion sets the item version the change is based on, so the
// server can detect conflicting edits.
func WithBaseItemVersion(v int) Option {
	return func(r *Request) { r.BaseItemVersion = &v }
}

// WithEvidence attaches evidence for the change, such as commits, pull
// requests or test results.
func WithEvidence(e gen.Evidence) Option {
	return func(r *Request) { r.Evidence = &e }
}

// WithClientMutationID sets the idempotency key. Use it to resend a
// mutation from an earlier process; by default a new UUIDv7 is generated.
func WithClientMutationID(id uuid.UUID) Option {
	return func(r *Request) { r.ClientMutationID = id }
}

func newRequest(name string, version int, args any, opts []Option) Request {
	r := Request{Name: name, Version: version, Args: args}
	for _, o := range opts {
		o(&r)
	}
	return r
}
