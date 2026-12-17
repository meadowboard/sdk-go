# Releasing

Releases are cut from the tip of `main` with the manual `release` workflow (Actions → release → Run workflow), or from the command line:

```sh
gh workflow run release.yml -R meadowboard/sdk-go                     # the computed version
gh workflow run release.yml -R meadowboard/sdk-go -f dry_run=true     # only show it
gh workflow run release.yml -R meadowboard/sdk-go -f version=1.0.0    # choose it
```

## Version

The version follows from the [Conventional Commits](https://www.conventionalcommits.org/) on `main` since the last `vX.Y.Z` tag (`scripts/release/next-version.sh`). Pull requests are squash-merged, so each commit is one pull request title:

| Commits since the last release | Bump |
|---|---|
| a breaking change (`feat!:`, `fix!:`, … or a `BREAKING CHANGE:` footer) | major, or minor before 1.0.0 |
| at least one `feat:` | minor |
| anything else (`fix:`, `docs:`, `chore:`, …) | patch |

The `version` input overrides it, for 1.0.0 or a pre-release such as `0.4.0-rc.1`; it must be newer than the last release. A version with a pre-release suffix is published as a GitHub pre-release.

## What the workflow does

1. Works out the version and the notes, and refuses to go on when the tag exists, when it doesn't run on the tip of `main`, or when any workflow that ran for that commit on `main` hasn't passed. With `dry_run` it stops here; the version and the notes are in the run's summary.
2. Tags the commit and publishes a GitHub release. Its notes are the ones GitHub generates: every pull request with its author and number, new contributors and a link to the full changelog.
3. Asks the Go module proxy to fetch the new version, so `go get` sees it at once.

Versions follow semantic versioning independently of the specs release in `SPECS_VERSION`.
