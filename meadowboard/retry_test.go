package meadowboard_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/sdk-go/meadowboard"
)

func TestCheckResponseRetryAfter(t *testing.T) {
	future := time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)
	farFuture := time.Now().Add(30 * 24 * time.Hour).UTC().Format(http.TimeFormat)
	tests := []struct {
		name   string
		status int
		header string
		min    time.Duration
		max    time.Duration
	}{
		{name: "seconds on 429", status: 429, header: "7", min: 7 * time.Second, max: 7 * time.Second},
		{name: "seconds on 503", status: 503, header: "2", min: 2 * time.Second, max: 2 * time.Second},
		{name: "HTTP date", status: 503, header: future, min: 80 * time.Second, max: 91 * time.Second},
		{name: "date in the past", status: 429, header: "Wed, 21 Oct 2015 07:28:00 GMT"},
		{name: "garbage", status: 429, header: "soon"},
		{name: "negative", status: 429, header: "-5"},
		{name: "huge values are capped at a day", status: 429, header: "999999999", min: 24 * time.Hour, max: 24 * time.Hour},
		{name: "far-future dates are capped at a day", status: 503, header: farFuture, min: 24 * time.Hour, max: 24 * time.Hour},
		{name: "surrounding spaces", status: 429, header: " 3 ", min: 3 * time.Second, max: 3 * time.Second},
		{name: "zero", status: 429, header: "0"},
		{name: "fraction", status: 429, header: "1.5"},
		{name: "ignored on other statuses", status: 500, header: "7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tt.status, Header: http.Header{"Retry-After": {tt.header}}}
			var p *meadowboard.Problem
			if !errors.As(meadowboard.CheckResponse(resp, nil), &p) {
				t.Fatal("want *Problem")
			}
			if p.RetryAfter < tt.min || p.RetryAfter > tt.max {
				t.Errorf("RetryAfter = %v, want between %v and %v", p.RetryAfter, tt.min, tt.max)
			}
		})
	}
}

func TestRetryDelay(t *testing.T) {
	slow := &meadowboard.Problem{Status: 429, RetryAfter: 5 * time.Second}
	tests := []struct {
		name    string
		err     error
		backoff time.Duration
		limit   time.Duration
		want    time.Duration
	}{
		{name: "plain error uses backoff", err: errors.New("dial"), backoff: time.Second, limit: time.Minute, want: time.Second},
		{name: "Retry-After wins when longer", err: slow, backoff: time.Second, limit: time.Minute, want: 5 * time.Second},
		{name: "backoff wins when longer", err: slow, backoff: 10 * time.Second, limit: time.Minute, want: 10 * time.Second},
		{name: "wrapped problem", err: fmt.Errorf("submit: %w", slow), backoff: time.Second, limit: time.Minute, want: 5 * time.Second},
		{name: "capped by the limit", err: slow, backoff: time.Second, limit: 2 * time.Second, want: 2 * time.Second},
		{name: "no limit", err: slow, backoff: time.Second, want: 5 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := meadowboard.RetryDelay(tt.err, tt.backoff, tt.limit); got != tt.want {
				t.Errorf("RetryDelay = %v, want %v", got, tt.want)
			}
		})
	}
}
