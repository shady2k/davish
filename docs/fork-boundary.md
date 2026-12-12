# The fork boundary

This repository is a fork. Upstream (`2hjaito/davish`) releases, and the fork has to
take them: the Server Panel is a fork feature, and every upstream release that
cannot be merged costs the panel a working base. So the fork extends the product
in one place and nowhere else, and a program — not this page — says whether a
tree does.

`scripts/fork-gate.sh` compares the tree against the pinned upstream commit in
[`.github/fork-upstream.txt`](../.github/fork-upstream.txt):

```sh
git diff --name-only --no-renames <pinned-sha> HEAD
```

Every path that comes back must match a glob in
[`fork-allowlist.txt`](../fork-allowlist.txt) or be an entry in
[`fork-baseline.txt`](../fork-baseline.txt). Anything else fails the push and
fails CI.

The delta is read with `git diff --name-status`, so a rename or a copy names both
of its paths and both are checked: an upstream file cannot leave the boundary by
being moved, and upstream code does not enter the extension point by being
copied into it. A deletion is checked like any other change — a file upstream has
cannot simply disappear.

## The extension point

- `internal/conn/**` — the transport the launcher supplies: exec, buffered files,
  the optional filesystem capability.
- `internal/panel/**` — the frame, its bridge, and the bindings an applet mounts.
- `panel.go`, `main_panel.go`, `main.go` — the `davish panel` entry point.
- `scripts/panel-*`, `cmd/panelsign` — the component's build, manifest and
  signature.
- The panel's own frontend (`frontend/src/panel.ts`, `frontend/src/Panel.svelte`,
  `frontend/src/lib/api/panel*`, `frontend/src/lib/i18n/panel.ts`), its documents
  and `test/panel/**`.

An upstream module is deliberately absent. If a feature needs more than the
transport offers, the contract grows in `internal/conn` and the applet asks for
it; a `switch` on a module, a second classifier or a direct edit of
`internal/docker`, `internal/fs`, `internal/nginx` is the thing this gate exists
to stop.

## Running it

```sh
scripts/fork-gate.sh            # check HEAD against the pin
scripts/fork-gate.sh --report   # print the classification, always exit 0
make hooks                      # once per checkout: git config core.hooksPath .githooks
```

`make hooks` is what puts the check in front of a push, and CI runs the same
script through `make check` (`fork-check`). Both read the script, the allowlist
and the pin from `origin/main` (`--trusted-base`), so a pull request cannot widen
the boundary it has to pass; only the change that first lands them runs the copy
in its own tree.

The dedicated `fork-boundary` job that fails in seconds, instead of after the Go
build, needs a token allowed to edit `.github/workflows/`. The maintainer holds
one; the GitHub App the automation uses does not.

The first run fetches the pinned upstream tag from GitHub (a shallow fetch of one
commit). A moved tag is not a new release: the gate refuses it and asks a human to
verify the release and update the pin in its own commit.

## The baseline

`fork-baseline.txt` records the drift that predates the gate: upstream modules the
panel's transport work rewired before the boundary existed. Each line is the
content the path was frozen at:

```
<blob sha at HEAD><TAB><path>
```

Three rules keep it a ratchet rather than an exemption:

- A frozen path whose content no longer matches its line is refused. Bring the
  behaviour into `internal/conn`/`internal/panel` and let the file return to its
  upstream content.
- A path that no longer differs from upstream is refused as stale, and its line
  must be deleted. The list only shrinks.
- A pull request cannot add a line that `origin/main` does not already carry.

A deliberate change to a frozen file updates that line's blob in the same commit,
so the diff shows the decision. There is no way to add a new path to the baseline:
new behaviour goes into the extension point.
