// Package oauth authenticates agents and apps with a Meadowboard server's
// OAuth 2.1 authorization server.
//
// Agents use the client credentials grant (ClientCredentials). Apps acting
// for a person use the authorization code grant with PKCE (AuthCode). Both
// return token sources that refresh tokens automatically; pass them to
// meadowboard.WithTokenSource through TokenSource.
//
// The package builds on golang.org/x/oauth2, so its helpers such as
// oauth2.GenerateVerifier and oauth2.S256ChallengeOption apply directly.
package oauth

import (
	"context"
	"fmt"
	"net/url"

	"github.com/meadowboard/sdk-go/meadowboard"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

// Paths of the authorization and token endpoints, as declared in the
// OpenAPI document. They are resolved against the API base URL like any
// relative reference (RFC 3986), so "https://example.meadowboard.com/v1"
// yields "https://example.meadowboard.com/oauth/token".
const (
	AuthorizePath = "/oauth/authorize"
	TokenPath     = "/oauth/token" //nolint:gosec // a URL path, not a credential
)

// Endpoint returns the OAuth endpoints for the API at baseURL.
func Endpoint(baseURL string) (oauth2.Endpoint, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return oauth2.Endpoint{}, fmt.Errorf("oauth: parse base URL: %w", err)
	}
	if base.Scheme == "" || base.Host == "" {
		return oauth2.Endpoint{}, fmt.Errorf("oauth: base URL %q must be absolute", baseURL)
	}
	resolve := func(p string) string { return base.ResolveReference(&url.URL{Path: p}).String() }
	return oauth2.Endpoint{
		AuthURL:   resolve(AuthorizePath),
		TokenURL:  resolve(TokenPath),
		AuthStyle: oauth2.AuthStyleInHeader,
	}, nil
}

// ClientCredentials returns the configuration of an agent that authenticates
// as itself. Call its TokenSource method and pass the result to TokenSource.
func ClientCredentials(baseURL, clientID, clientSecret string, scopes ...string) (*clientcredentials.Config, error) {
	ep, err := Endpoint(baseURL)
	if err != nil {
		return nil, err
	}
	return &clientcredentials.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		TokenURL:     ep.TokenURL,
		Scopes:       scopes,
		AuthStyle:    ep.AuthStyle,
	}, nil
}

// AuthCode returns the configuration of an app that acts for a person with
// the authorization code grant. OAuth 2.1 requires PKCE: generate a verifier
// with oauth2.GenerateVerifier, pass oauth2.S256ChallengeOption(verifier) to
// AuthCodeURL and oauth2.VerifierOption(verifier) to Exchange. Public clients
// leave clientSecret empty.
func AuthCode(baseURL, clientID, clientSecret, redirectURL string, scopes ...string) (*oauth2.Config, error) {
	ep, err := Endpoint(baseURL)
	if err != nil {
		return nil, err
	}
	if clientSecret == "" {
		ep.AuthStyle = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     ep,
		RedirectURL:  redirectURL,
		Scopes:       scopes,
	}, nil
}

// TokenSource adapts an oauth2.TokenSource to meadowboard.TokenSource.
// Wrap it with oauth2.ReuseTokenSource if it doesn't cache tokens already
// (the sources from clientcredentials.Config and oauth2.Config do).
func TokenSource(ts oauth2.TokenSource) meadowboard.TokenSource {
	return meadowboard.TokenSourceFunc(func(context.Context) (string, error) {
		tok, err := ts.Token()
		if err != nil {
			return "", fmt.Errorf("oauth: %w", err)
		}
		return tok.AccessToken, nil
	})
}
