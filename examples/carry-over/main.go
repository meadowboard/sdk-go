// Command carry-over lists the unfinished items of a project's last ended
// cycle and, with -apply, moves them on to the next cycle, as a team does
// when a sprint ends. Done and cancelled items stay where they were
// finished, so velocity keeps counting them there. Each move passes the
// item's version as its base, so an item someone changed in the meantime
// comes back as a conflict instead of being overwritten.
//
//	go run ./examples/carry-over [-apply] <project-id>
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/oapi-codegen/nullable"
)

func main() {
	apply := flag.Bool("apply", false, "move the items instead of only listing them")
	flag.Parse()
	if flag.NArg() != 1 {
		log.Fatal("usage: carry-over [-apply] <project-id>")
	}
	projectID, err := uuid.Parse(flag.Arg(0))
	if err != nil {
		log.Fatalf("invalid project ID: %v", err)
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("carry-over-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, projectID, time.Now(), *apply, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, now time.Time, apply bool, out io.Writer) error {
	res, err := c.GetProjectWithResponse(ctx, projectID)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return err
	}
	if res.JSON200 == nil {
		return fmt.Errorf("unexpected response: %s", res.Status())
	}
	ended, next := cycles(res.JSON200.Cycles, now)
	if ended == nil {
		_, err := fmt.Fprintln(out, "No cycle has ended yet.")
		return err
	}
	if next == nil {
		_, err := fmt.Fprintf(out, "No cycle comes after %s.\n", ended.Name)
		return err
	}

	// Filters are plain JSON (specs/filters.md); the generated ItemFilter
	// reads it like the server does.
	var filter gen.ItemFilter
	if err := json.Unmarshal(fmt.Appendf(nil, `{"all":[
		{"field":"cycle","op":"in","value":[%q]},
		{"field":"status_category","op":"not_in","value":["done","cancelled"]}]}`,
		ended.Id), &filter); err != nil {
		return err
	}
	asc := gen.ItemOrderDirection("asc")
	query := gen.ItemQuery{Filter: &filter, OrderBy: &gen.ItemOrder{Field: "priority", Direction: &asc}}
	items := meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.Item, nullable.Nullable[string], error) {
		res, err := c.QueryItemsWithResponse(ctx, &gen.QueryItemsParams{Cursor: cursor}, query)
		if err == nil {
			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
		}
		if err != nil {
			return nil, nil, err
		}
		if res.JSON200 == nil {
			return nil, nil, fmt.Errorf("unexpected response: %s", res.Status())
		}
		return res.JSON200.Items, res.JSON200.NextCursor, nil
	})
	var open []gen.Item
	for it, err := range items {
		if err != nil {
			return err
		}
		open = append(open, it)
	}
	if len(open) == 0 {
		_, err := fmt.Fprintf(out, "%s finished everything planned in it.\n", ended.Name)
		return err
	}
	if !apply {
		if _, err := fmt.Fprintf(out, "%s left %d open; run with -apply to move them to %s:\n", ended.Name, len(open), next.Name); err != nil {
			return err
		}
		for _, it := range open {
			if _, err := fmt.Fprintf(out, "#%d\t%s\n", it.Number, it.Title); err != nil {
				return err
			}
		}
		return nil
	}

	if _, err := fmt.Fprintf(out, "Moving %d open items from %s to %s:\n", len(open), ended.Name, next.Name); err != nil {
		return err
	}
	for _, it := range open {
		args := gen.UpdateItemFieldsArgs{ItemId: it.Id}
		args.Fields.CycleId = nullable.NewNullableWithValue(next.Id)
		result, err := mutations.UpdateItemFields(ctx, c, args, mutations.WithBaseItemVersion(it.Version))
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "#%d\t%s\t%s\n", it.Number, result.Status, it.Title); err != nil {
			return err
		}
	}
	return nil
}

// cycles returns the cycle that ended last before today and the first
// cycle that starts after it, or nil for either when there is none.
func cycles(all []gen.Cycle, now time.Time) (ended, next *gen.Cycle) {
	today := now.Format(time.DateOnly)
	sorted := slices.Clone(all)
	slices.SortFunc(sorted, func(a, b gen.Cycle) int { return a.StartsOn.Time.Compare(b.StartsOn.Time) })
	for i := range sorted {
		if sorted[i].EndsOn.Format(time.DateOnly) < today {
			ended = &sorted[i]
		}
	}
	if ended == nil {
		return nil, nil
	}
	for i := range sorted {
		if sorted[i].StartsOn.After(ended.StartsOn.Time) {
			return ended, &sorted[i]
		}
	}
	return ended, nil
}
