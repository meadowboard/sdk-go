#!/usr/bin/env bash
# Downloads specs/ from meadowboard/server at the ref pinned in SPECS_VERSION
# (a specs-vX.Y.Z tag or a commit) into .specs/.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ref="$(tr -d '[:space:]' < "$root/SPECS_VERSION")"
dest="$root/.specs"

if [[ ! "$ref" =~ ^[A-Za-z0-9._-]+$ ]]; then
  echo "SPECS_VERSION holds an invalid ref: $ref" >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

curl -fsSL --retry 3 \
  "https://codeload.github.com/meadowboard/server/tar.gz/$ref" \
  -o "$tmp/server.tar.gz"
tar -xzf "$tmp/server.tar.gz" -C "$tmp" --wildcards '*/specs/*'

rm -rf "$dest"
mv "$tmp"/*/specs "$dest"
echo "$ref" > "$dest/.ref"
echo "Fetched specs at $ref into .specs/"
