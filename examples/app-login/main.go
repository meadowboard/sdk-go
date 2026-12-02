// Command app-login signs a person in from a command-line app with the OAuth
// authorization code grant and PKCE, then prints the actor the server sees.
// It follows RFC 8252 for native apps: the redirect goes to a one-off
// listener on the loopback interface, and the client is public (no secret).
//
//	MEADOWBOARD_URL=... MEADOWBOARD_CLIENT_ID=... go run ./examples/app-login
//
// Register the app as a public client with the redirect URI
// http://127.0.0.1/callback. The listener picks a free port; RFC 8252
// (section 7.3) asks authorization servers to accept any port for loopback
// redirect URIs.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/oauth2"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	open := func(url string) error {
		_, err := fmt.Fprintf(os.Stderr, "Open this page to sign in:\n\n  %s\n\n", url)
		return err
	}
	if err := run(ctx, os.Getenv("MEADOWBOARD_URL"), os.Getenv("MEADOWBOARD_CLIENT_ID"), open, os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// run signs in and prints the caller. open shows the authorization URL to
// the person, for example by opening a browser.
func run(ctx context.Context, baseURL, clientID string, open func(string) error, out io.Writer) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	redirect := fmt.Sprintf("http://%s/callback", ln.Addr())

	cfg, err := oauth.AuthCode(baseURL, clientID, "", redirect, "items:read")
	if err != nil {
		return err
	}
	verifier := oauth2.GenerateVerifier()
	state, err := randomState()
	if err != nil {
		return err
	}

	// Wait for the single redirect back from the authorization server.
	codes := make(chan string, 1)
	errs := make(chan error, 1)
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path != "/callback":
			http.NotFound(w, r)
			return
		case q.Get("state") != state:
			errs <- errors.New("state mismatch: the redirect did not come from this sign-in")
		case q.Get("error") != "":
			errs <- fmt.Errorf("authorization failed: %s", q.Get("error"))
		default:
			codes <- q.Get("code")
		}
		_, _ = io.WriteString(w, "You can close this window.\n")
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if err := open(cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))); err != nil {
		return err
	}
	var code string
	select {
	case code = <-codes:
	case err := <-errs:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}

	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return err
	}
	// The token source refreshes the access token when it expires.
	c, err := meadowboard.New(baseURL,
		meadowboard.WithTokenSource(oauth.TokenSource(cfg.TokenSource(ctx, tok))),
		meadowboard.WithUserAgent("app-login-example "+meadowboard.DefaultUserAgent),
	)
	if err != nil {
		return err
	}
	res, err := c.GetMeWithResponse(ctx)
	if err != nil {
		return err
	}
	if err := meadowboard.CheckResponse(res.HTTPResponse, res.Body); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "%s\n", res.Body)
	return err
}

func randomState() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
