#!/bin/sh
# Builds the iOS runner and puts the archive where go:embed picks it up.
# Run it before `go build` for a binary that doesn't compile the runner on first use.
set -eu
cd "$(dirname "$0")"
go test -count=1 -run '^TestPackPrebuiltRunner$' -v . -args -pack
