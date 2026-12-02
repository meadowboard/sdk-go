package mutations

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

// Proposal is a mutation to propose for a person to review instead of
// applying it.
type Proposal struct {
	// Name is a mutation the spec allows in a proposal, e.g. NameLinkItems.
	Name string
	// Args are the mutation's generated args type, e.g. gen.LinkItemsArgs,
	// or anything else that encodes to a JSON object.
	Args any
	// Rationale tells the reviewer why the change is proposed (Markdown).
	Rationale string
	// BaseItemVersion is the item version the proposed change is based on.
	// When the proposal is approved, the server checks it against the item
	// as it is then. Use this, not WithBaseItemVersion, for the proposed
	// change.
	BaseItemVersion *int
	// ID is the new proposal's id. Zero means a UUIDv7 is generated.
	ID uuid.UUID
}

// Propose submits createProposal holding p's mutation at its latest version.
// The token needs the items:propose scope.
func Propose(ctx context.Context, c *meadowboard.Client, p Proposal, opts ...Option) (*Result, error) {
	return (&Submitter{Client: c}).Propose(ctx, p, opts...)
}

// Propose submits createProposal holding p's mutation at its latest
// version. The proposal id is fixed before the first attempt, so retries
// never create a second proposal.
func (s *Submitter) Propose(ctx context.Context, p Proposal, opts ...Option) (*Result, error) {
	args, err := proposalArgs(p)
	if err != nil {
		return nil, err
	}
	return s.CreateProposal(ctx, args, opts...)
}

func proposalArgs(p Proposal) (gen.CreateProposalArgs, error) {
	name := gen.ProposedMutationName(p.Name)
	info, ok := Catalog[p.Name]
	if !ok || !name.Valid() {
		return gen.CreateProposalArgs{}, fmt.Errorf("mutations: %q cannot be proposed", p.Name)
	}
	raw, err := json.Marshal(p.Args)
	if err != nil {
		return gen.CreateProposalArgs{}, fmt.Errorf("mutations: encode %s args: %w", p.Name, err)
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil || args == nil {
		return gen.CreateProposalArgs{}, fmt.Errorf("mutations: %s args must encode to a JSON object", p.Name)
	}
	id := p.ID
	if id == uuid.Nil {
		if id, err = uuid.NewV7(); err != nil {
			return gen.CreateProposalArgs{}, err
		}
	}
	out := gen.CreateProposalArgs{
		ProposalId: id,
		Mutation:   gen.ProposedMutation{Name: name, Version: info.Version, Args: args},
	}
	if p.BaseItemVersion != nil {
		v := *p.BaseItemVersion
		out.Mutation.Base = &gen.MutationBase{ItemVersion: &v}
	}
	if p.Rationale != "" {
		out.RationaleMd = &p.Rationale
	}
	return out, nil
}
