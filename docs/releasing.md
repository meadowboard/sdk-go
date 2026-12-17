# Releasing

Releases are cut from `main` with the manual `release` workflow (Actions → release → Run workflow), or from the command line:

```sh
gh workflow run release.yml -R meadowboard/sdk-go -f version=v0.1.0
```

The workflow refuses a version that isn't `vMAJOR.MINOR.PATCH` (with an optional pre-release suffix) or that is already tagged. It runs the same checks as CI on the commit, then tags it, publishes a GitHub release with generated notes, and asks the Go module proxy to fetch the new version. Until v1 every release is marked as a pre-release.

Versions follow semantic versioning independently of the specs release in `SPECS_VERSION`.
