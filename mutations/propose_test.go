package mutations

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

var linkArgs = gen.LinkItemsArgs{
	FromItemId: itemID,
	ToItemId:   cycleID,
	Kind:       gen.LinkItemsArgsKindDuplicates,
}

func TestProposeBuildsCreateProposal(t *testing.T) {
	c, got := server(t, nil, `{"status":"applied","seq":5}`)
	v := 3
	if _, err := Propose(context.Background(), c, Proposal{
		Name:            NameLinkItems,
		Args:            linkArgs,
		Rationale:       "Same crash.",
		BaseItemVersion: &v,
	}); err != nil {
		t.Fatal(err)
	}
	m := (*got)[0]
	if m.Name != NameCreateProposal || m.Version != Catalog[NameCreateProposal].Version {
		t.Errorf("name/version = %s/%d", m.Name, m.Version)
	}
	if m.Base != nil {
		t.Errorf("envelope base = %v, want none", m.Base)
	}
	id, err := uuid.Parse(m.Args["proposal_id"].(string))
	if err != nil || id.Version() != 7 {
		t.Errorf("proposal_id = %v, want a UUIDv7", m.Args["proposal_id"])
	}
	if m.Args["rationale_md"] != "Same crash." {
		t.Errorf("rationale_md = %v", m.Args["rationale_md"])
	}
	want := map[string]any{
		"name":    "linkItems",
		"version": float64(Catalog[NameLinkItems].Version),
		"args": map[string]any{
			"from_item_id": itemID.String(),
			"to_item_id":   cycleID.String(),
			"kind":         "duplicates",
		},
		"base": map[string]any{"item_version": float64(3)},
	}
	if !reflect.DeepEqual(m.Args["mutation"], want) {
		t.Errorf("mutation = %v\nwant %v", m.Args["mutation"], want)
	}
}

func TestProposeOmitsOptionalFields(t *testing.T) {
	c, got := server(t, nil, `{"status":"applied"}`)
	id := uuid.Must(uuid.NewV7())
	if _, err := Propose(context.Background(), c, Proposal{Name: NameLinkItems, Args: linkArgs, ID: id}); err != nil {
		t.Fatal(err)
	}
	m := (*got)[0]
	if _, ok := m.Args["rationale_md"]; ok {
		t.Error("rationale_md is set")
	}
	if _, ok := m.Args["mutation"].(map[string]any)["base"]; ok {
		t.Error("mutation base is set")
	}
	if m.Args["proposal_id"] != id.String() {
		t.Errorf("proposal_id = %v, want %s", m.Args["proposal_id"], id)
	}
}

func TestProposeRetriesWithTheSameProposal(t *testing.T) {
	c, got := server(t, []int{503}, `{"status":"applied"}`)
	s := &Submitter{Client: c, minBackoff: time.Millisecond}
	if _, err := s.Propose(context.Background(), Proposal{Name: NameLinkItems, Args: linkArgs}); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 2 {
		t.Fatalf("got %d requests, want 2", len(*got))
	}
	if !reflect.DeepEqual((*got)[0], (*got)[1]) {
		t.Errorf("retry differs:\n%+v\n%+v", (*got)[0], (*got)[1])
	}
}

func TestProposeRejectsInvalidProposals(t *testing.T) {
	tests := []struct {
		name string
		p    Proposal
		want string
	}{
		{"not proposable", Proposal{Name: NameCreateAgent, Args: map[string]any{}}, "cannot be proposed"},
		{"unknown", Proposal{Name: "teleportItem", Args: map[string]any{}}, "cannot be proposed"},
		{"args not an object", Proposal{Name: NameLinkItems, Args: []string{"x"}}, "JSON object"},
		{"nil args", Proposal{Name: NameLinkItems}, "JSON object"},
		{"unencodable args", Proposal{Name: NameLinkItems, Args: func() {}}, "encode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, got := server(t, nil, `{"status":"applied"}`)
			_, err := Propose(context.Background(), c, tt.p)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want it to mention %q", err, tt.want)
			}
			if len(*got) != 0 {
				t.Errorf("sent %d requests, want none", len(*got))
			}
		})
	}
}
