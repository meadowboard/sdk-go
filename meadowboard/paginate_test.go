package meadowboard_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/oapi-codegen/nullable"
)

// pages serves numbered pages; pages[cursor] is (items, next).
type page struct {
	items []int
	next  nullable.Nullable[string]
}

func fetcher(pages map[string]page, calls *[]string) meadowboard.PageFunc[int] {
	return func(_ context.Context, cursor *string) ([]int, nullable.Nullable[string], error) {
		key := ""
		if cursor != nil {
			key = *cursor
		}
		*calls = append(*calls, key)
		p, ok := pages[key]
		if !ok {
			return nil, nil, errors.New("unknown cursor " + key)
		}
		return p.items, p.next, nil
	}
}

func collect(seq func(func(int, error) bool)) ([]int, error) {
	var got []int
	for v, err := range seq {
		if err != nil {
			return got, err
		}
		got = append(got, v)
	}
	return got, nil
}

func TestAll(t *testing.T) {
	tests := []struct {
		name      string
		pages     map[string]page
		want      []int
		wantCalls []string
		wantErr   error
	}{
		{
			name: "follows cursors until null",
			pages: map[string]page{
				"":   {items: []int{1, 2}, next: nullable.NewNullableWithValue("p2")},
				"p2": {items: []int{3}, next: nullable.NewNullableWithValue("p3")},
				"p3": {items: []int{4}, next: nullable.NewNullNullable[string]()},
			},
			want:      []int{1, 2, 3, 4},
			wantCalls: []string{"", "p2", "p3"},
		},
		{
			name:      "an empty cursor ends the list",
			pages:     map[string]page{"": {items: []int{1}, next: nullable.NewNullableWithValue("")}},
			want:      []int{1},
			wantCalls: []string{""},
		},
		{
			name: "an empty page in the middle continues",
			pages: map[string]page{
				"":   {items: nil, next: nullable.NewNullableWithValue("p2")},
				"p2": {items: []int{7}, next: nullable.NewNullNullable[string]()},
			},
			want:      []int{7},
			wantCalls: []string{"", "p2"},
		},
		{
			name: "a repeated cursor stops instead of looping",
			pages: map[string]page{
				"":   {items: []int{1}, next: nullable.NewNullableWithValue("p2")},
				"p2": {items: []int{2}, next: nullable.NewNullableWithValue("p2")},
			},
			want:      []int{1, 2},
			wantCalls: []string{"", "p2"},
			wantErr:   meadowboard.ErrCursorRepeated,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls []string
			got, err := collect(meadowboard.All(context.Background(), fetcher(tt.pages, &calls)))
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) || !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("got %v with calls %q, want %v with calls %q", got, calls, tt.want, tt.wantCalls)
			}
		})
	}
}

func TestAllStopsEarly(t *testing.T) {
	var calls []string
	pages := map[string]page{
		"":   {items: []int{1, 2}, next: nullable.NewNullableWithValue("p2")},
		"p2": {items: []int{3}, next: nullable.NewNullNullable[string]()},
	}
	for v := range meadowboard.All(context.Background(), fetcher(pages, &calls)) {
		if v == 1 {
			break
		}
	}
	if !slices.Equal(calls, []string{""}) {
		t.Errorf("calls = %q, want only the first page", calls)
	}
}

func TestAllReturnsFetchAndContextErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := func(context.Context, *string) ([]int, nullable.Nullable[string], error) { return nil, nil, boom }
	if _, err := collect(meadowboard.All(context.Background(), failing)); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var calls []string
	_, err := collect(meadowboard.All(ctx, fetcher(map[string]page{"": {items: []int{1}}}, &calls)))
	if !errors.Is(err, context.Canceled) || len(calls) != 0 {
		t.Errorf("err = %v, calls = %q; want context.Canceled before any call", err, calls)
	}
}
