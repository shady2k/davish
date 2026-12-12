#!/usr/bin/env sh
#
# The davish fork's boundary against upstream.
#
# The fork adds an embedded Server Panel to a product upstream does not have, and
# it has to keep merging cleanly with every upstream release. So the fork extends
# the product by ADDING files inside one narrow extension point and by touching
# nothing upstream wrote. This script is what checks that.
#
# It measures the whole delta between the pinned upstream commit and HEAD and
# admits only additions (A) whose path matches a glob in
# .github/fork-allowlist.txt. A modification, a deletion or a type change fails
# with the path and what to do about it. A second pass runs git's rename and copy
# detection and refuses any R or C record that comes back.
#
# There is exactly one exception, and it is a closed list written in this script
# and nowhere else: go.mod and go.sum may be MODIFIED, because the fork has to
# pin a dependency upstream still ships at an older, vulnerable version. The gate
# prints the list on every run, and a modification to any other upstream path
# still fails — the exception is two paths, not a category. The list is part of
# the script, so widening it is a change to the gate, which the trusted base
# refuses from a branch.
#
# The pin is a commit, never a tag. A tag can move, and a boundary is only
# meaningful against the exact release tree it was drawn on.
#
# Usage:
#   scripts/fork-gate.sh                    check HEAD against the pin
#   scripts/fork-gate.sh --trusted-base R   take the rules from git ref R
#   scripts/fork-gate.sh --no-fetch         never reach the network
#
# Exit codes: 0 the tree is inside the boundary, 1 a boundary violation, 2 the
# gate cannot answer — bad usage, or a diff or a pin it cannot resolve. There is
# no flag that turns a violation into a pass.
#
# WHAT THIS DOES NOT PROVE. Rename and copy detection (git diff -M -C
# --find-copies-harder) compares file contents heuristically and reports what it
# recognises. So this gate proves that no upstream file is modified (except the
# pinned dependency files above), deleted, renamed or type-changed, and that no
# upstream module was copied into the extension point in full. It does NOT prove
# that no fragment of upstream code
# was pasted into a new file: the first forty lines of internal/app/app.go in a
# new file under internal/panel is an A, and the gate admits it if the path is
# allowlisted. The "not even fragments" half of the invariant rests on the
# allowlist being narrow and on review, not on this script — a similarity
# heuristic that decides here would be a worse copy of that review, and once it
# is believed, every miss is a silent breach.
#
# The heuristic is blunt in the other direction too: an added file with no content
# is a copy of every empty upstream file at once, and is refused as one. That is
# the safe direction to be wrong in, and the message names both paths.
#
# With --trusted-base (CI passes the base of a pull request, or the previous tip
# of the branch a push replaces) the script, the allowlist and the pin come from
# that ref and not from the tree being checked: CI runs the trusted copy of the
# script, and the tree's scripts/fork-gate.sh, .github/fork-allowlist.txt,
# .github/fork-upstream.txt and .github/workflows/panel-ci.yml must be
# byte-identical to the trusted ones. A branch therefore cannot weaken, empty or
# widen the check it has to pass.
#
# One situation is not a weakened check but the bootstrap, and it is allowed in
# exactly one shape: the base carries NO gate file at all — no pin, no allowlist,
# no script — it is the pinned upstream commit itself, and the tree adds the gate
# files and nothing else. That is the commit introducing the gate onto a clean
# upstream tree, and the only run where the tree's own pin and allowlist are what
# is measured. Any other base without a gate fails, and so does a bootstrap tree
# that brings one more file: otherwise a branch would name its own rules after
# its first commit and then use them. The bootstrap says so on stderr, because it
# is the one run a person has to read rather than believe.
#
# Paths are read from the line form and never from the NUL stream. With -z off,
# git quotes and escapes any path holding a control character, a quote or a
# backslash, so a record is one line and the tab is always the separator; a
# quoted path is refused rather than decoded, because a name this script decodes
# differently from git is a path nobody checked, and a newline in a name is
# exactly what turns one record into two.
#
# POSIX sh on purpose: the fork is built on macOS, whose /bin/sh is bash 3.2 and
# whose /bin/bash is no newer, so nothing here may need bash 4.

set -eu

tab=$(printf '\t')
cr=$(printf '\r')

pin_path=.github/fork-upstream.txt
allowlist_path=.github/fork-allowlist.txt
gate_path=scripts/fork-gate.sh
workflow_path=.github/workflows/panel-ci.yml
test_path=scripts/fork-gate.test.sh

# The files the gate itself consists of. The bootstrap admits these and nothing
# else: it is the commit that introduces the gate, not a second commit that uses
# one.
gate_files="$pin_path $allowlist_path $gate_path $test_path $workflow_path"

# The only upstream paths a change may modify. Written here rather than in the
# allowlist because the allowlist admits new paths and this is the opposite kind
# of exception, and kept to exactly two because a category here would grow.
pinned_paths="go.mod go.sum"

trusted_base=""
may_fetch=1

usage() {
	sed -n '3,/^# Exit codes/p' "$0" | sed 's/^# \{0,1\}//'
}

die() {
	printf 'fork-gate: %s\n' "$*" >&2
	exit 2
}

# refuse <headline>, the explanation on stdin. Usage and environment problems
# exit 2; this is for the tree, which is exit 1.
refuse() {
	printf '\nfork-gate: %s\n\n' "$1" >&2
	sed 's/^/  /' >&2
	printf '\n' >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case $1 in
	--trusted-base)
		[ $# -ge 2 ] || die "--trusted-base needs a git ref"
		trusted_base=$2
		shift 2
		continue
		;;
	--no-fetch) may_fetch=0 ;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		printf 'fork-gate: unknown argument %s\n\n' "$1" >&2
		usage >&2
		exit 2
		;;
	esac
	shift
done

root=$(git rev-parse --show-toplevel 2>/dev/null || true)
[ -n "$root" ] || die "not in a git repository; run this from the fork's checkout"
root=$(cd -- "$root" && pwd)
command -v git >/dev/null || die "git is not on PATH"

git_at() { git -C "$root" "$@"; }

tmp=$(mktemp -d "${TMPDIR:-/tmp}/fork-gate.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

# Load one gate file from the trusted ref; 1 when that ref does not carry it.
load_trusted() {
	rm -f "$2"
	git_at show "$trusted_base:$1" >"$2" 2>/dev/null
}

trusted_active=0
bootstrap=0
base_commit=""
if [ -n "$trusted_base" ]; then
	# No fallback: a base that does not resolve is an error, never a guess at
	# another ref. CI has to fetch the base it is measuring against.
	git_at rev-parse --verify --quiet "$trusted_base^{commit}" >/dev/null ||
		die "the trusted base $trusted_base is not in this repository; fetch it, there is no fallback to another ref"
	base_commit=$(git_at rev-parse --verify "$trusted_base^{commit}")

	trusted_pin=$tmp/trusted-pin.txt
	trusted_allowlist=$tmp/trusted-allowlist.txt
	trusted_gate=$tmp/trusted-gate.sh
	if load_trusted "$pin_path" "$trusted_pin"; then
		load_trusted "$allowlist_path" "$trusted_allowlist" ||
			die "the trusted base $trusted_base carries $pin_path but no $allowlist_path; the gate there is broken, so there is nothing trustworthy to run"
		load_trusted "$gate_path" "$trusted_gate" ||
			die "the trusted base $trusted_base carries $pin_path but no $gate_path; the gate there is broken, so there is nothing trustworthy to run"
		if [ "${FORK_GATE_TRUSTED:-0}" != 1 ]; then
			# Run the trusted logic, not the tree's: a pull request must not
			# decide what is measured. The copy lives in the git directory,
			# outside the working tree a commit can change.
			common=$(git_at rev-parse --git-common-dir)
			case $common in /*) ;; *) common=$root/$common ;; esac
			cp "$trusted_gate" "$common/fork-gate-trusted.sh"
			chmod +x "$common/fork-gate-trusted.sh"
			set -- --trusted-base "$trusted_base"
			if [ "$may_fetch" = 0 ]; then set -- "$@" --no-fetch; fi
			FORK_GATE_TRUSTED=1 exec sh "$common/fork-gate-trusted.sh" "$@"
		fi
		trusted_active=1
		pin_file=$trusted_pin
		allowlist=$trusted_allowlist
	else
		# A base without a pin. That is either the bootstrap (the base is the
		# clean upstream commit) or an error, and which one it is decided
		# below, once the pin is read. A base carrying part of the gate is
		# neither, so it stops here.
		for f in "$allowlist_path" "$gate_path"; do
			if git_at cat-file -e "$trusted_base:$f" 2>/dev/null; then
				refuse "$trusted_base carries $f but no $pin_path" <<EOF
A base that carries part of the gate and not the pin is neither a tree with a
gate to trust nor the clean upstream commit to bootstrap from, so there is
nothing here to measure against.

  base  $trusted_base
  has   $f
  wants $pin_path
EOF
			fi
		done
		bootstrap=1
		pin_file=$root/$pin_path
		allowlist=$root/$allowlist_path
	fi
else
	pin_file=$root/$pin_path
	allowlist=$root/$allowlist_path
fi

[ -f "$pin_file" ] || die "the upstream pin is missing: $pin_file"
[ -f "$allowlist" ] || die "the allowlist is missing: $allowlist"

# The pin: where to fetch from, the release tag for the message, and the commit
# that is actually measured.
pin_url=""
pin_tag=""
pin_sha=""
while IFS= read -r line; do
	line=${line%"$cr"}
	case $line in
	'' | '#'*) continue ;;
	url\ *) pin_url=${line#url } ;;
	tag\ *) pin_tag=${line#tag } ;;
	sha\ *) pin_sha=${line#sha } ;;
	*) die "$pin_file: unrecognised line: $line" ;;
	esac
done <"$pin_file"
[ -n "$pin_url" ] || die "$pin_file has no 'url' line"
[ -n "$pin_tag" ] || die "$pin_file has no 'tag' line"
[ -n "$pin_sha" ] || die "$pin_file has no 'sha' line"

# The sha is spliced into git commands, so it is exactly a commit id and nothing
# that could be read as an option or a revision expression.
case $pin_sha in
*[!0123456789abcdef]*) die "$pin_file: the sha is not lower-case hex: $pin_sha" ;;
esac
[ ${#pin_sha} -eq 40 ] || die "$pin_file: the sha has ${#pin_sha} characters, not 40: $pin_sha"

head=$(git_at rev-parse --verify HEAD 2>/dev/null) || die "HEAD does not resolve"

# The pin must be in the repository, and a tag that moved is not a new release.
if ! git_at cat-file -e "$pin_sha^{commit}" 2>/dev/null; then
	if [ "$may_fetch" = 0 ]; then
		die "upstream $pin_tag ($pin_sha) is not in this repository and --no-fetch was given; the boundary is measured against upstream, so this fails closed"
	fi
	printf 'fork-gate: fetching upstream %s (%s) from %s\n' "$pin_tag" "$pin_sha" "$pin_url"
	git_at fetch --no-tags --depth=1 "$pin_url" "refs/tags/$pin_tag" >/dev/null 2>&1 ||
		die "could not fetch $pin_tag from $pin_url; the boundary is measured against upstream, so this fails closed"
	peeled=$(git_at rev-parse 'FETCH_HEAD^{commit}')
	[ "$peeled" = "$pin_sha" ] ||
		die "upstream $pin_tag now peels to $peeled but the fork pins $pin_sha; a moved tag is not a new release — verify the release, then update $pin_path in its own commit"
fi

# The bootstrap is one shape and no other: no gate in the base, and the base is
# the pinned upstream commit itself.
if [ "$bootstrap" = 1 ]; then
	if [ "$base_commit" != "$pin_sha" ]; then
		refuse "$trusted_base carries no gate and is not the pinned upstream commit" <<EOF
A base without a gate can be one thing only: the clean upstream commit the gate
is being introduced onto. Any other base would let a branch name its own rules
after its first commit, which is the hole this rule closes.

  base  $trusted_base -> $base_commit
  pin   $pin_sha ($pin_tag)

Land the gate on the base branch first and measure this tree against that, or
point --trusted-base at the pinned commit itself. There is no fallback.
EOF
	fi
	printf 'fork-gate: bootstrap — %s (%.12s) carries no gate and is the pinned upstream commit, so this run measures the gate files this tree adds and nothing else\n' \
		"$trusted_base" "$base_commit" >&2
fi

# The tree's copies of the gate are the trusted ones, or they are the check
# being edited by the branch it guards.
if [ "$trusted_active" = 1 ]; then
	for f in "$pin_path" "$allowlist_path" "$gate_path" "$workflow_path"; do
		want=$(git_at rev-parse --verify --quiet "$trusted_base:$f" 2>/dev/null || true)
		have=$(git_at rev-parse --verify --quiet "HEAD:$f" 2>/dev/null || true)
		if [ -z "$want" ]; then
			if [ -n "$have" ]; then
				printf 'fork-gate: %s is not in %s; this tree adds it, and the run stays governed by the trusted script, allowlist and pin\n' \
					"$f" "$trusted_base"
			fi
			continue
		fi
		[ "$want" = "$have" ] || refuse "$f differs from $trusted_base" <<EOF
The gate is defined on $trusted_base, and a branch may not edit the check it has
to pass: widening the allowlist, substituting the pin or gutting the script
would each be a one-line way through.

Land the change on the base branch first, then rebase this branch — the trusted
copy of the script is what runs here either way.
EOF
	done
fi

entries=0
while IFS= read -r line; do
	line=${line%"$cr"}
	case $line in '' | '#'*) continue ;; esac
	entries=$((entries + 1))
done <"$allowlist"
[ "$entries" -gt 0 ] ||
	die "$allowlist has no path globs; an empty allowlist admits nothing and is never a way to pass"

is_gate_file() {
	for f in $gate_files; do
		[ "$f" = "$1" ] && return 0
	done
	return 1
}

is_pinned_path() {
	for f in $pinned_paths; do
		[ "$f" = "$1" ] && return 0
	done
	return 1
}

matches_allowlist() {
	while IFS= read -r glob; do
		glob=${glob%"$cr"}
		case $glob in '' | '#'*) continue ;; esac
		# Unquoted on purpose: this is a glob match, and `*` also covers `/`.
		case $1 in $glob) return 0 ;; esac
	done <"$allowlist"
	return 1
}

if ! git_at merge-base --is-ancestor "$pin_sha" HEAD 2>/dev/null; then
	refuse "HEAD does not descend from the pinned upstream commit" <<EOF
  HEAD  $head
  pin   $pin_sha ($pin_tag)

The boundary is "the upstream release plus new files", so the delta is only
honest while upstream's history is still there. A tree with a history of its own
is not that release plus an extension point.

Rebase onto $pin_tag; do not rewrite or graft away the upstream commits.
EOF
fi

# git diff writes to a file and its status is checked on its own: read through a
# pipeline, a failed diff would look like an empty one and the gate would report
# a clean tree it never saw.
diff_to() {
	diff_out=$1
	shift
	if ! git_at -c core.quotepath=false diff "$@" >"$diff_out" 2>"$tmp/diff-error"; then
		printf 'fork-gate: git diff %s failed; the boundary cannot be measured:\n' "$*" >&2
		sed 's/^/  /' "$tmp/diff-error" >&2
		exit 2
	fi
}

# Pass one: renames and copies, which are what rename detection finds and which
# the pass after this one would see as their parts. It runs first so a moved file
# is reported as a move and not as a deletion.
diff_to "$tmp/moves" --name-status -M -C --find-copies-harder "$pin_sha" HEAD
while IFS= read -r line; do
	[ -n "$line" ] || continue
	status=${line%%"$tab"*}
	case $status in
	R[0-9]*) what="a rename" ;;
	C[0-9]*) what="a copy" ;;
	*) continue ;;
	esac
	refuse "$what: $(printf '%s' "$line" | tr '\t' ' ')" <<EOF
Rename and copy detection is a similarity heuristic, and the gate refuses what
it finds rather than trusting it to be complete: upstream code must not leave the
boundary by being moved, and a full copy of an upstream module is that module
edited under a new name — the next upstream release changes the original and the
copy keeps the old behaviour silently, out of sight of any diff.

Keep the upstream file where upstream keeps it, and write what the fork needs as
its own code rather than as upstream's under another name.
EOF
done <"$tmp/moves"

# Pass two: every record is exactly (status, path), because renames are off.
diff_to "$tmp/changes" --name-status --no-renames "$pin_sha" HEAD

added=0
modified=0
while IFS= read -r line; do
	[ -n "$line" ] || continue
	status=${line%%"$tab"*}
	path=${line#*"$tab"}
	[ "$path" != "$line" ] || die "unparseable record from git diff: $line"
	case $status in
	A | M | D | T) ;;
	*) die "unparseable record from git diff: $line" ;;
	esac

	case $path in
	'"'*)
		refuse "the diff reports a quoted path: $path" <<EOF
With -z off, git quotes and escapes a path that holds a control character — a
newline, a carriage return, a tab — a quote or a backslash. This gate refuses
such a path instead of decoding it: a name it decodes one way while git reads
another is a path nobody checked, and a newline in a name is exactly what turns
one record into two.

If the file is the fork's own, give it a plain ASCII name.
EOF
		;;
	esac

	case $status in
	A)
		if [ "$bootstrap" = 1 ] && ! is_gate_file "$path"; then
			refuse "$path is not part of the gate, and this is the bootstrap" <<EOF
A base without a gate can only bootstrap the commit that introduces the gate
itself. A tree that also brings work of its own is the case the rule exists to
refuse: with no trusted rules on the base, that tree would be measuring itself
against an allowlist it brought.

Land the gate first, then open the branch that uses it.
EOF
		fi
		if ! matches_allowlist "$path"; then
			refuse "$path is a new path outside the fork's extension point" <<EOF
New files are the only way this fork extends davish, and only inside the
allowlist in $allowlist_path. Everything else stays as upstream wrote it, so
that the next upstream release merges without a conflict.

If this path belongs to the extension point, add its glob to that file in its
own pull request against the base branch — the gate is under CODEOWNERS, and a
branch never edits the check it has to pass.
EOF
		fi
		added=$((added + 1))
		;;
	M)
		if [ "$bootstrap" = 0 ] && is_pinned_path "$path"; then
			modified=$((modified + 1))
			continue
		fi
		refuse "$path is modified" <<EOF
Upstream wrote this file. Every upstream release will fight the edit and the
next merge will be a conflict here, which is exactly what this fork exists to
avoid.

Put the behaviour in the extension point instead: internal/panel (the panel's
own bindings), cmd/davish-panel (its entrypoint), frontend/src/panel (its
renderer) — new files under the fork's own names.

If it truly cannot live there, the boundary itself is being rewritten: that is
the owner's scope decision, not a pull request's.
EOF
		;;
	D)
		refuse "$path is deleted" <<EOF
Deleting a file upstream ships is a change to upstream like any other, and the
next release puts it back in the middle of a merge.

If the fork does not want the behaviour, leave the file alone and stop calling
it from the extension point.
EOF
		;;
	T)
		refuse "$path changed type" <<EOF
git reports that the path changed between a regular file, a symlink and a
submodule. That is an upstream file rewritten in place, whatever the content
looks like.

Keep it as upstream has it; the fork's own files go in the extension point.
EOF
		;;
	esac
done <"$tmp/changes"

printf 'fork-gate: inside the boundary — upstream %s (%.12s) .. HEAD (%.12s): %s new path(s), all in the extension point\n' \
	"$pin_tag" "$pin_sha" "$head" "$added"
printf 'fork-gate: the only upstream paths a change may modify are %s (%s modified here); every other upstream edit, deletion, rename or type change fails\n' \
	"$pinned_paths" "$modified"
exit 0
