// Command welcome-app is a complete, installable Meadowboard app in one
// file. It thanks people for each new item with a comment, and shows every
// part an app needs:
//
//   - a manifest at /manifest.json, which an admin installs from,
//   - a message catalogue at /locales/en.json for its user-visible text,
//   - a webhook at /hooks/meadowboard that verifies each delivery's
//     signature before reading it,
//   - an OAuth client (client credentials) to call the API as the app,
//   - reading the current state through the API instead of trusting the
//     webhook payload, then acting with a mutation.
//
// Run it behind https, install it from <base URL>/manifest.json, then restart
// it with the credentials the installation returned:
//
//	WELCOME_BASE_URL=https://welcome.example.com go run ./examples/welcome-app
//	WELCOME_BASE_URL=... MEADOWBOARD_URL=https://example.meadowboard.com/v1 \
//	  MEADOWBOARD_CLIENT_ID=... MEADOWBOARD_CLIENT_SECRET=... \
//	  MEADOWBOARD_SIGNING_SECRET=whsec_... go run ./examples/welcome-app
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sync"

	"github.com/google/uuid"
	"github.com/meadowboard/sdk-go/events"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/meadowboard/gen"
	"github.com/meadowboard/sdk-go/mutations"
	"github.com/meadowboard/sdk-go/oauth"
	"github.com/meadowboard/sdk-go/webhooks"
)

//go:embed locales/en.json
var locales embed.FS

func main() {
	baseURL := os.Getenv("WELCOME_BASE_URL")
	if baseURL == "" {
		log.Fatal("set WELCOME_BASE_URL to the https address the app is reached at")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	a := &app{baseURL: baseURL, log: log.Default()}
	if apiURL := os.Getenv("MEADOWBOARD_URL"); apiURL != "" {
		v, err := webhooks.NewVerifier(os.Getenv("MEADOWBOARD_SIGNING_SECRET"))
		if err != nil {
			log.Fatal(err)
		}
		creds, err := oauth.ClientCredentials(apiURL, os.Getenv("MEADOWBOARD_CLIENT_ID"), os.Getenv("MEADOWBOARD_CLIENT_SECRET"))
		if err != nil {
			log.Fatal(err)
		}
		c, err := meadowboard.New(apiURL,
			meadowboard.WithTokenSource(oauth.TokenSource(creds.TokenSource(ctx))),
			meadowboard.WithUserAgent("welcome-app-example "+meadowboard.DefaultUserAgent),
		)
		if err != nil {
			log.Fatal(err)
		}
		a.verifier, a.client = v, c
	} else {
		log.Printf("not installed yet: install the app from %s/manifest.json", baseURL)
	}

	srv := &http.Server{Addr: ":8080", Handler: a.routes()}
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

type app struct {
	baseURL  string
	verifier *webhooks.Verifier  // nil until installed
	client   *meadowboard.Client // nil until installed
	log      *log.Logger

	mu   sync.Mutex
	seen map[string]bool // delivery ids already handled; a real app keeps them 48 hours
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /manifest.json", a.manifest)
	mux.Handle("GET /locales/", http.FileServerFS(locales))
	mux.HandleFunc("POST /hooks/meadowboard", a.webhook)
	return mux
}

// manifest describes the app (specs/app-manifest.md in meadowboard/server).
// It asks only for the scopes it uses: reading items, and writing comments.
func (a *app) manifest(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"manifest_version": 1,
		"id":               "com.example.welcome",
		"name_key":         "app.name",
		"description_key":  "app.description",
		"publisher":        map[string]string{"name": "Example", "url": "https://example.com", "contact": "apps@example.com"},
		"version":          "1.0.0",
		"license":          "Apache-2.0",
		"base_url":         a.baseURL,
		"locales":          []string{"en"},
		"scopes":           []string{"items:read", "comments:write"},
		"events":           []string{"item.created"},
		"webhook":          map[string]string{"url": "/hooks/meadowboard"},
	})
}

func (a *app) webhook(w http.ResponseWriter, r *http.Request) {
	if a.verifier == nil {
		http.Error(w, "", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "", http.StatusRequestEntityTooLarge)
		return
	}
	// Verify the raw body before parsing anything in it.
	id, err := a.verifier.Verify(r.Header, body)
	if err != nil {
		http.Error(w, "", http.StatusUnauthorized)
		return
	}
	a.mu.Lock()
	dup := a.seen[id]
	a.mu.Unlock()
	if dup {
		w.WriteHeader(http.StatusNoContent) // a retry of a delivery already handled
		return
	}
	var ev events.Event
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	if p, err := events.DecodePayload(ev); err == nil {
		if created, ok := p.(*gen.ItemCreatedPayload); ok {
			if err := a.welcome(r.Context(), created.Item.Id); err != nil {
				a.log.Printf("welcome %s: %v", created.Item.Id, err)
				http.Error(w, "", http.StatusServiceUnavailable) // the server retries
				return
			}
		}
	}
	a.mu.Lock()
	if a.seen == nil {
		a.seen = map[string]bool{}
	}
	a.seen[id] = true
	a.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// welcome comments on a new item. It reads the item first: the webhook only
// says something happened, and the item may be gone or hidden by now.
func (a *app) welcome(ctx context.Context, itemID uuid.UUID) error {
	res, err := a.client.GetItemWithResponse(ctx, itemID)
	if err == nil {
		err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
	}
	var p *meadowboard.Problem
	if errors.As(err, &p) && p.Status == http.StatusNotFound {
		return nil // nothing to welcome
	}
	if err != nil {
		return err
	}
	text, err := message("comment.welcome")
	if err != nil {
		return err
	}
	commentID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	r, err := mutations.AddComment(ctx, a.client, gen.AddCommentArgs{
		ItemId:    res.JSON200.Item.Id,
		CommentId: commentID,
		BodyMd:    text,
	})
	if err != nil {
		return err
	}
	a.log.Printf("#%d %s: %s", res.JSON200.Item.Number, res.JSON200.Item.Title, r.Status)
	return nil
}

// message reads a message from the catalogue. Comments are written in the
// catalogue's source language; an app that knows the workspace's language
// would pick that catalogue instead.
func message(key string) (string, error) {
	b, err := locales.ReadFile("locales/en.json")
	if err != nil {
		return "", err
	}
	var cat map[string]string
	if err := json.Unmarshal(b, &cat); err != nil {
		return "", err
	}
	return cat[key], nil
}
