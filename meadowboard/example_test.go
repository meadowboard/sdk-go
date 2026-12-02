package meadowboard_test

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
)

func ExampleNew() {
	c, err := meadowboard.New("https://example.meadowboard.com/v1",
		meadowboard.WithToken("token"),
		meadowboard.WithUserAgent("triage-bot/1.0 "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		log.Fatal(err)
	}

	res, err := c.GetItemWithResponse(context.Background(), uuid.MustParse("0193c9e2-0000-7000-8000-000000000001"))
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	var p *meadowboard.Problem
	switch {
	case errors.As(err, &p) && p.ReasonKey == "item.not_found":
		fmt.Println("no such item")
	case err != nil:
		log.Fatal(err)
	default:
		fmt.Println(res.JSON200.Item.Title)
	}
}
