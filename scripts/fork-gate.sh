#!/usr/bin/env sh
#
# The davish fork's boundary against upstream.
#
# The fork adds an embedded Server Panel to a product upstream does not have,
# and it has to keep merging cleanly with every upstream release. So the fork
# extends the product by ADDING files inside one narrow extension point and by
# touching nothing upstream wrote. This script is what proves it: it measures
# the whole delta between the pinned upstream commit and HEAD.
#
#     git diff --name-status -z -M -C --find-copies-harder <pin> HEAD
#
# Every record must be an addition (A) whose path matches a glob in
# .github/fork-allowlist.txt. A modification, a deletion, a type change, a
# rename or a copy fails with the path and what to do about it. A rename or a
# copy names both of its paths, because upstream code must not leave the
# boundary by being moved nor enter it by being copied in, and copies are why
# the diff runs with --find-copies-harder: without it, copying an upstream
# module into internal/panel would read as a harmless addition.
#
# The pin is a commit, never a tag. A tag can move, and the boundary is only
# meaningful against the exact release tree it was drawn on.
#
# Usage:
#   scripts/fork-gate.sh                    check HEAD against the pin
#   scripts/fork-gate.sh --trusted-base R   take the rules from git ref R
#   scripts/fork-gate.sh --no-fetch         never reach the network
#
# With --trusted-base (CI passes the base branch) the script, the allowlist and
# the pin come from that ref and not from the tree being checked: CI runs the
# trusted copy of the script, and the tree's scripts/fork-gate.sh,
# .github/fork-allowlist.txt, .github/fork-upstream.txt and
# .github/workflows/panel-ci.yml must be byte-identical to the trusted ones. A
# branch therefore cannot weaken, empty or widen the check it has to pass.
#
# Two situations are not a weakened check but an honest bootstrap, and both say
# so on stdout before anything is measured:
#
#   * the trusted ref carries no pin at all. That is the window in which the
#     gate itself is being introduced — the first commit of the fork, on a clean
#     upstream tree — so there is no earlier gate to trust and the tree's own
#     pin and allowlist are what is measured. It says so on stdout, naming the
#     commit it could not trust, because this is the one run that has to be read
#     by a person rather than believed.
#   * a gate file the trusted ref does not carry yet (the workflow, typically)
#     is added by the tree. The run is still governed by the trusted script,
#     allowlist and pin, so this decides nothing about whether the tree passes.
#
# Exit codes: 0 the tree is inside the boundary, 1 a boundary violation, 2 the
# gate cannot answer — bad usage, or a pin it cannot resolve. There is no flag
# that turns a violation into a pass.
#
# POSIX sh on purpose: the fork is built on macOS, whose /bin/sh is bash 3.2 and
# whose /bin/bash is no newer, so nothing here may need bash 4.
#
# git's -z stream is split on NUL and then on newlines, which no path in the
# trees we check contains; a path that does is refused as unparseable rather
# than guessed at.

set -eu

tab=$(printf '\t')
cr=$(printf '\r')

pin_path=.github/fork-upstream.txt
allowlist_path=.github/fork-allowlist.txt
gate_path=scripts/fork-gate.sh
workflow_path=.github/workflows/panel-ci.yml

trusted_base=""
may_fetch=1

usage() {
	sed -n '3,58p' "$0" | sed 's/^# \{0,1\}//'
}

die() {
	printf 'fork-gate: %s\n' "$*" >&2
	exit 2
}

# refuse <headline>, the explanation on stdin. Usage violations exit 2; this is
# for the tree, which is exit 1.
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
if [ -n "$trusted_base" ]; then
	git_at rev-parse --verify --quiet "$trusted_base^{commit}" >/dev/null ||
		die "the trusted base $trusted_base is not in this repository; fetch it (CI needs the base branch) or drop --trusted-base"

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
			# outside the working tree a pull request can change.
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
		# Bootstrap: the base carries no gate at all, so the tree's own rules are
		# the only ones that exist yet. Said out loud, never silent.
		pin_file=$root/$pin_path
		allowlist=$root/$allowlist_path
		printf 'fork-gate: bootstrap — %s (%.12s) carries no %s, so the gate is arriving with this tree and its own pin and allowlist are what is measured. Every run after this one takes them from the base again.\n' \
			"$trusted_base" "$(git_at rev-parse --verify "$trusted_base^{commit}")" "$pin_path"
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

# The sha is spliced into git commands, so it is exactly a commit id and
# nothing that could be read as an option or a revision expression.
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

git_at diff --name-status -z -M -C --find-copies-harder "$pin_sha" HEAD |
	tr '\0' '\n' >"$tmp/diff" ||
	die "could not diff $pin_sha..HEAD"

added=0
while IFS= read -r status; do
	case $status in
	A | M | D | T) paths=1 ;;
	R[0-9]* | C[0-9]*) paths=2 ;;
	*) die "unparseable record from git diff: $status (a path with a newline is not supported)" ;;
	esac

	IFS= read -r p1 || die "git diff ended after $status without a path"

	case $status in
	A)
		if ! matches_allowlist "$p1"; then
			refuse "$p1 is a new path outside the fork's extension point" <<EOF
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
		refuse "$p1 is modified" <<EOF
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
		refuse "$p1 is deleted" <<EOF
Deleting a file upstream ships is a change to upstream like any other, and the
next release puts it back in the middle of a merge.

If the fork does not want the behaviour, leave the file alone and stop calling
it from the extension point.
EOF
		;;
	T)
		refuse "$p1 changed type" <<EOF
git reports that the path changed between a regular file, a symlink and a
submodule. That is an upstream file rewritten in place, whatever the content
looks like.

Keep it as upstream has it; the fork's own files go in the extension point.
EOF
		;;
	R*)
		IFS= read -r p2 || die "git diff ended after $status without its second path"
		refuse "$p1 -> $p2 is a rename" <<EOF
Upstream code cannot leave the boundary by being moved, and the path it lands on
is not a new file: both ends of a rename are measured.

Keep the upstream file where upstream keeps it, and write the file the fork
needs as its own code rather than as upstream's under a new name.
EOF
		;;
	C*)
		IFS= read -r p2 || die "git diff ended after $status without its second path"
		refuse "$p2 is a copy of $p1" <<EOF
A copy of an upstream module is that module edited under a new name, and it
breaks the same way: the next upstream release changes $p1 and the copy keeps
the old behaviour silently, out of sight of any diff.

The extension point is code written for the panel, not a fork of upstream's.
EOF
		;;
	esac
done <"$tmp/diff"

printf 'fork-gate: inside the boundary — upstream %s (%.12s) .. HEAD (%.12s): %s new path(s), all in the extension point\n' \
	"$pin_tag" "$pin_sha" "$head" "$added"
exit 0
