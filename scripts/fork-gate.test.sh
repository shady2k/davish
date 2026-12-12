#!/usr/bin/env sh
#
# Fixtures for scripts/fork-gate.sh.
#
# Each case builds a throwaway repository from the pinned upstream commit, puts
# the gate on it exactly as this branch has it, then commits one thing a fork
# must not do (or, once, one thing it may) and runs the gate the way CI runs it.
# A case passes when the gate's exit code and its message are both what the
# boundary means, so a gate that fails for the wrong reason — a typo, a missing
# file, an unreadable pin — does not read as protection.
#
# CI runs the gate the way this script's ci_run does: the copy of the script on
# the BASE ref, never the one in the tree under test. The cases that substitute
# the script, the allowlist or the pin exist to prove that: the tree's copy is
# not what decides, and a branch that edits the check it has to pass fails.
#
# The fixtures are local clones sharing this checkout's object store, so they
# need no network: the pinned commit is already here, and every run passes
# --no-fetch.
#
# Usage: sh scripts/fork-gate.test.sh
# Exit codes: 0 every case behaved, 1 a case did not.

set -u

here=$(cd -- "$(dirname -- "$0")" && pwd)
root=$(git -C "$here" rev-parse --show-toplevel)
gate_file=$root/scripts/fork-gate.sh
pin_file=$root/.github/fork-upstream.txt
allowlist_file=$root/.github/fork-allowlist.txt
workflow_file=$root/.github/workflows/panel-ci.yml

command -v git >/dev/null || { printf 'fork-gate.test: git is not on PATH\n' >&2; exit 1; }
[ -f "$gate_file" ] || { printf 'fork-gate.test: no gate at %s\n' "$gate_file" >&2; exit 1; }
[ -f "$pin_file" ] || { printf 'fork-gate.test: no pin at %s\n' "$pin_file" >&2; exit 1; }
[ -f "$allowlist_file" ] || { printf 'fork-gate.test: no allowlist at %s\n' "$allowlist_file" >&2; exit 1; }

pin_sha=$(sed -n 's/^sha //p' "$pin_file")
[ -n "$pin_sha" ] || { printf 'fork-gate.test: %s has no sha line\n' "$pin_file" >&2; exit 1; }
git cat-file -e "$pin_sha^{commit}" 2>/dev/null || {
	printf 'fork-gate.test: the pinned commit %s is not in this repository\n' "$pin_sha" >&2
	exit 1
}

tmp=$(mktemp -d "${TMPDIR:-/tmp}/fork-gate-test.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM
out=$tmp/output

passed=0
failed=0
code=0
fixtures=0
dir=

# The fixtures commit a lot, in repositories the caller may have no identity
# configured for; the environment carries it so no fixture depends on the box.
GIT_AUTHOR_NAME="fork gate fixtures"
GIT_AUTHOR_EMAIL="gate@example.invalid"
GIT_COMMITTER_NAME="fork gate fixtures"
GIT_COMMITTER_EMAIL="gate@example.invalid"
export GIT_AUTHOR_NAME GIT_AUTHOR_EMAIL GIT_COMMITTER_NAME GIT_COMMITTER_EMAIL

# A throwaway repository whose only history is the pinned upstream commit, with
# an empty working branch on top of it. Sets $dir: it must not run in a command
# substitution, or its counter increments in a subshell and every case reuses
# the first repository.
new_fixture() {
	fixtures=$((fixtures + 1))
	dir=$tmp/repo$fixtures
	git clone -q --shared --no-checkout "$root" "$dir" ||
		{ printf 'fork-gate.test: could not clone %s\n' "$root" >&2; exit 1; }
	git -C "$dir" checkout -q --detach "$pin_sha" ||
		{ printf 'fork-gate.test: %s is not in %s\n' "$pin_sha" "$root" >&2; exit 1; }
	git -C "$dir" checkout -q -B work
	git -C "$dir" config commit.gpgsign false
}

commit_all() { # dir message
	git -C "$1" add -A
	git -C "$1" commit -q -m "$2"
}

# The gate as this branch carries it, committed onto the fixture. refs/heads/
# trusted is what CI would pass as the base ref for the next commit.
install_gate() {
	mkdir -p "$1/.github/workflows" "$1/scripts"
	cp "$pin_file" "$1/.github/fork-upstream.txt"
	cp "$allowlist_file" "$1/.github/fork-allowlist.txt"
	cp "$gate_file" "$1/scripts/fork-gate.sh"
	chmod +x "$1/scripts/fork-gate.sh"
	if [ -f "$workflow_file" ]; then
		cp "$workflow_file" "$1/.github/workflows/panel-ci.yml"
	fi
	commit_all "$1" "the fork gate"
	git -C "$1" update-ref refs/heads/trusted HEAD
}

# The way CI runs it: the trusted copy of the script from the base ref when the
# base carries one, and only otherwise the tree's own copy (the bootstrap).
ci_run() { # dir base_ref
	ci_dir=$1
	base=${2:-}
	if [ -n "$base" ] && git -C "$ci_dir" cat-file -e "$base:scripts/fork-gate.sh" 2>/dev/null; then
		git -C "$ci_dir" show "$base:scripts/fork-gate.sh" >"$tmp/trusted-gate.sh"
		( cd "$ci_dir" && sh "$tmp/trusted-gate.sh" --trusted-base "$base" --no-fetch ) >"$out" 2>&1
		code=$?
	else
		( cd "$ci_dir" && sh scripts/fork-gate.sh --no-fetch ) >"$out" 2>&1
		code=$?
	fi
}

# What a person runs by hand in the tree: the tree's script, which is supposed
# to hand over to the trusted copy.
local_run() { # dir base_ref
	( cd "$1" && sh scripts/fork-gate.sh --trusted-base "$2" --no-fetch ) >"$out" 2>&1
	code=$?
}

check() { # name expected_code expected_text
	if [ "$code" -eq "$2" ] && grep -F -q -- "$3" "$out"; then
		passed=$((passed + 1))
		printf 'ok   %s — exit %s, "%s"\n' "$1" "$code" "$3"
	else
		failed=$((failed + 1))
		printf 'FAIL %s — exit %s (wanted %s) and wanted "%s"\n' "$1" "$code" "$2" "$3"
		sed 's/^/     | /' "$out"
	fi
}

printf 'fork-gate.test: fixtures from upstream %s\n\n' "$(printf '%.12s' "$pin_sha")"

# (a) an upstream module is edited.
new_fixture
install_gate "$dir"
printf '\n// the fork decided to change an upstream module\n' >>"$dir/internal/app/app.go"
commit_all "$dir" "edit an upstream module"
ci_run "$dir" trusted
check "a. edits an upstream module" 1 "internal/app/app.go is modified"

# (b) an upstream file is deleted.
new_fixture
install_gate "$dir"
git -C "$dir" rm -q internal/app/app.go
commit_all "$dir" "delete an upstream file"
ci_run "$dir" trusted
check "b. deletes an upstream file" 1 "internal/app/app.go is deleted"

# (c) an upstream file is renamed, which leaves the boundary at both ends.
new_fixture
install_gate "$dir"
git -C "$dir" mv internal/app/app.go internal/app/app_fork.go
commit_all "$dir" "rename an upstream file"
ci_run "$dir" trusted
check "c. renames an upstream file" 1 "a rename: R100 internal/app/app.go internal/app/app_fork.go"

# (d) an upstream module is copied into the extension point. Without
# --find-copies-harder git would call this a plain addition and the gate would
# wave an upstream module fork through.
new_fixture
install_gate "$dir"
mkdir -p "$dir/internal/panel"
cp "$dir/internal/app/app.go" "$dir/internal/panel/app.go"
commit_all "$dir" "copy an upstream module into the extension point"
ci_run "$dir" trusted
check "d. copies an upstream module" 1 "a copy: C100 internal/app/app.go internal/panel/app.go"

# (e) the branch widens its own allowlist.
new_fixture
install_gate "$dir"
printf 'internal/app/**\n' >>"$dir/.github/fork-allowlist.txt"
commit_all "$dir" "widen the allowlist"
ci_run "$dir" trusted
check "e. widens the allowlist" 1 ".github/fork-allowlist.txt differs from trusted"

# (f) the branch substitutes the gate script with one that always passes.
new_fixture
install_gate "$dir"
printf '#!/bin/sh\nexit 0\n' >"$dir/scripts/fork-gate.sh"
commit_all "$dir" "substitute the gate"
ci_run "$dir" trusted
check "f. substitutes the gate script" 1 "scripts/fork-gate.sh differs from trusted"

# (g) the branch substitutes the pin, here for a commit that does not exist.
new_fixture
install_gate "$dir"
sed 's/^sha .*/sha 0000000000000000000000000000000000000000/' "$pin_file" >"$dir/.github/fork-upstream.txt"
commit_all "$dir" "substitute the pin"
ci_run "$dir" trusted
check "g. substitutes the pin" 1 ".github/fork-upstream.txt differs from trusted"

# (h) the pin itself names a commit this repository does not have. There is no
# trusted base here, so this is the pin being read and refused on its own.
new_fixture
install_gate "$dir"
sed 's/^sha .*/sha 1111111111111111111111111111111111111111/' "$pin_file" >"$dir/.github/fork-upstream.txt"
commit_all "$dir" "pin a commit nobody has"
ci_run "$dir" ""
check "h. wrong upstream sha" 2 "is not in this repository"

# (i) a tree whose history does not descend from the pin. The diff would be
# meaningless, so it is refused before the diff is taken.
new_fixture
install_gate "$dir"
git -C "$dir" checkout -q --orphan divorced
commit_all "$dir" "a history of its own"
ci_run "$dir" ""
check "i. does not descend from the pin" 1 "HEAD does not descend from the pinned upstream commit"

# (j) the positive case: only new files, all inside the extension point.
new_fixture
install_gate "$dir"
mkdir -p "$dir/internal/panel" "$dir/cmd/davish-panel" "$dir/frontend/src/panel" "$dir/test/panel"
printf 'package panel\n' >"$dir/internal/panel/panel.go"
printf 'package main\n' >"$dir/cmd/davish-panel/main.go"
printf 'export const panel = true\n' >"$dir/frontend/src/panel/panel.ts"
printf 'package panel_test\n' >"$dir/test/panel/panel_test.go"
commit_all "$dir" "add the extension point"
ci_run "$dir" trusted
check "j. only new allowlisted files" 0 "all in the extension point"

# (j1) the one upstream modification the boundary admits: the pinned dependency
# files. The fork ships github.com/pkg/sftp past the version upstream pins, so
# go.mod changes and go.sum follows it.
new_fixture
install_gate "$dir"
printf '\n// a pinned dependency\n' >>"$dir/go.mod"
commit_all "$dir" "pin a dependency"
ci_run "$dir" trusted
check "j1. modifies go.mod" 0 "the only upstream paths a change may modify are go.mod go.sum (1 modified here)"

# (j2) go.sum on its own is the same exception.
new_fixture
install_gate "$dir"
printf '\n# a pinned checksum\n' >>"$dir/go.sum"
commit_all "$dir" "pin a checksum"
ci_run "$dir" trusted
check "j2. modifies go.sum" 0 "the only upstream paths a change may modify are go.mod go.sum (1 modified here)"

# (j3) the exception is exactly two paths, not a category: a pinned dependency
# does not license an edit to any other upstream file.
new_fixture
install_gate "$dir"
printf '\n// a pinned dependency\n' >>"$dir/go.mod"
printf '\n// the fork decided to change an upstream module after all\n' >>"$dir/internal/app/app.go"
commit_all "$dir" "pin a dependency and edit an upstream module"
ci_run "$dir" trusted
check "j3. a pin does not license another edit" 1 "internal/app/app.go is modified"

# (j4) a different upstream file on its own is still refused.
new_fixture
install_gate "$dir"
printf '\n<!-- the fork decided to edit the README -->\n' >>"$dir/README.md"
commit_all "$dir" "edit an upstream file that is not pinned"
ci_run "$dir" trusted
check "j4. edits an unlisted upstream file" 1 "README.md is modified"

# (k) the trusted base refuses a branch that edits its own gate. The tree's own
# rules already refuse it as a modification of an allowlisted file; the trusted
# base refuses it whatever the copy in the tree says.
new_fixture
install_gate "$dir"
printf 'internal/app/**\n' >>"$dir/.github/fork-allowlist.txt"
printf '\n// the widened list would have let this through\n' >>"$dir/internal/app/app.go"
commit_all "$dir" "widen the list and use it"
ci_run "$dir" ""
check "k1. a widened list is a modification" 1 " is modified"
local_run "$dir" trusted
check "k2. --trusted-base refuses its own gate" 1 ".github/fork-allowlist.txt differs from trusted"

# (l1) the bootstrap: no gate on the base and the base is the pin itself, which
# is the one run where the tree's own pin and allowlist are measured. It says so
# on stderr, and it admits the gate's files and nothing else.
new_fixture
git -C "$dir" update-ref refs/heads/pin "$pin_sha"
install_gate "$dir"
local_run "$dir" pin
check "l1. bootstrap on the pinned commit" 0 "bootstrap"

# (l2) the same tree, bootstrapped from a base that is not the pin: refused.
new_fixture
printf '\n<!-- a base that is not the pin -->\n' >>"$dir/README.md"
commit_all "$dir" "a base of our own"
git -C "$dir" update-ref refs/heads/not-pin HEAD
install_gate "$dir"
local_run "$dir" not-pin
check "l2. a base without a gate that is not the pin" 1 "carries no gate and is not the pinned upstream commit"

# (l3) the reproduction from the review: the gate lands first, then a second
# commit widens the allowlist and adds a file it licenses. The bootstrap covers
# the commit introducing the gate, not a branch that keeps using one.
new_fixture
git -C "$dir" update-ref refs/heads/pin "$pin_sha"
install_gate "$dir"
printf 'internal/app/**\n' >>"$dir/.github/fork-allowlist.txt"
printf 'package app\n' >"$dir/internal/app/evil.go"
commit_all "$dir" "widen the list and use it, after the gate"
local_run "$dir" pin
check "l3. the bootstrap admits the gate only" 1 "internal/app/evil.go"

# (l4) a base that carries part of the gate and not the pin is neither shape.
new_fixture
mkdir -p "$dir/.github"
cp "$allowlist_file" "$dir/.github/fork-allowlist.txt"
commit_all "$dir" "part of the gate"
git -C "$dir" update-ref refs/heads/part HEAD
install_gate "$dir"
local_run "$dir" part
check "l4. a base with part of the gate" 1 "carries .github/fork-allowlist.txt but no .github/fork-upstream.txt"

# (l5) --trusted-base on a ref that does not exist: an error, never a fallback to
# another ref.
new_fixture
install_gate "$dir"
local_run "$dir" no-such-ref
check "l5. an unresolvable trusted base" 2 "is not in this repository; fetch it"

# (l6) a tree with no pin at all: nothing to measure the boundary against.
new_fixture
install_gate "$dir"
git -C "$dir" rm -q .github/fork-upstream.txt
commit_all "$dir" "drop the pin"
ci_run "$dir" ""
check "l6. the pin is missing" 2 "the upstream pin is missing"

# (l7) the bootstrap is the gate's own commit and nothing else, so the pin
# exception does not stretch to it: a tree that introduces the gate and edits
# go.mod in the same commit is a second commit's work wearing the bootstrap's
# name.
new_fixture
git -C "$dir" update-ref refs/heads/pin "$pin_sha"
install_gate "$dir"
printf '\n// a dependency the gate is not allowed to bring\n' >>"$dir/go.mod"
commit_all "$dir" "introduce the gate and pin a dependency"
local_run "$dir" pin
check "l7. the bootstrap does not pin dependencies" 1 "go.mod is modified"

# (m) the workflow is behind the gate too, when the branch carries it.
if [ -f "$workflow_file" ]; then
	new_fixture
	install_gate "$dir"
	printf '\n# the fork edits its own workflow\n' >>"$dir/.github/workflows/panel-ci.yml"
	commit_all "$dir" "edit the workflow"
	ci_run "$dir" trusted
	check "m. substitutes the workflow" 1 ".github/workflows/panel-ci.yml differs from trusted"
else
	printf 'skip m. substitutes the workflow — this branch carries no %s\n' \
		".github/workflows/panel-ci.yml"
fi

# (n) git diff itself fails: the pinned commit is a commit object whose tree is
# not in the repository. Read through a pipeline this would look like an empty
# diff, and an empty diff is a clean tree.
new_fixture
install_gate "$dir"
broken=$(printf 'tree %s\nauthor gate <gate@example.invalid> 0 +0000\ncommitter gate <gate@example.invalid> 0 +0000\n\nno tree\n' \
	0000000000000000000000000000000000000000 |
	git -C "$dir" hash-object -t commit -w --stdin)
sed "s/^sha .*/sha $broken/" "$pin_file" >"$dir/.github/fork-upstream.txt"
git -C "$dir" add -A
broken_tree=$(git -C "$dir" write-tree)
broken_head=$(git -C "$dir" commit-tree "$broken_tree" -p "$broken" -m "a base whose tree is not there")
git -C "$dir" update-ref refs/heads/work "$broken_head"
ci_run "$dir" ""
check "n. git diff fails" 2 "failed; the boundary cannot be measured"

# (o) a path with a newline in its name, inside the extension point and admitted
# by a widened glob would otherwise split one record into two additions.
new_fixture
install_gate "$dir"
injected=$(printf 'internal/panel/x\nA\ninternal/panel/y')
mkdir -p "$dir/$(dirname "$injected")"
printf 'the fork wrote this\n' >"$dir/$injected"
commit_all "$dir" "a name with a newline"
ci_run "$dir" trusted
check "o. a path with a newline" 1 "reports a quoted path"

printf '\nfork-gate.test: %s case(s) passed, %s failed\n' "$passed" "$failed"
[ "$failed" -eq 0 ]
