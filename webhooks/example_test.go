package webhooks_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/meadowboard/sdk-go/webhooks"
)

func ExampleVerifier_Verify() {
	v, err := webhooks.NewVerifier(os.Getenv("MEADOWBOARD_WEBHOOK_SECRET")) // "whsec_..."
	if err != nil {
		log.Fatal(err)
	}
	http.HandleFunc("/meadowboard", func(w http.ResponseWriter, r *http.Request) {
		// Verify the raw body, before any JSON parsing.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		if err != nil {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		id, err := v.Verify(r.Header, body)
		if err != nil {
			http.Error(w, "invalid signature", http.StatusUnauthorized)
			return
		}
		// Deliveries are at least once: skip an id you have handled already.
		_ = id
		w.WriteHeader(http.StatusNoContent)
	})
}

// This example signs a delivery the way the server does and verifies it,
// with the clock fixed so the output is stable.
func ExampleNewVerifier() {
	key := []byte("an example secret, not a real one")
	secret := webhooks.SecretPrefix + base64.StdEncoding.EncodeToString(key)
	now := time.Unix(1_796_212_800, 0)

	v, err := webhooks.NewVerifier(secret)
	if err != nil {
		log.Fatal(err)
	}
	v.Now = func() time.Time { return now }

	id, ts, body := "msg_1", fmt.Sprint(now.Unix()), `{"type":"item.created"}`
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + ts + "." + body))
	r := httptest.NewRequest(http.MethodPost, "/meadowboard", strings.NewReader(body))
	r.Header.Set("webhook-id", id)
	r.Header.Set("webhook-timestamp", ts)
	r.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))

	got, err := v.Verify(r.Header, []byte(body))
	fmt.Println(got, err)

	_, err = v.Verify(r.Header, []byte(body+" "))
	fmt.Println(errors.Is(err, webhooks.ErrNoMatchingSignature))

	v.Now = func() time.Time { return now.Add(time.Hour) }
	_, err = v.Verify(r.Header, []byte(body))
	fmt.Println(errors.Is(err, webhooks.ErrTimestampOutOfRange))
	// Output:
	// msg_1 <nil>
	// true
	// true
}
