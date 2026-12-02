package events

import (
	"errors"
	"testing"

	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

func TestDecodePayload(t *testing.T) {
	ev := Event{Type: TypeItemUpdated, Payload: map[string]any{
		"version": 42,
		"changes": map[string]any{
			"title":    map[string]any{"from": "Old", "to": "New"},
			"cycle_id": map[string]any{"from": nil, "to": "0193c9e2-0000-7000-8000-000000000002"},
		},
	}}

	p, err := DecodePayload(ev)
	if err != nil {
		t.Fatal(err)
	}
	u, ok := p.(*gen.ItemUpdatedPayload)
	if !ok {
		t.Fatalf("payload is %T", p)
	}
	if u.Version != 42 || u.Changes.Title == nil || u.Changes.Title.To != "New" {
		t.Errorf("payload = %+v", u)
	}
	if u.Changes.CycleId == nil || !u.Changes.CycleId.From.IsNull() {
		t.Errorf("cycle_id change = %+v", u.Changes.CycleId)
	}
}

func TestDecodePayloadUnknownType(t *testing.T) {
	_, err := DecodePayload(Event{Type: "item.teleported", Payload: map[string]any{}})
	if !errors.Is(err, ErrUnknownType) {
		t.Fatalf("err = %v, want ErrUnknownType", err)
	}
}

func TestEveryTypeHasAPayload(t *testing.T) {
	types := Types()
	if len(types) == 0 {
		t.Fatal("no event types")
	}
	for _, typ := range types {
		if newPayload(typ) == nil {
			t.Errorf("%s has no payload type", typ)
		}
	}
}
