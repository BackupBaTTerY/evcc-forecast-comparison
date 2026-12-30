#!/usr/bin/env bash
# Moves the build to the current evcc master, so that new and changed tariff
# templates are picked up, then tests and compares providers.yaml with them.
set -euo pipefail
cd "$(dirname "$0")/.."

go get github.com/evcc-io/evcc@master

# evcc's replace directives apply to this build too: take them over as they are
evcc_mod="$(go list -m -f '{{.Dir}}' github.com/evcc-io/evcc)/go.mod"
note="// evcc's own replace directives, required to build against its packages"
{
  grep -v -e '^replace ' -e "^$note" go.mod
  echo "$note"
  grep '^replace ' "$evcc_mod"
} | cat -s > go.mod.tmp
mv go.mod.tmp go.mod

go mod tidy
go vet ./...
go test ./...
go run ./cmd/fcompare check
