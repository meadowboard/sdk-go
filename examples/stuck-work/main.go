// Command stuck-work lists the items of a project that have been in
// progress or in review for longer than 85% of the project's recently
// finished work took: the work most likely to be stuck. It reads the
// 85th percentile from the cycle time insight's summary, then queries the
// items that entered their status before that long ago, oldest first.
//
//	go run ./examples/stuck-work <project-id>
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

// weeks is how much finished work the threshold is based on.
const weeks = 12

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: stuck-work <project-id>")
	}
	projectID, err := uuid.Parse(os.Args[1])
	if err != nil {
		log.Fatalf("invalid project ID: %v", err)
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("stuck-work-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, projectID, time.Now(), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, now time.Time, out io.Writer) error {
	threshold, err := finishedWithin(ctx, c, projectID, now)
	if err != nil {
		return err
	}
	if threshold == 0 {
		_, err := fmt.Fprintf(out, "No work finished in the last %d weeks to compare with.\n", weeks)
		return err
	}
	if _, err := fmt.Fprintf(out, "85%% of the work finished in the last %d weeks took %s or less. Taking longer:\n", weeks, days(threshold)); err != nil {
		return err
	}

	// Filters are plain JSON (specs/filters.md); the generated ItemFilter
	// reads it like the server does.
	var filter gen.ItemFilter
	if err := json.Unmarshal(fmt.Appendf(nil, `{"all":[
		{"field":"project","op":"in","value":[%q]},
		{"field":"status_category","op":"in","value":["in_progress","review"]},
		{"field":"status_changed_at","op":"before","value":%q}]}`,
		projectID, now.Add(-threshold).UTC().Format(time.RFC3339)), &filter); err != nil {
		return err
	}
	asc := gen.ItemOrderDirection("asc")
	query := gen.ItemQuery{Filter: &filter, OrderBy: &gen.ItemOrder{Field: "status_changed_at", Direction: &asc}}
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
	found := false
	for it, err := range items {
		if err != nil {
			return err
		}
		found = true
		age := "?"
		if it.StatusChangedAt != nil {
			age = days(now.Sub(*it.StatusChangedAt))
		}
		if _, err := fmt.Fprintf(out, "#%d\t%s\t%s\n", it.Number, age, it.Title); err != nil {
			return err
		}
	}
	if !found {
		_, err := fmt.Fprintln(out, "Nothing.")
		return err
	}
	return nil
}

// finishedWithin returns how long 85% of the project's work finished in
// the last weeks took, or 0 when none was finished.
func finishedWithin(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, now time.Time) (time.Duration, error) {
	var filter gen.ItemFilter
	if err := json.Unmarshal(fmt.Appendf(nil, `{"field":"project","op":"in","value":[%q]}`, projectID), &filter); err != nil {
		return 0, err
	}
	week := gen.InsightQueryInterval("week")
	today := now.UTC()
	res, err := c.GetInsightSeriesWithResponse(ctx, gen.InsightQuery{
		Chart:    gen.InsightQueryChart("cycle_time"),
		Filter:   &filter,
		From:     openapi_types.Date{Time: today.AddDate(0, 0, -7*weeks+1)},
		To:       openapi_types.Date{Time: today},
		Interval: &week,
	})
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	if err != nil {
		return 0, err
	}
	if res.JSON200 == nil {
		return 0, fmt.Errorf("unexpected response: %s", res.Status())
	}
	if res.JSON200.Summary == nil {
		return 0, errors.New("the server is too old to summarise insights (needs specs-v0.7.0)")
	}
	p85 := (*res.JSON200.Summary)["p85_hours"]
	if p85 == nil {
		return 0, nil
	}
	return time.Duration(float64(*p85) * float64(time.Hour)), nil
}

// days formats a duration as whole days, or hours under a day.
func days(d time.Duration) string {
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Round(time.Hour)/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d.Round(24*time.Hour)/(24*time.Hour)))
}
