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
}
