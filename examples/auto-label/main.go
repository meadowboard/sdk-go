// Command auto-label is a small agent: it follows the event feed and adds a
// label to every new item whose title contains a keyword. It shows the event
// feed, typed event payloads and typed mutations working together.
//
//	MEADOWBOARD_URL=... MEADOWBOARD_TOKEN=... go run ./examples/auto-label <label-id> <keyword>
//
// The token needs the items:write scope. Changes the agent may not make
// directly come back as proposals for a person to review.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: auto-label <label-id> <keyword>")
	}
	labelID, err := uuid.Parse(os.Args[1])
	if err != nil {
		log.Fatalf("label id: %v", err)
	}
	c, err := meadowboard.New(os.Getenv("MEADOWBOARD_URL"),
		meadowboard.WithToken(os.Getenv("MEADOWBOARD_TOKEN")),
		meadowboard.WithUserAgent("auto-label-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	a := &agent{
		feed:    &events.Feed{Client: c},
		submit:  &mutations.Submitter{Client: c},
		labelID: labelID,
		keyword: os.Args[2],
		log:     os.Stdout,
	}
	if err := a.run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Fatal(err)
	}
}

type agent struct {
	feed    *events.Feed
	submit  *mutations.Submitter
	labelID uuid.UUID
	keyword string
	log     io.Writer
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
		created, ok := p.(*gen.ItemCreatedPayload)
		if !ok || !strings.Contains(strings.ToLower(created.Item.Title), strings.ToLower(a.keyword)) {
			return nil
		}
		// addLabel is idempotent, so handling the same event again after a
		// restart is harmless.
		res, err := a.submit.AddLabel(ctx, gen.AddLabelArgs{ItemId: created.Item.Id, LabelId: a.labelID})
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(a.log, "#%d %s: %s\n", created.Item.Number, created.Item.Title, res.Status)
		return err
	})
}
