package meadowboard

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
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
}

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
	return p
}
