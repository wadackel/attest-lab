#!/usr/bin/env bash
# Builds the archives with the GoReleaser that tools/go.sum pins.
set -euo pipefail
(cd tools && go build -o /tmp/goreleaser github.com/goreleaser/goreleaser/v2)
/tmp/goreleaser release --clean --snapshot
mkdir out && mv dist/*.tar.gz dist/checksums.txt out && rm -rf dist && mv out dist
