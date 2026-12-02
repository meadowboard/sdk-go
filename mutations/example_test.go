package mutations_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/oapi-codegen/nullable"
)

var (
	ctx    = context.Background()
	c      *meadowboard.Client
	item   gen.Item
	doneID = uuid.MustParse("0193c9e2-0000-7000-8000-000000000003")
)

func ExampleSetStatus() {
	res, err := mutations.SetStatus(ctx, c,
		gen.SetStatusArgs{ItemId: item.Id, StatusId: doneID},
		mutations.WithBaseItemVersion(item.Version))
	var p *meadowboard.Problem
	switch {
	case errors.As(err, &p) && p.ReasonKey == "item.not_found":
		fmt.Println("the item is gone")
	case err != nil:
		log.Fatal(err)
	case res.Status == mutations.Proposed:
		fmt.Println("a person will review the change")
	case res.Status == mutations.Conflict:
		fmt.Println("someone else changed the item; reload and retry")
	}
}

func ExampleUpdateItemFields() {
	args := gen.UpdateItemFieldsArgs{ItemId: item.Id}
	title := "Fix login on Safari"
	args.Fields.Title = &title                                  // set
	args.Fields.CycleId = nullable.NewNullNullable[uuid.UUID]() // clear
	// Fields left unset keep their current values.
	if _, err := mutations.UpdateItemFields(ctx, c, args); err != nil {
		log.Fatal(err)
	}
}

func ExamplePropose() {
	duplicateOf := uuid.MustParse("0193c9e2-0000-7000-8000-000000000001")
	_, err := mutations.Propose(ctx, c, mutations.Proposal{
		Name: mutations.NameLinkItems,
		Args: gen.LinkItemsArgs{
			FromItemId: item.Id,
			ToItemId:   duplicateOf,
			Kind:       gen.LinkItemsArgsKindDuplicates,
		},
		Rationale: "Same crash and stack trace as #12.",
	})
	if err != nil {
		log.Fatal(err)
	}
}

func ExampleCatalog() {
	// Check up front whether a token may submit a mutation directly.
	granted := map[string]bool{"items:read": true, "items:propose": true}
	info := mutations.Catalog[mutations.NameSetStatus]
	for _, scope := range info.Scopes {
		if !granted[scope] {
			fmt.Printf("setStatus needs %s; propose it instead\n", scope)
		}
	}
	if info.Risk == "high" {
		fmt.Println("agents with auto_low_risk autonomy get a proposal")
	}
}
