// Command timesheet writes the time logged between two days as CSV, one
// row per worklog, latest day first: the day, whose time it is, the
// item's reference and title, the minutes and the note. It covers the
// items the token's actor can see, like the timesheet in the web client,
// and can be narrowed to one project.
//
//	go run ./examples/timesheet [-project <project-id>] <from> <to>
//
// Days are written as 2026-12-01.
package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/oapi-codegen/nullable"
	openapi_types "github.com/oapi-codegen/runtime/types"
)

func main() {
	project := flag.String("project", "", "only time spent in this project (a project ID)")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: timesheet [-project <project-id>] <from> <to>")
	}
	from, err := time.Parse(time.DateOnly, flag.Arg(0))
	if err != nil {
		log.Fatalf("invalid from day: %v", err)
	}
	to, err := time.Parse(time.DateOnly, flag.Arg(1))
	if err != nil {
		log.Fatalf("invalid to day: %v", err)
	}
	var projectID uuid.UUID
	if *project != "" {
		if projectID, err = uuid.Parse(*project); err != nil {
			log.Fatalf("invalid project ID: %v", err)
		}
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("timesheet-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, from, to, projectID, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run writes the worklogs from from to to as CSV. A zero projectID means
// every project.
func run(ctx context.Context, c *meadowboard.Client, from, to time.Time, projectID uuid.UUID, out io.Writer) error {
	params := gen.ListTimesheetEntriesParams{
		From: openapi_types.Date{Time: from},
		To:   openapi_types.Date{Time: to},
	}
	if projectID != uuid.Nil {
		params.ProjectId = &[]uuid.UUID{projectID}
	}
	entries := meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.TimesheetEntry, nullable.Nullable[string], error) {
		params.Cursor = cursor
		res, err := c.ListTimesheetEntriesWithResponse(ctx, &params)
		if err == nil {
			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
		}
		if err != nil {
			return nil, nil, err
		}
		if res.JSON200 == nil {
			return nil, nil, fmt.Errorf("unexpected response: %s", res.Status())
		}
		return res.JSON200.Entries, res.JSON200.NextCursor, nil
	})

	w := csv.NewWriter(out)
	if err := w.Write([]string{"day", "spent_by", "item", "title", "minutes", "note"}); err != nil {
		return err
	}
	for e, err := range entries {
		if err != nil {
			return err
		}
		// Whose time it is; worklogs from before spent_by existed are
		// the time of whoever logged them.
		spentBy := e.Worklog.ActorId
		if e.Worklog.SpentByActorId != nil {
			spentBy = *e.Worklog.SpentByActorId
		}
		if err := w.Write([]string{e.Worklog.SpentOn.String(), spentBy.String(), e.ItemRef, e.ItemTitle,
			strconv.Itoa(e.Worklog.Minutes), e.Worklog.Note}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
