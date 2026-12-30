// Command import-csv creates items in a project from a CSV file, such as
// an export from another tracker or a spreadsheet. The first row names
// the columns; title is required, and description, status, priority and
// labels are used when present. Other columns are ignored.
//
// Without -apply it only prints what it would create and which values it
// couldn't map, so you can fix the file first.
//
//	go run ./examples/import-csv [-apply] <project-id> <file.csv>
//
// A status matches one of the project's statuses by name, ignoring case,
// or else a status category such as "In progress"; an empty status leaves
// the project's default. A priority is 0–4 or none, urgent, high, medium
// or low. Labels are separated by semicolons and must already exist in
// the project.
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

func main() {
	apply := flag.Bool("apply", false, "create the items instead of only printing them")
	flag.Parse()
	if flag.NArg() != 2 {
		log.Fatal("usage: import-csv [-apply] <project-id> <file.csv>")
	}
	projectID, err := uuid.Parse(flag.Arg(0))
	if err != nil {
		log.Fatalf("invalid project ID: %v", err)
	}
	f, err := os.Open(flag.Arg(1))
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("import-csv-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	if err := run(context.Background(), c, projectID, f, *apply, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

var priorities = map[string]int{"none": 0, "urgent": 1, "high": 2, "medium": 3, "low": 4}

func run(ctx context.Context, c *meadowboard.Client, projectID uuid.UUID, in io.Reader, apply bool, out io.Writer) error {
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
	project := res.JSON200

	r := csv.NewReader(in)
	header, err := r.Read()
	if err != nil {
		return fmt.Errorf("read the header row: %w", err)
	}
	col := map[string]int{}
	for i, name := range header {
		col[strings.ToLower(strings.TrimSpace(name))] = i
	}
	if _, ok := col["title"]; !ok {
		return errors.New("the file has no title column")
	}
	cell := func(row []string, name string) string {
		if i, ok := col[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}

	created := 0
	for line := 2; ; line++ {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		title := cell(row, "title")
		if title == "" {
			fmt.Fprintf(out, "row %d: skipped, no title\n", line)
			continue
		}
		args := gen.CreateItemArgs{ProjectId: projectID, Title: title}
		if d := cell(row, "description"); d != "" {
			args.BodyMd = &d
		}
		var notes []string
		if s := cell(row, "status"); s != "" {
			if id, ok := matchStatus(project.Statuses, s); ok {
				args.StatusId = &id
			} else {
				notes = append(notes, fmt.Sprintf("no status %q", s))
			}
		}
		if p := cell(row, "priority"); p != "" {
			n, err := strconv.Atoi(p)
			if named, ok := priorities[strings.ToLower(p)]; ok {
				n, err = named, nil
			}
			if err == nil && n >= 0 && n <= 4 {
				args.Priority = &n
			} else {
				notes = append(notes, fmt.Sprintf("no priority %q", p))
			}
		}
		var labels []uuid.UUID
		for name := range strings.SplitSeq(cell(row, "labels"), ";") {
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			if id, ok := matchLabel(project.Labels, name); ok {
				labels = append(labels, id)
			} else {
				notes = append(notes, fmt.Sprintf("no label %q", name))
			}
		}
		if len(labels) > 0 {
			args.LabelIds = &labels
		}

		what := "would create"
		if apply {
			if args.ItemId, err = uuid.NewV7(); err != nil {
				return err
			}
			result, err := mutations.CreateItem(ctx, c, args)
			if err != nil {
				return fmt.Errorf("row %d: %w", line, err)
			}
			what = string(result.Status)
			created++
		}
		fmt.Fprintf(out, "row %d: %s %q", line, what, title)
		if len(notes) > 0 {
			fmt.Fprintf(out, " (%s)", strings.Join(notes, ", "))
		}
		fmt.Fprintln(out)
	}
	if apply {
		fmt.Fprintf(out, "%d items submitted to %s.\n", created, project.Project.Key)
	}
	return nil
}

// matchStatus finds the status named s, ignoring case, or else the first
// status of the category s names, such as "In progress".
func matchStatus(statuses []gen.Status, s string) (uuid.UUID, bool) {
	for _, st := range statuses {
		if name, err := st.Name.Get(); err == nil && strings.EqualFold(name, s) {
			return st.Id, true
		}
	}
	category := strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToLower(s))
	for _, st := range statuses {
		if string(st.Category) == category {
			return st.Id, true
		}
	}
	return uuid.Nil, false
}

func matchLabel(labels []gen.Label, name string) (uuid.UUID, bool) {
	for _, l := range labels {
		if strings.EqualFold(l.Name, name) {
			return l.Id, true
		}
	}
	return uuid.Nil, false
}
