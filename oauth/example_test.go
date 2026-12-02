package oauth_test

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"
	"golang.org/x/oauth2"
)

const baseURL = "https://example.meadowboard.com/v1"

func ExampleClientCredentials() {
	cfg, err := oauth.ClientCredentials(baseURL,
		os.Getenv("MEADOWBOARD_CLIENT_ID"), os.Getenv("MEADOWBOARD_CLIENT_SECRET"),
		"items:read", "items:propose")
	if err != nil {
		log.Fatal(err)
	}
	// The token source fetches a token on first use and refreshes it.
	c, err := meadowboard.New(baseURL,
		meadowboard.WithTokenSource(oauth.TokenSource(cfg.TokenSource(context.Background()))))
	if err != nil {
		log.Fatal(err)
	}
	_ = c
}

func ExampleAuthCode() {
	// A public app (no client secret) with a loopback redirect.
	cfg, err := oauth.AuthCode(baseURL, "my-app", "", "http://127.0.0.1:8765/callback", "items:read")
	if err != nil {
		log.Fatal(err)
	}
	verifier := oauth2.GenerateVerifier()
	state := oauth2.GenerateVerifier() // any unguessable value
	fmt.Println("Open:", cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier)))

	// After the redirect, check state and exchange the code with the verifier:
	//
	//	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	//	c, err := meadowboard.New(baseURL,
	//		meadowboard.WithTokenSource(oauth.TokenSource(cfg.TokenSource(ctx, tok))))
}
