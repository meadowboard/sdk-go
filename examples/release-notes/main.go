// Command release-notes prints release notes for a project's release as
// Markdown, one line for each item of the release in a done status, in
// the order they were finished, and with -apply saves them as the
// release's description. A person usually edits the notes afterwards;
// this is a starting point.
//
//	go run ./examples/release-notes [-apply] <project-id> <release-name>
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/oapi-codegen/nullable"
)

func main() {
	apply := flag.Bool("apply", false, "save the notes as the release's description instead of only printing them")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: release-notes [-apply] <project-id> <release-name>")
	}
	projectID, err := uuid.Parse(flag.Arg(0))
	if err != nil {
		log.Fatalf("invalid project ID: %v", err)
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("release-notes-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, projectID, flag.Arg(1), *apply, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, name string, apply bool, out io.Writer) error {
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
	var release *gen.Release
	for i, r := range res.JSON200.Releases {
		// Release names are unique in a project, ignoring case.
		if strings.EqualFold(r.Name, name) {
			release = &res.JSON200.Releases[i]
		}
	}
	if release == nil {
		_, err := fmt.Fprintf(out, "The project has no release named %s.\n", name)
		return err
	}

	// Filters are plain JSON (specs/filters.md); the generated ItemFilter
	// reads it like the server does.
	var filter gen.ItemFilter
	if err := json.Unmarshal(fmt.Appendf(nil, `{"all":[
		{"field":"release","op":"in","value":[%q]},
		{"field":"status_category","op":"in","value":["done"]}]}`,
		release.Id), &filter); err != nil {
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
	var notes strings.Builder
	for it, err := range items {
		if err != nil {
			return err
		}
		fmt.Fprintf(&notes, "- %s (%s-%d)\n", it.Title, res.JSON200.Project.Key, it.Number)
	}
	if notes.Len() == 0 {
		_, err := fmt.Fprintf(out, "Nothing in %s is finished yet.\n", release.Name)
		return err
	}
	if _, err := io.WriteString(out, notes.String()); err != nil {
		return err
	}
	if !apply {
		return nil
	}

	text := strings.TrimSuffix(notes.String(), "\n")
	args := gen.UpdateReleaseArgs{ReleaseId: release.Id}
	args.Fields.DescriptionMd = &text
	result, err := mutations.UpdateRelease(ctx, c, args)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Saved as the description of %s: %s\n", release.Name, result.Status)
	return err
}
