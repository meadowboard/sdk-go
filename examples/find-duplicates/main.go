// Command find-duplicates is a triage agent that keeps a person in the
// loop. It follows the event feed. For every new item it asks the server
// for semantically similar items. When the closest one scores at least the
// threshold, it proposes a "duplicates" link for a person to review,
// instead of linking the items itself.
//
//	MEADOWBOARD_URL=... MEADOWBOARD_TOKEN=... go run ./examples/find-duplicates [-min-score 0.9]
//
// The token needs the items:read and items:propose scopes. Similarity
// search needs an embedding provider configured for the workspace.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

func main() {
	minScore := flag.Float64("min-score", 0.9, "propose a link only at or above this similarity (0 to 1)")
	flag.Parse()
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("find-duplicates-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	a := &agent{
		client:   c,
		feed:     &events.Feed{Client: c},
		submit:   &mutations.Submitter{Client: c},
		minScore: float32(*minScore),
		log:      os.Stdout,
	}
	if err := a.run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

type agent struct {
	client   *meadowboard.Client
	feed     *events.Feed
	submit   *mutations.Submitter
	minScore float32
	log      io.Writer
}

func (a *agent) run(ctx context.Context) error {
	return a.feed.Run(ctx, func(ctx context.Context, ev events.Event) error {
		p, err := events.DecodePayload(ev)
		if errors.Is(err, events.ErrUnknownType) {
			return nil // a newer server can send types this SDK does not know
		}
		if err != nil {
			return err
		}
		if created, ok := p.(*gen.ItemCreatedPayload); ok {
			return a.triage(ctx, created.Item)
		}
		return nil
	})
}

func (a *agent) triage(ctx context.Context, item gen.Item) error {
	best, err := a.closest(ctx, item.Id)
	var problem *meadowboard.Problem
	if errors.As(err, &problem) && problem.ReasonKey == "search.embeddings_unavailable" {
		// The workspace has no embedding provider, or is still embedding
		// items for a new model. Skip this item rather than stopping.
		_, err = fmt.Fprintf(a.log, "#%d: similarity search unavailable, skipped\n", item.Number)
		return err
	}
	if err != nil || best == nil {
		return err
	}

	proposalID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	// A proposal holds the mutation's args as a JSON object. Build them from
	// the typed args so the compiler checks the field names.
	args, err := asObject(gen.LinkItemsArgs{
		FromItemId: item.Id,
		ToItemId:   best.Item.Id,
		Kind:       gen.LinkItemsArgsKindDuplicates,
	})
	if err != nil {
		return err
	}
	rationale := fmt.Sprintf("#%d looks like a duplicate of #%d %q (similarity %.2f).",
		item.Number, best.Item.Number, best.Item.Title, best.Score)
	_, err = a.submit.CreateProposal(ctx, gen.CreateProposalArgs{
		ProposalId: proposalID,
		Mutation: gen.ProposedMutation{
			Name:    gen.ProposedMutationName(mutations.NameLinkItems),
			Version: mutations.Catalog[mutations.NameLinkItems].Version,
			Args:    args,
		},
		RationaleMd: &rationale,
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(a.log, "#%d: proposed as a duplicate of #%d (%.2f)\n", item.Number, best.Item.Number, best.Score)
	return err
}

// closest returns the most similar other item at or above the threshold,
// or nil if there is none.
func (a *agent) closest(ctx context.Context, itemID uuid.UUID) (*gen.SimilarItem, error) {
	limit := 1
	res, err := a.client.FindSimilarItemsWithResponse(ctx, gen.FindSimilarItemsJSONRequestBody{
		ItemId:   &itemID,
		Limit:    &limit,
		MinScore: &a.minScore,
	})
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return nil, err
	}
	if res.JSON200 == nil {
		return nil, fmt.Errorf("unexpected response: %s", res.Status())
	}
	// Results are closest first. Check the score too, in case the server
	// ignores min_score.
	if len(res.JSON200.Results) == 0 || res.JSON200.Results[0].Score < a.minScore {
		return nil, nil
	}
	return &res.JSON200.Results[0], nil
}

func asObject(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(raw, &m)
}
