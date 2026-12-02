// Command agent-auth authenticates an agent with the OAuth client
// credentials grant and prints the actor the server sees.
//
//	go run ./examples/agent-auth
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"
)

func main() {
	err := run(context.Background(),
		os.Getenv("MEADOWBOARD_URL"),
		os.Getenv("MEADOWBOARD_CLIENT_ID"),
		os.Getenv("MEADOWBOARD_CLIENT_SECRET"),
		os.Stdout,
	)
	if err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, baseURL, clientID, clientSecret string, out io.Writer) error {
	cfg, err := oauth.ClientCredentials(baseURL, clientID, clientSecret, "items:read")
	if err != nil {
		return err
	}
	c, err := meadowboard.New(baseURL,
		meadowboard.WithTokenSource(oauth.TokenSource(cfg.TokenSource(ctx))),
		meadowboard.WithUserAgent("agent-auth-example "+meadowboard.DefaultUserAgent),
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
