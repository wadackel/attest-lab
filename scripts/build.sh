#!/usr/bin/env bash
# Builds one archive per platform into dist, byte for byte the same for the same commit.
set -euo pipefail
name=attestlab
epoch=$(git log -1 --format=%ct)
rm -rf dist && mkdir dist
for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  os=${target%/*} arch=${target#*/} dir=$(mktemp -d)
  GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o "$dir/$name" ./cmd/$name
  cp LICENSE README.md "$dir"
  tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner --mode=u=rwX,go=rX -C "$dir" -cf - . | gzip -9n > "dist/${name}_${os}_${arch}.tar.gz"
done
(cd dist && sha256sum ./*.tar.gz | sed 's# \./# #' > checksums.txt)
