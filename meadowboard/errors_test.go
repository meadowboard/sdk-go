package meadowboard_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/meadowboard/sdk-go/meadowboard"
)

func TestCheckResponse(t *testing.T) {
	tests := []struct {
		name        string
		status      int
		contentType string
		body        string
		requestID   string
		want        *meadowboard.Problem
	}{
		{name: "success", status: 200, contentType: "application/json", body: `{}`, want: nil},
		{name: "no content", status: 204, want: nil},
		{
			name:        "problem document",
			status:      404,
			contentType: "application/problem+json",
			body:        `{"type":"about:blank","title":"Not Found","status":404,"detail":"no such item","reason_key":"item.not_found"}`,
			want:        &meadowboard.Problem{Type: "about:blank", Title: "Not Found", Status: 404, Detail: "no such item", ReasonKey: "item.not_found"},
		},
		{
			name:        "status in body does not override HTTP status",
			status:      403,
			contentType: "application/problem+json; charset=utf-8",
			body:        `{"title":"Forbidden","status":200,"reason_key":"scope.missing"}`,
			want:        &meadowboard.Problem{Title: "Forbidden", Status: 403, ReasonKey: "scope.missing"},
		},
		{
			name:        "plain text body",
			status:      502,
			contentType: "text/plain",
			body:        "bad gateway",
			want:        &meadowboard.Problem{Title: "Bad Gateway", Status: 502},
		},
		{
			name:        "plain JSON content type",
			status:      409,
			contentType: "application/json",
			body:        `{"title":"Conflict","reason_key":"item.version_mismatch"}`,
			want:        &meadowboard.Problem{Title: "Conflict", Status: 409, ReasonKey: "item.version_mismatch"},
		},
		{
			name:        "extension members are ignored, instance is kept",
			status:      422,
			contentType: "application/problem+json",
			body:        `{"title":"Invalid","reason_key":"mutation.args_invalid","errors":[{"pointer":"/args/title"}],"instance":"/v1/mutations"}`,
			want:        &meadowboard.Problem{Title: "Invalid", Status: 422, ReasonKey: "mutation.args_invalid", Instance: "/v1/mutations"},
		},
		{
			name:        "wrongly typed members keep the rest",
			status:      400,
			contentType: "application/problem+json",
			body:        `{"title":7,"reason_key":"mutation.unknown"}`,
			want:        &meadowboard.Problem{Title: "Bad Request", Status: 400, ReasonKey: "mutation.unknown"},
		},
		{
			name:        "JSON array body",
			status:      400,
			contentType: "application/problem+json",
			body:        `["nope"]`,
			want:        &meadowboard.Problem{Title: "Bad Request", Status: 400},
		},
		{
			name:        "empty problem body",
			status:      401,
			contentType: "application/problem+json",
			want:        &meadowboard.Problem{Title: "Unauthorized", Status: 401},
		},
		{
			name:        "problem JSON with an HTML content type is not parsed",
			status:      503,
			contentType: "text/html",
			body:        `{"title":"spoofed","reason_key":"x"}`,
			want:        &meadowboard.Problem{Title: "Service Unavailable", Status: 503},
		},
		{
			name:   "unknown status without a body",
			status: 599,
			want:   &meadowboard.Problem{Status: 599},
		},
		{
			name:        "request id from instance",
			status:      404,
			contentType: "application/problem+json",
			body:        `{"title":"Not Found","instance":"urn:uuid:0193c9e2-0000-7000-8000-0000000000d1"}`,
			want:        &meadowboard.Problem{Title: "Not Found", Status: 404, Instance: "urn:uuid:0193c9e2-0000-7000-8000-0000000000d1", RequestID: "0193c9e2-0000-7000-8000-0000000000d1"},
		},
		{
			name:        "instance that is not a urn:uuid",
			status:      404,
			contentType: "application/problem+json",
			body:        `{"title":"Not Found","instance":"/v1/items/x"}`,
			want:        &meadowboard.Problem{Title: "Not Found", Status: 404, Instance: "/v1/items/x"},
		},
		{
			name:        "request id header wins over instance",
			status:      500,
			contentType: "application/problem+json",
			requestID:   "0193c9e2-0000-7000-8000-0000000000d2",
			body:        `{"title":"Oops","instance":"urn:uuid:0193c9e2-0000-7000-8000-0000000000d1"}`,
			want:        &meadowboard.Problem{Title: "Oops", Status: 500, Instance: "urn:uuid:0193c9e2-0000-7000-8000-0000000000d1", RequestID: "0193c9e2-0000-7000-8000-0000000000d2"},
		},
		{
			name:        "request id header on a non-JSON error",
			status:      502,
			contentType: "text/plain",
			requestID:   "0193c9e2-0000-7000-8000-0000000000d3",
			body:        "bad gateway",
			want:        &meadowboard.Problem{Title: "Bad Gateway", Status: 502, RequestID: "0193c9e2-0000-7000-8000-0000000000d3"},
		},
		{
			name:        "malformed JSON",
			status:      500,
			contentType: "application/problem+json",
			body:        `{not json`,
			want:        &meadowboard.Problem{Title: "Internal Server Error", Status: 500},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: tt.status, Header: http.Header{}}
			if tt.contentType != "" {
				resp.Header.Set("Content-Type", tt.contentType)
			}
			if tt.requestID != "" {
				resp.Header.Set(meadowboard.RequestIDHeader, tt.requestID)
			}
			err := meadowboard.CheckResponse(resp, []byte(tt.body))
			if tt.want == nil {
				if err != nil {
					t.Fatalf("err = %v, want nil", err)
				}
				return
			}
			var p *meadowboard.Problem
			if !errors.As(err, &p) {
				t.Fatalf("err = %v, want *Problem", err)
			}
			if *p != *tt.want {
				t.Errorf("problem = %+v, want %+v", *p, *tt.want)
			}
		})
	}
}

func TestProblemError(t *testing.T) {
	p := &meadowboard.Problem{Status: 404, Title: "Not Found", ReasonKey: "item.not_found", Detail: "no such item"}
	if got, want := p.Error(), "meadowboard: 404 Not Found (item.not_found): no such item"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	p.RequestID = "0193c9e2-0000-7000-8000-0000000000d1"
	if got, want := p.Error(), "meadowboard: 404 Not Found (item.not_found): no such item [request 0193c9e2-0000-7000-8000-0000000000d1]"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
