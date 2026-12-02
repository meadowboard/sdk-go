package events

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ErrUnknownType is returned by DecodePayload for an event type the pinned
// specs do not define. Newer servers may send such types; skip them.
var ErrUnknownType = errors.New("events: unknown event type")

// DecodePayload decodes an event's payload into the generated payload type
// for its type and returns it as a pointer, e.g. *gen.ItemUpdatedPayload:
//
//	p, err := events.DecodePayload(ev)
//	if errors.Is(err, events.ErrUnknownType) {
//		return nil // skip types this SDK does not know
//	}
//	switch p := p.(type) {
//	case *gen.ItemUpdatedPayload:
//		// ...
//	}
func DecodePayload(ev Event) (any, error) {
	p := newPayload(ev.Type)
	if p == nil {
		return nil, fmt.Errorf("%w %q", ErrUnknownType, ev.Type)
	}
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		return nil, fmt.Errorf("events: encode %s payload: %w", ev.Type, err)
	}
	if err := json.Unmarshal(raw, p); err != nil {
		return nil, fmt.Errorf("events: decode %s payload: %w", ev.Type, err)
	}
	return p, nil
}
