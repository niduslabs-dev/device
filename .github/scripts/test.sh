#!/bin/sh
# The checks every change and every release pass: formatting, vet, race tests, a CGO-off build.
set -eu
cd "$(dirname "$0")/../.."
unformatted=$(gofmt -l .)
if [ -n "$unformatted" ]; then
    printf 'Not gofmt formatted:\n%s\n' "$unformatted" >&2
    exit 1
fi
go vet ./...
go test -race ./...
CGO_ENABLED=0 go build ./...
