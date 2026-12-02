// Command follow-events prints events as they happen and saves its cursor to
// a file, so a restart continues where it stopped.
//
//	go run ./examples/follow-events [cursor-file]
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
)

func main() {
	cursorFile := "meadowboard.cursor"
	if len(os.Args) > 1 {
		cursorFile = os.Args[1]
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("follow-events-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	err = run(ctx, &events.Feed{Client: c}, cursorFile, os.Stdout)
	switch {
	case errors.Is(err, context.Canceled):
	case errors.Is(err, events.ErrCursorTooOld):
		log.Fatalf("%v: delete %s to start from the oldest retained event", err, cursorFile)
	case err != nil:
		log.Fatal(err)
	}
}

func run(ctx context.Context, feed *events.Feed, cursorFile string, out io.Writer) error {
	after, err := loadCursor(cursorFile)
	if err != nil {
		return err
	}
	feed.After = after
	feed.Checkpoint = func(_ context.Context, seq int64) error { return saveCursor(cursorFile, seq) }
	return feed.Run(ctx, func(_ context.Context, ev events.Event) error {
		_, err := fmt.Fprintf(out, "%d\t%s\t%s\n", ev.Seq, ev.Type, ev.Actor.DisplayName)
		return err
	})
}

func loadCursor(path string) (int64, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
}

// saveCursor writes the cursor atomically, so a crash never leaves a
// truncated file behind.
func saveCursor(path string, seq int64) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(seq, 10)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
