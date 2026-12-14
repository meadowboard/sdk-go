# Guide

How to use the main parts of the Go SDK. The full API reference, with runnable examples, is on [pkg.go.dev](https://pkg.go.dev/github.com/meadowboard/sdk-go), and complete programs are in [`examples/`](../examples).

## Events

`events.Feed` follows the event feed and resumes from a saved cursor. `events.DecodePayload` turns an event's payload into its generated type:

```go
err := (&events.Feed{Client: c, After: cursor}).Run(ctx, func(ctx context.Context, ev events.Event) error {
	p, err := events.DecodePayload(ev)
	if errors.Is(err, events.ErrUnknownType) {
		return nil // a newer server can send types this SDK does not know
	}
	if u, ok := p.(*gen.ItemUpdatedPayload); ok && u.Changes.Title != nil {
		log.Printf("item renamed to %q", u.Changes.Title.To)
	}
	return err
})
```

## Mutations

Every change is a named mutation. Each one has a typed helper generated from the specs, with idempotent retries:

```go
res, err := mutations.SetStatus(ctx, c, gen.SetStatusArgs{ItemId: itemID, StatusId: doneID},
	mutations.WithBaseItemVersion(version))
if err == nil && res.Status == mutations.Proposed {
	// a person will review the change
}
```

To ask a person to review a change instead of applying it, `Propose` wraps the mutation in a `createProposal` (the token needs `items:propose`):

```go
_, err := mutations.Propose(ctx, c, mutations.Proposal{
	Name:      mutations.NameLinkItems,
	Args:      gen.LinkItemsArgs{FromItemId: newID, ToItemId: oldID, Kind: gen.LinkItemsArgsKindDuplicates},
	Rationale: "Same crash and stack trace as #12.",
})
```

## Webhooks

Verify each delivery against the raw request body before parsing it:

```go
v, err := webhooks.NewVerifier(os.Getenv("MEADOWBOARD_WEBHOOK_SECRET")) // "whsec_..."
if err != nil {
	return err
}
http.HandleFunc("/meadowboard", func(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "", http.StatusBadRequest)
		return
	}
	id, err := v.Verify(r.Header, body) // deduplicate by id
	if err != nil {
		http.Error(w, "", http.StatusUnauthorized)
		return
	}
	// json.Unmarshal(body, &event) ...
	w.WriteHeader(http.StatusNoContent)
})
```

During a secret rotation, pass both secrets: `webhooks.NewVerifier(current, previous)`.

## Syncing with another tracker

The `extsync` package keeps items in sync with issues in an external tracker, such as GitHub issues, in both directions. An app implements `extsync.Tracker` for the tracker's API and `extsync.Store` for its own storage (`extsync.MemoryStore` works for trying things out), and a `Syncer` does the rest: it pushes Meadowboard's changes to linked issues, proposes the tracker's changes for review, copies comments without echoing them, and resolves edits made on both sides by keeping the newer one.

```go
s := &extsync.Syncer{
	Client:   c, // an app token with items:read, items:write, comments:read, comments:write, projects:read and members:read
	Tracker:  myTracker,
	Store:    myStore,
	Messages: myMessages,
	Routes:   []extsync.Route{{ProjectID: projectID, Container: "acme/api", ImportIssues: true}},
	App:      "com.example.tracker",
}
go s.Run(ctx) // follows the event feed and pushes Meadowboard's changes
// From a verified tracker webhook:
go s.IssueChanged(ctx, "acme/api#12")
```

## Linking pull requests, branches and commits

The `devlinks` package records which pull requests, branches and commits on a code forge name which items, such as `MDW-12` in a branch name, a commit message or a pull request title. It resolves each reference through the API, so it only links items the app may see. When a pull request that says it closes an item ("Fixes MDW-12", "closes", "resolves") is merged, it proposes moving the item to done, with the pull request as evidence.

```go
l := &devlinks.Linker{
	Client:   c, // an app token with items:read, items:propose and projects:read
	Store:    myStore,    // keeps the links, for example for a side panel on items
	Messages: myMessages, // the localised rationale of the proposal
}
// From a verified forge webhook:
err := l.PullRequest(ctx, devlinks.PullRequestEvent{
	Repository: "acme/api", Number: 7, URL: prURL, Title: "Fix the checkout button",
	Body: "Fixes MDW-12.", Branch: "mdw-12-checkout", State: "merged", UpdatedAt: time.Now(),
})
```

