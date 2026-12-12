#!/bin/sh
# Build the platform payloads consumed by panel-manifest.mjs.
set -eu

case "${1:-}" in
  linux|macos) platform=$1 ;;
  *) echo "usage: scripts/panel-build.sh linux|macos [output-directory]" >&2; exit 2 ;;
esac
root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
out=${2:-"$root/build/bin"}
mkdir -p "$out"
out=$(CDPATH='' cd -- "$out" && pwd)
cd "$root"

if [ "$platform" = macos ] && [ "$(uname -s)" != Darwin ]; then
  echo "macOS payloads require a macOS SDK and lipo" >&2
  exit 2
fi

(
  cd frontend
  npm ci
  npm exec -- vite build --config vite.panel.config.ts
)

if [ "$platform" = linux ]; then
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -tags panel \
    -o "$out/davish-linux-amd64" ./cmd/davish-panel
else
  scratch=$(mktemp -d)
  trap 'rm -rf "$scratch"' EXIT HUP INT TERM
  for arch in arm64 amd64; do
    CGO_ENABLED=1 GOOS=darwin GOARCH=$arch go build -buildvcs=false -trimpath -tags panel \
      -o "$scratch/davish-$arch" ./cmd/davish-panel
  done
  lipo -create "$scratch/davish-arm64" "$scratch/davish-amd64" -output "$out/davish-darwin-universal"
fi
