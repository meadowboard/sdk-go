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
	"github.com/oapi-codegen/nullable"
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
	items := meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.Item, nullable.Nullable[string], error) {
		res, err := c.ListItemsWithResponse(ctx, projectID, &gen.ListItemsParams{Cursor: cursor})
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
	for it, err := range items {
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(out, "#%d\t%s\n", it.Number, it.Title); err != nil {
			return err
		}
	}
	return nil
}
