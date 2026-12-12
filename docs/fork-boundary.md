# The fork boundary

This repository is a fork. Upstream (`2hjaito/davish`) releases, and the fork has to
take them: the Server Panel is a fork feature, and every upstream release that
cannot be merged costs the panel a working base. So the fork extends the product
in one place and nowhere else, and a program — not this page — says whether a
tree does.

`scripts/fork-gate.sh` compares the tree against the pinned upstream commit in
[`.github/fork-upstream.txt`](../.github/fork-upstream.txt):

```sh
git diff --name-status -C -M <pinned-sha> HEAD
```

Every path that comes back must match a glob in
[`fork-allowlist.txt`](../fork-allowlist.txt) or have its exact content in
[`fork-baseline.txt`](../fork-baseline.txt). Anything else fails the push, and
fails CI once the job below is in the workflow.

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

`make hooks` puts the check in front of a push, and `make fork-check` runs it by
hand (`make check` includes it locally). **The repository's CI does not run it
yet**: the `check` job calls `go vet`, `go test` and `npm run …` directly rather
than `make check`, so the gate needs a job of its own in
`.github/workflows/ci.yml` — the one change in this mechanism that only a token
allowed to edit workflows can land. The GitHub App the automation uses is
refused there; the maintainer's token is not. Until that job is applied, a pull
request is held by the pre-push hook and by review, not by CI.

With `--trusted-base origin/main` — what the CI job and the hook pass — the rules
come from `origin/main` and the tree cannot argue with them: the script
re-executes the trusted copy, the tree's `scripts/fork-gate.sh`,
`fork-allowlist.txt` and `.github/fork-upstream.txt` must be byte-identical to
the trusted ones, and `fork-baseline.txt` may only drop lines. An emptied hook,
an edited allowlist and a rewritten baseline are all refused.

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

A line is frozen whole — its path and the content it names — and four rules keep
the file a ratchet rather than an exemption:

- A frozen path whose content no longer matches its line is refused. Bring the
  behaviour into `internal/conn`/`internal/panel` and let the file return to its
  upstream content.
- A path that no longer differs from upstream is refused as stale, and its line
  must be dropped. The list only shrinks.
- A line is dropped only when its file is back to the upstream content; dropping
  it while the file still differs is refused, because the line is what keeps the
  file frozen.
- A line cannot be added, and its content cannot be edited: with a trusted base,
  every line must appear in `origin/main`'s copy exactly. New behaviour goes into
  the extension point, and unfreezing a file means moving the behaviour there,
  never rewriting the record.

The list is regenerated on `main` with `--write-baseline`, never inside a branch
that the gate checks.
