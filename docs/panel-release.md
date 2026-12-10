# Releasing the Server Panel component

nocx draws its Server Panel in a separate process and lets a person download that
process on first use. The process is this repository's binary, started as
`davish panel --host … --module … --origin …` ([`docs/panel.md`](panel.md)). This
document is how one release of it is built, signed and published.

The component is a **separate GPL-3.0 artifact**: it is not part of nocx's MIT
package, and every release below is built from a public tag in this repository,
which is what GPL-3.0 asks of us.

## What a release contains

| asset                     | what it is                                              |
| ------------------------- | ------------------------------------------------------- |
| `davish-darwin-universal` | the binary, universal (arm64 + x86_64)                  |
| `davish-linux-amd64`      | the binary                                              |
| `manifest.json`           | the document nocx verifies, naming the two above        |
| `manifest.json.sig`       | its detached ML-DSA-65 signature                        |

A bare executable and no archive: nocx's component cache stores exactly one file
named `davish` per version, so an archive would be a format nocx does not have.

## One version, two releases

`panel-v<version>` (for example `panel-v1.16.0-panel.1`) is the **versioned
release**: the executables live there, and the manifest names them by URL under
that tag. The script refuses a tag that already has a release, so a version is
published once.

A versioned tag is not a lock. GitHub lets an asset of a published release be
replaced and a tag be moved, and this repository has no ruleset that says
otherwise. **What protects a person is the `SHA-256` inside the signed manifest,
not the tag**: nocx checks it before activating a copy and again before every
launch, so replaced bytes are refused rather than run, while the copy already
installed keeps working. Treat the tag as a name, and never publish a version
twice.

`panel-latest` is the **moving channel**: it carries only `manifest.json` and
`manifest.json.sig`, and is never marked "latest" — that flag belongs to
Davish's own application releases. nocx reads
`https://github.com/shady2k/davish/releases/download/panel-latest/manifest.json`,
so its configured address never changes while each manifest it serves names the
version's own release.

**The versioned release and the channel flip are two steps.** The component and
nocx move together: nocx refuses a component whose wire identifier is not the
one its bridge speaks, before a byte is downloaded. A channel that names a newer
contract than the nocx `main` serves therefore breaks the panel until that half
lands, so a release is staged (`PANEL_SKIP_CHANNEL=1`) and the channel is moved
deliberately, once the matching nocx build is what a person downloads. The
manifest's `componentProtocol` is read from `internal/panel/bridge.go`'s
`bridgeVersion`, never repeated in the script: a second copy would drift exactly
when a release is in a hurry.

## How to publish one

The binaries come from the workflow this repository already runs — `ci.yml`
builds the app on macOS (universal), Ubuntu and Windows on every pull request,
and its `check (macos-latest)` and `check (ubuntu-24.04)` jobs upload what they
built. A release is the Linux build of `ubuntu-24.04` and the `Davish.app`
binary of `macos-latest`, at one commit.

1. Tag the commit to release and push the tag. The tag names the source the
   releases must correspond to:

   ```sh
   git tag panel-v1.16.0-panel.1
   git push origin panel-v1.16.0-panel.1
   ```

2. Run `ci.yml` on the commit the tag names — `gh workflow run ci.yml --ref
   <branch>` works on any pushed branch, and a pull request at that commit is
   how it was reached before `workflow_dispatch` existed — and download that
   run's artifacts:

   ```sh
   gh run download --repo shady2k/davish --dir /tmp/panel-artifacts \
     "$(gh run list --repo shady2k/davish --workflow ci --limit 1 --json databaseId --jq '.[0].databaseId')"
   ```

3. Flatten them into one directory under the names the manifest expects, and
   check the binary still answers panel mode before it is published:

   ```sh
   mkdir -p /tmp/panel-artifacts/dist
   cp "/tmp/panel-artifacts/davish-macOS/Davish.app/Contents/MacOS/Davish" \
      /tmp/panel-artifacts/dist/davish-darwin-universal
   tar -xzf /tmp/panel-artifacts/davish-Linux/Davish-ci-linux-amd64.tar.gz \
      -C /tmp/panel-artifacts Davish
   cp /tmp/panel-artifacts/Davish /tmp/panel-artifacts/dist/davish-linux-amd64
   chmod 755 /tmp/panel-artifacts/dist/davish-*
   /tmp/panel-artifacts/dist/davish-linux-amd64 panel --x   # prints the panel usage
   ```

   Running that check needs the GTK/WebKit libraries the application links
   (`libgtk-3-0`, `libwebkit2gtk-4.1-0` on Debian/Ubuntu) — the binary is the
   same one, panel mode simply never creates a window.

4. Publish, with the signing seed in the environment:

   ```sh
   export DAVISH_PANEL_SIGNING_KEY=…   # base64 ML-DSA-65 seed, see below
   PANEL_SKIP_CHANNEL=1 scripts/panel-release.sh 1.16.0-panel.1 /tmp/panel-artifacts/dist
   ```

   The script writes the manifest (`scripts/panel-manifest.mjs`), signs it
   (`updatesign panel-sign`) and publishes the version's release. With
   `PANEL_SKIP_CHANNEL=1` the channel stays where it is and the run prints the
   command that moves it.

5. Verify the signature somebody else made, against the key nocx compiles in
   (the public key below, base64):

   ```sh
   go run ./cmd/updatesign panel-verify /tmp/panel-artifacts/dist/manifest.json \
     <public key file>
   ```

   The person who holds the seed reports what they signed; this says whether what
   nocx will read proves it. A signature that passes here and is refused by nocx
   means the two builds disagree about the key — worth learning before a person
   presses "Download", not after.

6. Move the channel when the nocx half that speaks this component's wire
   identifier is what a person downloads:

   ```sh
   scripts/panel-channel.sh /tmp/panel-artifacts/dist
   ```

   It uploads the signed manifest and signature the staged release produced,
   refuses a version whose release does not exist, and needs no signing key. Run
   it only after the nocx that serves the same `bridgeVersion` is in `main`; that
   ordering is the pair, and nothing else enforces it.

## The signing key

The component's manifest is signed with **ML-DSA-65** (FIPS 204,
`crypto/mldsa`), not with the ed25519 key Davish's own updater uses: one
compromise must not reach both, and a build that trusts one must not accept the
other for the other's purpose. The signature covers the manifest's exact bytes
with the context string `nocx-component-manifest-v1`, which is what stops a
signature made for a nocx release from being replayed as a component manifest.

The seed is a 32-byte ML-DSA-65 seed, base64-encoded, and it lives in the team's
secret store (OpenBao) — not in this repository, not in GitHub, and not on a
machine between releases. It is read only for the signing step, exported as
`DAVISH_PANEL_SIGNING_KEY`, and never written to a checkout, an issue, a comment
or a log.

This repository's release automation is not allowed to write workflows or
secrets, so signing does not happen inside Actions: a CI signing step would need
the owner's own account to add `PANEL_SIGNING_KEY` and a build workflow first.
That also means **the release operator needs read access to the store entry** —
a release cannot be signed by someone the store refuses, and the entry's path
and the access around it are recorded in the release task, not here.

Public key (base64, ML-DSA-65, 1952 bytes) — this is what nocx compiles into its
component keyring:

```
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
```

## What nocx verifies, in order

1. The signature over `manifest.json`'s exact bytes, against the compiled key
   above, with the `nocx-component-manifest-v1` context.
2. `componentProtocol` equals the bridge version it serves (the fork's
   `bridgeVersion`, `davish-panel-v4`); anything else is refused before a byte
   is downloaded.
3. The artifact for the person's platform, then its declared `SHA-256` and size.
4. On every launch afterwards, the same checks over the copy in the cache.

A failed check leaves the previously verified copy untouched and starts nothing.
