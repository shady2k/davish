#!/bin/sh
# Moves the `panel-latest` channel to a component version that is already
# published (docs/panel-release.md).
#
#   scripts/panel-channel.sh /tmp/panel-artifacts/dist
#
# The versioned release and the channel are two steps because the component and
# nocx move together: nocx refuses a component whose wire identifier is not the
# one it speaks, so a channel that names a newer contract than the `main` nocx
# serves breaks the panel for everybody until that half lands. A release stages
# the versioned assets (`PANEL_SKIP_CHANNEL=1 scripts/panel-release.sh …`) and
# this command is the deliberate flip, run when the matching nocx build is what a
# person downloads.
#
# It uploads the already-signed manifest and its signature; it never signs and
# never touches the versioned release, so the flip needs no signing key.
set -eu

dist="${1:?usage: scripts/panel-channel.sh <dist dir>}"
repo="${PANEL_RELEASE_REPO:-shady2k/davish}"

test -f "$dist/manifest.json" || {
  echo "$dist/manifest.json is missing; run scripts/panel-release.sh first" >&2
  exit 1
}
test -f "$dist/manifest.json.sig" || {
  echo "$dist/manifest.json.sig is missing; the manifest was never signed" >&2
  exit 1
}

version=$(node -e 'const m=require(process.argv[1]); if(!m.version||!m.notesUrl){process.exit(1)}; process.stdout.write(m.version)' "$(cd "$dist" && pwd)/manifest.json")
tag="panel-v$version"

# The channel may only name a version whose executables exist: a manifest whose
# URLs 404 is a panel that downloads nothing, and the mistake is invisible until
# somebody presses "Download".
gh release view "$tag" --repo "$repo" >/dev/null 2>&1 || {
  echo "release $tag does not exist; the channel cannot point at it" >&2
  exit 1
}

# The moving channel: signed manifest and signature only, never marked latest
# (that flag belongs to Davish's own application releases).
if gh release view panel-latest --repo "$repo" >/dev/null 2>&1; then
  gh release upload panel-latest "$dist/manifest.json" "$dist/manifest.json.sig" \
    --repo "$repo" --clobber
else
  gh release create panel-latest \
    "$dist/manifest.json" "$dist/manifest.json.sig" \
    --repo "$repo" \
    --target "$(git rev-list -n 1 "$tag")" \
    --title "Server Panel component channel" \
    --notes "The signed manifest the panel component is installed from. The binaries it names are in the release for its version." \
    --prerelease
fi

echo "channel panel-latest now serves $version (nocx reads releases/download/panel-latest/manifest.json)"
