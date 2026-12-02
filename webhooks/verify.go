// Package webhooks verifies webhook deliveries from a Meadowboard server.
//
// Deliveries follow the Standard Webhooks format: the webhook-id,
// webhook-timestamp and webhook-signature headers carry an HMAC-SHA256
// signature over "<id>.<timestamp>.<raw body>". A Verifier checks the
// headers, the 5-minute replay window and the signature, accepting any of
// the secrets it holds so secret rotation needs no downtime.
//
// Deliveries are at least once and unordered: deduplicate by ID (Verify
// returns it) and order by the event's seq. See specs/webhooks.md in
// meadowboard/server.
package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SecretPrefix starts every webhook signing secret.
const SecretPrefix = "whsec_"

// DefaultTolerance is the replay window: how far webhook-timestamp may be
// from the receiver's clock in either direction.
const DefaultTolerance = 5 * time.Minute

// Header names.
const (
	HeaderID        = "webhook-id"
	HeaderTimestamp = "webhook-timestamp"
	HeaderSignature = "webhook-signature"
)

// Verification errors. Respond 401 to all of them.
var (
	ErrMissingHeader       = errors.New("webhooks: missing webhook header")
	ErrInvalidTimestamp    = errors.New("webhooks: invalid webhook-timestamp")
	ErrTimestampOutOfRange = errors.New("webhooks: webhook-timestamp outside the tolerance")
	ErrNoMatchingSignature = errors.New("webhooks: no matching signature")
)

// Verifier verifies deliveries against one or more secrets. It is safe for
// concurrent use.
type Verifier struct {
	keys [][]byte
	// Tolerance overrides DefaultTolerance when positive.
	Tolerance time.Duration
	// Now overrides time.Now, for tests.
	Now func() time.Time
}

// NewVerifier returns a Verifier that accepts signatures made with any of
// secrets. Pass the current secret, plus the previous one during a rotation's
// grace period. Secrets are given as delivered ("whsec_" + base64); the bare
// base64 form is accepted too.
func NewVerifier(secrets ...string) (*Verifier, error) {
	if len(secrets) == 0 {
		return nil, errors.New("webhooks: at least one secret is required")
	}
	v := &Verifier{}
	for i, s := range secrets {
		key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, SecretPrefix))
		if err != nil || len(key) == 0 {
			return nil, fmt.Errorf("webhooks: secret %d is not valid base64", i+1)
		}
		v.keys = append(v.keys, key)
	}
	return v, nil
}

// Verify checks a delivery's headers and raw body, exactly as received and
// before any JSON parsing. It returns the webhook ID to deduplicate by.
func (v *Verifier) Verify(header http.Header, body []byte) (id string, err error) {
	id = header.Get(HeaderID)
	ts := header.Get(HeaderTimestamp)
	sigs := header.Get(HeaderSignature)
	if id == "" || ts == "" || sigs == "" {
		return "", ErrMissingHeader
	}
	sec, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return "", ErrInvalidTimestamp
	}
	tolerance := v.Tolerance
	if tolerance <= 0 {
		tolerance = DefaultTolerance
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	if d := now().Sub(time.Unix(sec, 0)); d > tolerance || d < -tolerance {
		return "", ErrTimestampOutOfRange
	}

	expected := make([][]byte, len(v.keys))
	for i, key := range v.keys {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(id + "." + ts + "."))
		mac.Write(body)
		expected[i] = []byte(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	}
	for _, entry := range strings.Split(sigs, " ") {
		sig, ok := strings.CutPrefix(entry, "v1,")
		if !ok {
			continue // other versions are ignored
		}
		for _, want := range expected {
			if subtle.ConstantTimeCompare([]byte(sig), want) == 1 {
				return id, nil
			}
		}
	}
	return "", ErrNoMatchingSignature
}
