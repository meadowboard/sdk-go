package meadowboard

import (
	"context"
	"errors"
	"iter"

	"github.com/oapi-codegen/nullable"
)

// ErrCursorRepeated means a list returned the same next_cursor twice, which
// would otherwise page forever.
var ErrCursorRepeated = errors.New("meadowboard: list returned the same cursor twice")

// PageFunc fetches one page of a cursor-paginated list. cursor is nil for
// the first page. It returns the page's items and its next_cursor.
type PageFunc[T any] func(ctx context.Context, cursor *string) (items []T, next nullable.Nullable[string], err error)

// All iterates over every item of a cursor-paginated list, fetching pages
// as needed. It stops after the page whose next_cursor is null or empty,
// at the first error, or when the loop breaks.
//
//	for it, err := range meadowboard.All(ctx, func(ctx context.Context, cursor *string) ([]gen.Item, nullable.Nullable[string], error) {
//		res, err := c.ListItemsWithResponse(ctx, projectID, &gen.ListItemsParams{Cursor: cursor})
//		if err == nil {
//			err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
//		}
//		if err != nil {
//			return nil, nil, err
//		}
//		return res.JSON200.Items, res.JSON200.NextCursor, nil
//	}) {
//		if err != nil {
//			return err
//		}
//		fmt.Println(it.Title)
//	}
func All[T any](ctx context.Context, fetch PageFunc[T]) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		var cursor *string
		seen := map[string]bool{}
		for {
			if err := ctx.Err(); err != nil {
				yield(zero, err)
				return
			}
			items, next, err := fetch(ctx, cursor)
			if err != nil {
				yield(zero, err)
				return
			}
			for _, it := range items {
				if !yield(it, nil) {
					return
				}
			}
			n, err := next.Get()
			if err != nil || n == "" {
				return // null or absent: last page
			}
			if seen[n] {
				yield(zero, ErrCursorRepeated)
				return
			}
			seen[n] = true
			cursor = &n
		}
	}
}
