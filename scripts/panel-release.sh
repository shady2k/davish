#!/bin/sh
# Publishes one Server Panel component release (docs/panel-release.md).
#
# Run from a checkout of this repository, after the `ci.yml` run for the tagged
# commit has finished and its two builds have been flattened into one directory
# under the names the manifest expects (docs/panel-release.md):
#
#   scripts/panel-release.sh 1.16.0-panel.1 /tmp/panel-artifacts
#
# The signing seed is read from DAVISH_PANEL_SIGNING_KEY (base64 ML-DSA-65 seed)
# and is never written anywhere by this script. GH_TOKEN must be able to write
# releases to the repository below.
#
# Two releases are published. `panel-v<version>` carries the executables and is
# published once — the script refuses a tag that already has a release, because
# a version is a name, not a mutable container. The tag does not freeze the
# bytes (GitHub lets an asset be replaced), so what protects a download is the
# sha256 inside the signed manifest. `panel-latest` is the moving channel nocx
# actually reads: it holds only `manifest.json` and `manifest.json.sig`, and
# each manifest it serves names the version's own release, so nocx's base URL
# stays constant while the version it installs moves forward.
set -eu

version="${1:?usage: scripts/panel-release.sh <version> <dist dir>}"
dist="${2:?usage: scripts/panel-release.sh <version> <dist dir>}"
repo="${PANEL_RELEASE_REPO:-shady2k/davish}"
tag="panel-v$version"

test -n "${DAVISH_PANEL_SIGNING_KEY:-}" || {
  echo "DAVISH_PANEL_SIGNING_KEY is empty; export the base64 ML-DSA-65 seed" >&2
  exit 1
}

# The tag is the source of the release, and the component's GPL-3.0 obligations
# are met by that tag being public: refuse to publish binaries whose source
# nobody can point at.
git fetch --quiet --tags origin
git rev-parse -q --verify "refs/tags/$tag" >/dev/null || {
  echo "tag $tag does not exist; push it first so the build and the release name one commit" >&2
  exit 1
}
commit=$(git rev-list -n 1 "$tag")
if ! git merge-base --is-ancestor "$commit" origin/main 2>/dev/null; then
  echo "note: $tag is not on origin/main; the tag itself still publishes the exact source" >&2
fi

node scripts/panel-manifest.mjs --version "$version" --tag "$tag" --dist "$dist" --out "$dist/manifest.json"
go run ./cmd/updatesign panel-sign "$dist/manifest.json"

# The versioned release: the executables only, published once.
if gh release view "$tag" --repo "$repo" >/dev/null 2>&1; then
  echo "release $tag already exists; a version is published once, not rewritten" >&2
  exit 1
fi
gh release create "$tag" \
  "$dist/davish-darwin-universal" "$dist/davish-linux-amd64" \
  --repo "$repo" \
  --title "Server Panel component $version" \
  --notes "The Server Panel component, built from $tag. GPL-3.0; the source is this tag. Downloaded and verified by nocx; not part of its MIT package." \
  --verify-tag

# The moving channel: signed manifest and signature only, never marked latest
# (that flag belongs to Davish's own application releases).
if gh release view panel-latest --repo "$repo" >/dev/null 2>&1; then
  gh release upload panel-latest "$dist/manifest.json" "$dist/manifest.json.sig" \
    --repo "$repo" --clobber
else
  gh release create panel-latest \
    "$dist/manifest.json" "$dist/manifest.json.sig" \
    --repo "$repo" \
    --target "$commit" \
    --title "Server Panel component channel" \
    --notes "The signed manifest the panel component is installed from. The binaries it names are in the release for its version." \
    --prerelease
fi

echo "published $tag; nocx reads manifest.json from releases/download/panel-latest/"
