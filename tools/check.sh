#!/bin/bash
# Runs every check a change must pass. The pre-push hook and CI both call it.
#
#	tools/check.sh
set -euo pipefail
cd "$(dirname "$0")/.."

echo "==> go vet"
go vet ./...
echo "==> go test"
go test -race ./...
echo "==> go build"
go build -o /dev/null .
echo "==> node --check"
# node checks only the first file it is given.
for f in web/static/*.js; do node --check "$f"; done
echo "==> node --test"
node --test web/test/*.test.mjs
echo "==> deadcode"
# deadcode needs a newer Go than Culture does. It exits 0 even when it finds something.
found=$(GOTOOLCHAIN=auto go run golang.org/x/tools/cmd/deadcode@v0.54.0 -test ./...)
if [ -n "$found" ]; then
	echo "$found"
	exit 1
fi
echo "ok"
