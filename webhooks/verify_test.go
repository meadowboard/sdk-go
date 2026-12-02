package webhooks

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"
)

// The vectors are copied from the pinned specs by `make generate`.
type vectors struct {
	Secrets map[string]string `json:"secrets"`
	Body    string            `json:"body"`
	Cases   []struct {
		Name    string            `json:"name"`
		Secret  string            `json:"secret"`
		Headers map[string]string `json:"headers"`
		Body    *string           `json:"body"`
		Now     int64             `json:"now"`
		Valid   bool              `json:"valid"`
		Error   string            `json:"error"`
	} `json:"cases"`
}

var errorNames = map[string]error{
	"missing_header":         ErrMissingHeader,
	"invalid_timestamp":      ErrInvalidTimestamp,
	"timestamp_out_of_range": ErrTimestampOutOfRange,
	"no_matching_signature":  ErrNoMatchingSignature,
}

func TestSpecVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/test-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vs vectors
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	if len(vs.Cases) == 0 {
		t.Fatal("no test vectors")
	}
	for _, c := range vs.Cases {
		t.Run(c.Name, func(t *testing.T) {
			// Secrets are delivered with the whsec_ prefix.
			v, err := NewVerifier(SecretPrefix + vs.Secrets[c.Secret])
			if err != nil {
				t.Fatal(err)
			}
			v.Now = func() time.Time { return time.Unix(c.Now, 0) }
			h := http.Header{}
			for k, val := range c.Headers {
				h.Set(k, val)
			}
			body := vs.Body
			if c.Body != nil {
				body = *c.Body
			}

			id, err := v.Verify(h, []byte(body))

			if c.Valid {
				if err != nil {
					t.Fatalf("want valid, got %v", err)
				}
				if id != c.Headers[HeaderID] {
					t.Errorf("id = %q", id)
				}
				return
			}
			want, ok := errorNames[c.Error]
			if !ok {
				t.Fatalf("unknown error name %q in vectors", c.Error)
			}
			if !errors.Is(err, want) {
				t.Fatalf("err = %v, want %v", err, want)
			}
		})
	}
}

func TestNewVerifier(t *testing.T) {
	if _, err := NewVerifier(); err == nil {
		t.Error("want error without secrets")
	}
	if _, err := NewVerifier("whsec_not base64!"); err == nil {
		t.Error("want error for invalid base64")
	}
	if _, err := NewVerifier("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8="); err != nil {
		t.Errorf("bare base64 secret: %v", err)
	}
}
