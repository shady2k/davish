#!/bin/sh
# Publishes one Server Panel component release (docs/panel-release.md).
#
# Run from a checkout of this repository after building the panel executables
# from the tagged commit and collecting them as described in docs/panel-release.md.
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
#
# The pair moves together, so the channel flip can be deferred: with
# PANEL_SKIP_CHANNEL=1 the versioned release is published and nothing moves
# until scripts/panel-channel.sh is run deliberately.
set -eu

version="${1:?usage: scripts/panel-release.sh <version> <dist dir>}"
dist="${2:?usage: scripts/panel-release.sh <version> <dist dir>}"
repo="${PANEL_RELEASE_REPO:-shady2k/davish}"
tag="panel-v$version"

# Reject a desktop executable before it can be signed for the panel channel.
linux_artifact=$(LC_ALL=C file -b "$dist/davish-linux-amd64")
case "$linux_artifact" in
  ELF*"x86-64"*"statically linked"*) ;;
  *)
    echo "davish-linux-amd64 must be a static Linux x86-64 panel executable; run scripts/panel-build.sh linux" >&2
    exit 1
    ;;
esac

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
go run ./cmd/panelsign sign "$dist/manifest.json"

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

if [ "${PANEL_SKIP_CHANNEL:-0}" = "1" ]; then
  # The pair moves together: nocx refuses a component whose wire identifier is
  # not the one it speaks, so the channel must not name a version before the
  # nocx that serves it is what a person downloads. A staged release publishes
  # the versioned assets now and flips the channel with scripts/panel-channel.sh
  # when that half is in nocx's main.
  echo "published $tag; the channel was NOT moved"
  echo "flip it once the matching nocx build is in main: scripts/panel-channel.sh \"$dist\""
  exit 0
fi

scripts/panel-channel.sh "$dist"
