// Command list-items prints every item in a project, following next_cursor
// until the last page.
//
//	go run ./examples/list-items <project-id>
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: list-items <project-id>")
	}
	projectID, err := uuid.Parse(os.Args[1])
	if err != nil {
		log.Fatalf("invalid project ID: %v", err)
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("list-items-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, projectID, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, out io.Writer) error {
	params := &gen.ListItemsParams{}
	for {
		res, err := c.ListItemsWithResponse(ctx, projectID, params)
		if err != nil {
			return err
		}
		if err := meadowboard.CheckResponse(res.HTTPResponse, res.Body); err != nil {
			return err
		}
		page := res.JSON200
		if page == nil {
			return fmt.Errorf("unexpected response: %s", res.Status())
		}
		if page.Items != nil {
			for _, it := range *page.Items {
				fmt.Fprintf(out, "#%d\t%s\n", it.Number, it.Title)
			}
		}
		next, err := page.NextCursor.Get()
		if err != nil || next == "" {
			return nil // no more pages
		}
		params.Cursor = &next
	}
}
