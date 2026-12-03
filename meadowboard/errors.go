package meadowboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Problem is an RFC 9457 problem details error returned by the API.
//
// ReasonKey is a stable, localisable key. Match on it rather than on Title or
// Detail, which are human-readable and may be translated.
type Problem struct {
	Type      string `json:"type,omitempty"`
	Title     string `json:"title,omitempty"`
	Status    int    `json:"status,omitempty"`
	Detail    string `json:"detail,omitempty"`
	ReasonKey string `json:"reason_key,omitempty"`
	// Instance identifies this occurrence: urn:uuid:<request id>.
	Instance string `json:"instance,omitempty"`

	// RequestID is the server's id for the request, from the
	// Meadowboard-Request-Id response header or, failing that, Instance.
	// Include it in bug reports: operators use it to find the request in
	// the server logs.
	RequestID string `json:"-"`

	// RetryAfter is how long the server asked the client to wait before
	// retrying, from the Retry-After header of a 429 or 503 response. Zero
	// when the header is absent or invalid.
	RetryAfter time.Duration `json:"-"`
}

// RetryDelay returns how long to wait before retrying after err: the
// server's Retry-After if err is a *Problem that carries one, else backoff.
// The result never exceeds limit when limit is positive.
func RetryDelay(err error, backoff, limit time.Duration) time.Duration {
	d := backoff
	var p *Problem
	if errors.As(err, &p) && p.RetryAfter > d {
		d = p.RetryAfter
	}
	if limit > 0 && d > limit {
		d = limit
	}
	return d
}

// parseRetryAfter reads a Retry-After header in either form RFC 9110
// allows: delay-seconds or an HTTP date.
// Values above maxRetryAfter are capped, and invalid, zero or past values
// give zero.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		return time.Duration(min(secs, int64(maxRetryAfter/time.Second))) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return min(t.Sub(now), maxRetryAfter)
	}
	return 0
}

// RequestIDHeader is the response header that carries the server's id for
// the request.
const RequestIDHeader = "Meadowboard-Request-Id"

// maxRetryAfter caps a server's Retry-After, so a bad header cannot stall a
// client for longer than a day.
const maxRetryAfter = 24 * time.Hour

func (p *Problem) Error() string {
	msg := fmt.Sprintf("meadowboard: %d", p.Status)
	if p.Title != "" {
		msg += " " + p.Title
	}
	if p.ReasonKey != "" {
		msg += " (" + p.ReasonKey + ")"
	}
	if p.Detail != "" {
		msg += ": " + p.Detail
	}
	if p.RequestID != "" {
		msg += " [request " + p.RequestID + "]"
	}
	return msg
}

// CheckResponse returns nil for a 2xx response. Otherwise it returns a
// *Problem decoded from an application/problem+json body, or a *Problem built
// from the status code when the body is not a problem document.
func CheckResponse(resp *http.Response, body []byte) error {
	if resp == nil {
		return &Problem{Title: "no response"}
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	p := &Problem{}
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil &&
		(mt == "application/problem+json" || mt == "application/json") {
		_ = json.Unmarshal(body, p)
	}
	// The HTTP status code is authoritative (RFC 9457, section 3.1.2).
	p.Status = resp.StatusCode
	if p.Title == "" {
		p.Title = http.StatusText(resp.StatusCode)
	}
	p.RequestID = strings.TrimSpace(resp.Header.Get(RequestIDHeader))
	if p.RequestID == "" {
		p.RequestID = strings.TrimPrefix(p.Instance, "urn:uuid:")
		if p.RequestID == p.Instance {
			p.RequestID = "" // not a urn:uuid instance
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		p.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())
	}
	return p
}
