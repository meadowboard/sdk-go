package meadowboard_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/oapi-codegen/nullable"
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

func ExampleAll() {
	// Three pages of numbers. In real code, fetch calls a list operation such
	// as ListItemsWithResponse and returns its items and next_cursor.
	pages := map[string]struct {
		items []int
		next  string
	}{
		"":   {[]int{1, 2}, "p2"},
		"p2": {[]int{3, 4}, "p3"},
		"p3": {[]int{5}, ""},
	}
	fetch := func(_ context.Context, cursor *string) ([]int, nullable.Nullable[string], error) {
		key := ""
		if cursor != nil {
			key = *cursor
		}
		p := pages[key]
		if p.next == "" {
			return p.items, nullable.NewNullNullable[string](), nil
		}
		return p.items, nullable.NewNullableWithValue(p.next), nil
	}

	for n, err := range meadowboard.All(context.Background(), fetch) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Print(n, " ")
	}
	fmt.Println()
	// Output: 1 2 3 4 5
}

func ExampleRetryDelay() {
	// A 429 whose Retry-After asked for 10 seconds.
	err := meadowboard.CheckResponse(&http.Response{
		StatusCode: http.StatusTooManyRequests,
		Header:     http.Header{"Retry-After": {"10"}},
	}, nil)

	// The server's delay wins over a shorter backoff, and the limit caps both.
	fmt.Println(meadowboard.RetryDelay(err, time.Second, time.Minute))
	fmt.Println(meadowboard.RetryDelay(err, time.Second, 5*time.Second))
	fmt.Println(meadowboard.RetryDelay(errors.New("network down"), time.Second, time.Minute))
	// Output:
	// 10s
	// 5s
	// 1s
}
