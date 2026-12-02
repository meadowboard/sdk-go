package events_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
)

var (
	ctx = context.Background()
	c   *meadowboard.Client
)

// loadCursor and saveCursor stand in for your own storage.
func loadCursor() int64                               { return 0 }
func saveCursor(ctx context.Context, seq int64) error { return nil }

func ExampleFeed_Run() {
	feed := &events.Feed{
		Client:     c,
		After:      loadCursor(),
		Checkpoint: saveCursor, // resume here after a restart
	}
	err := feed.Run(ctx, func(ctx context.Context, ev events.Event) error {
		p, err := events.DecodePayload(ev)
		if errors.Is(err, events.ErrUnknownType) {
			return nil // a newer server can send types this SDK does not know
		}
		if err != nil {
			return err
		}
		switch p := p.(type) {
		case *gen.ItemCreatedPayload:
			fmt.Printf("#%d created: %s\n", p.Item.Number, p.Item.Title)
		case *gen.CommentCreatedPayload:
			fmt.Println("new comment on", p.Comment.ItemId)
		}
		return nil // returning an error stops the feed without advancing the cursor
	})
	if errors.Is(err, events.ErrCursorTooOld) {
		log.Fatal("the cursor is older than the retained log: take a snapshot and start again")
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}
