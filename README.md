<p align="center">
  <a href="https://meadowboard.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-dark.svg">
      <img src="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-light.svg" alt="Meadowboard" width="300">
    </picture>
  </a>
</p>

<p align="center">
  <strong>The Go SDK for Meadowboard.</strong> A typed client generated from the specs, with helpers for<br>
  mutations, the event feed, webhooks, OAuth and two-way sync with other trackers.
</p>

<p align="center">
  <a href="#readme"><img src="https://img.shields.io/badge/status-pre--release-c2410c" alt="Status: pre-release"></a>
  <a href="https://github.com/meadowboard/sdk-go/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/meadowboard/sdk-go/ci.yml?branch=main&label=CI" alt="CI"></a>
  <a href="https://pkg.go.dev/github.com/meadowboard/sdk-go"><img src="https://pkg.go.dev/badge/github.com/meadowboard/sdk-go.svg" alt="Go Reference"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
</p>

<p align="center">
  <a href="https://meadowboard.com">Website</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/guide.md">Guide</a> ·
  <a href="https://pkg.go.dev/github.com/meadowboard/sdk-go">Reference</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="SECURITY.md">Security</a>
</p>

> [!WARNING]
> **Meadowboard isn't stable yet.** There is no supported release, and the API, the data model and everything built on them can still change in breaking ways from one commit to the next. Please don't trust it with work you can't afford to lose. Trying it out and telling us what breaks is very welcome.

## What's in here

Meadowboard is an open-source project tracker built for teams where coding agents do much of the work. Agents and apps go through one public API and an MCP server, and people supervise in a local-first web client. This SDK is how a Go program, an agent or an app, talks to that API.

| Package | What it does |
|---|---|
| [`meadowboard`](meadowboard) | The client: every API operation as a method, pagination, and errors as `*Problem` |
| [`mutations`](mutations) | A typed helper for every named mutation, with idempotent retries, and `Propose` to ask a person first |
| [`events`](events) | Follows the event feed and resumes from a saved cursor |
| [`webhooks`](webhooks) | Verifies signed webhook deliveries |
| [`apptools`](apptools) | Answers calls of an app's MCP tools, with the caller's own access |
| [`oauth`](oauth) | Signs in agents and apps with OAuth 2.1 |
| [`extsync`](extsync) | Keeps items and issues in another tracker, such as GitHub, in sync in both directions |
| [`devlinks`](devlinks) | Links pull requests, branches and commits on a code forge to the items they name |

## Quick start

```sh
go get github.com/meadowboard/sdk-go
```

```go
c, err := meadowboard.New("https://example.meadowboard.com/v1",
	meadowboard.WithToken(token),
	meadowboard.WithUserAgent("triage-bot/1.0 "+meadowboard.DefaultUserAgent),
)
if err != nil {
	return err
}

res, err := c.GetItemWithResponse(ctx, itemID)
if err == nil {
	err = meadowboard.CheckResponse(res.HTTPResponse, res.Body)
}
var p *meadowboard.Problem
if errors.As(err, &p) && p.ReasonKey == "item.not_found" {
	// handle a missing item
}
```

Errors are `*meadowboard.Problem`: match on `ReasonKey`, and include `RequestID` in bug reports so operators can find the request in the server logs (`Error()` already contains it). `meadowboard.All` iterates over every item of a paginated list.

Where to go next:

- **[The guide](docs/guide.md)**: events, mutations, proposals, webhooks, tracker sync and forge links, each with a short example.
- **[`examples/`](examples)**: complete programs, from listing items to an installable app. CI builds and tests them.
- **[pkg.go.dev](https://pkg.go.dev/github.com/meadowboard/sdk-go)**: the full reference. Locally: `go doc -all ./mutations`.

## Development

```sh
make test              # tests, with the race detector
make generate          # fetch the pinned specs and regenerate meadowboard/gen
make check-generated   # fail if meadowboard/gen is out of date (runs in CI)
```

`meadowboard/gen` is generated from the specs release pinned in `SPECS_VERSION`, so never edit it by hand. A workflow opens a pull request whenever a new specs release appears; [docs/generating.md](docs/generating.md) explains how.

## Contributing

You don't need anyone's permission to start. Some good ways in:

- **Report something.** A bug, an unclear doc comment, an example that doesn't run: [open an issue](https://github.com/meadowboard/sdk-go/issues/new). Security problems go through [SECURITY.md](SECURITY.md) instead, never a public issue.
- **Fix something.** Small pull requests get reviewed fastest. For anything bigger, open an issue first so we can agree on the approach. Behaviour the API defines changes in the [specs](https://github.com/meadowboard/server/tree/main/specs) first, and reaches this SDK through regeneration.
- **Add an example.** A short program that solves a real problem helps the next person more than another paragraph here.

Before your first pull request, read [CONTRIBUTING.md](CONTRIBUTING.md). Two things matter from the start: every commit is signed off under the [DCO](https://developercertificate.org/) (`git commit -s`) and [signed](CONTRIBUTING.md#signed-commits) with a GPG or SSH key so GitHub shows it as Verified, and [AGENTS.md](AGENTS.md) holds the architecture rules, which apply to people and coding agents alike. Everyone taking part follows the [code of conduct](https://github.com/meadowboard/.github/blob/main/CODE_OF_CONDUCT.md).

## License

[Apache License 2.0](LICENSE). Every feature is open source; nothing is held back for a paid edition.

---

<sub>Meadowboard lives in several repositories: <a href="https://github.com/meadowboard/server">server</a> · <a href="https://github.com/meadowboard/web">web</a> · <b>sdk-go</b> · <a href="https://github.com/meadowboard/sdk-js">sdk-js</a> · <a href="https://github.com/meadowboard/app-github">app-github</a> · <a href="https://github.com/meadowboard/app-forgejo">app-forgejo</a> · <a href="https://github.com/meadowboard/app-triage">app-triage</a></sub>
