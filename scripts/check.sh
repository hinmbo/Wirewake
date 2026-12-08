#!/bin/sh
# Every automated check. Pass --ui to rebuild the frontend too (needs Node).
set -eu
cd "$(dirname "$0")/.."

unformatted=$(gofmt -l cmd internal ui/embed.go)
[ -z "$unformatted" ] || { echo "gofmt needed: $unformatted"; exit 1; }
go vet ./...
go test -count=1 ./...
go test -count=1 -race ./... # needs a C compiler
if [ "${1-}" = "--ui" ]; then
	(cd ui && npm ci && npm run build)
fi
echo "all checks passed"
