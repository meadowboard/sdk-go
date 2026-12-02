# meadowboard/sdk-go

Go SDK for the Meadowboard API, generated from the published specs.

Meadowboard is an open-source, agent-native project tracker: agents and apps work through one public API and MCP, and people supervise in a fast, accessible, local-first web client.

> **Pre-alpha.** The API is a draft and will change. Not for production.

## Install

```sh
go get github.com/meadowboard/sdk-go
```

## Use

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

Every API operation is a method on `Client`. Request and response types live in `meadowboard/gen`.

## How the client is generated

The API contract lives in [`specs/`](https://github.com/meadowboard/server/tree/main/specs) in `meadowboard/server` and is released on `specs-vX.Y.Z` tags. `SPECS_VERSION` pins the specs release (or commit) this SDK is built from.

`meadowboard/gen` is generated with [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen), pinned in `tools/go.mod`. Never edit it by hand.

```sh
make generate          # fetch the pinned specs and regenerate meadowboard/gen
make check-generated   # fail if meadowboard/gen is out of date (runs in CI)
make test
```

When `meadowboard/server` publishes a specs release, the `regenerate` workflow opens a pull request that bumps `SPECS_VERSION` and regenerates the client (`specs/release` branch). Unreleased spec changes on the server's `main` branch arrive as one rolling pull request from `specs/next`. To do it by hand, change `SPECS_VERSION`, run `make generate` and commit the result, or run the `regenerate` workflow from the Actions tab.

## License

Apache License 2.0.
