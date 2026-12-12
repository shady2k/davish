#!/usr/bin/env sh
#
# The davish fork's boundary against upstream.
#
# The fork carries an embedded Server Panel that upstream does not have. To stay
# mergeable it may only extend the product in one place, and this script is the
# thing that says whether a tree does. It compares the tree it is run in against
# the pinned upstream release in .github/fork-upstream.txt:
#
#     git diff --name-status -C -M <pinned-sha> HEAD
#
# Every path that comes back must match one glob in fork-allowlist.txt, or have
# its exact content in fork-baseline.txt. Anything else is a boundary violation,
# and the run fails with the fix, not just the complaint. A rename or a copy
# names both of its paths, so an upstream file cannot leave the boundary by
# being moved and upstream code cannot enter it by being copied in; a deletion
# is checked like any other change.
#
# With --trusted-base <ref> (CI passes origin/main) the rules are read from that
# ref, not from the tree being checked: the script re-executes the trusted copy,
# the tree's script, allowlist and pin must be byte-identical to the trusted
# ones, and fork-baseline.txt may only drop lines for files that returned to
# upstream — it cannot add a path or edit a line. A branch therefore cannot
# weaken, empty or widen the check it has to pass.
#
# Usage:
#   scripts/fork-gate.sh                    check HEAD against the pin
#   scripts/fork-gate.sh --report           print the classification, exit 0
#   scripts/fork-gate.sh --trusted-base R   take the rules from git ref R
#   scripts/fork-gate.sh --write-baseline   rewrite fork-baseline.txt from HEAD
#
# Exit codes: 0 the tree is inside the boundary, 1 a violation, 2 bad usage.
#
# POSIX sh on purpose: the fork is developed on macOS, whose /bin/sh is bash 3.2
# and whose /bin/bash is no newer, so nothing here may need bash 4.

set -eu

script_dir=$(cd -- "$(dirname -- "$0")" && pwd)
root=$(git rev-parse --show-toplevel 2>/dev/null || true)
allowlist=""
baseline=""
baseline_base=""
upstream_file=""
trusted_base=""
write_baseline=0
report=0
may_fetch=1

die() {
	printf 'fork-gate: %s\n' "$*" >&2
	exit 2
}

usage() {
	sed -n '3,45p' "$0" | sed 's/^# \{0,1\}//'
}

while [ $# -gt 0 ]; do
	case $1 in
	--root)
		[ $# -ge 2 ] || die "--root needs a directory"
		root=$2
		shift 2
		continue
		;;
	--allowlist)
		[ $# -ge 2 ] || die "--allowlist needs a file"
		allowlist=$2
		shift 2
		continue
		;;
	--baseline)
		[ $# -ge 2 ] || die "--baseline needs a file"
		baseline=$2
		shift 2
		continue
		;;
	--baseline-base)
		[ $# -ge 2 ] || die "--baseline-base needs a file"
		baseline_base=$2
		shift 2
		continue
		;;
	--upstream)
		[ $# -ge 2 ] || die "--upstream needs a file"
		upstream_file=$2
		shift 2
		continue
		;;
	--trusted-base)
		[ $# -ge 2 ] || die "--trusted-base needs a git ref"
		trusted_base=$2
		shift 2
		continue
		;;
	--write-baseline) write_baseline=1 ;;
	--report) report=1 ;;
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

[ -n "$root" ] || die "not in a git repository; run this from the fork's checkout"
root=$(cd -- "$root" && pwd)
command -v git >/dev/null || die "git is not on PATH"

git_at() { git -C "$root" "$@"; }

tab=$(printf '\t')

tmp=$(mktemp -d "${TMPDIR:-/tmp}/fork-gate.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

# The gate's own files. Under --trusted-base they must be the trusted ones: a
# pull request may not weaken the check it has to pass, and emptying the script
# is the crudest way to weaken it.
gate_files="scripts/fork-gate.sh fork-allowlist.txt .github/fork-upstream.txt"

trusted_active=0
if [ -n "$trusted_base" ]; then
	if [ "$write_baseline" = 1 ]; then
		die "--write-baseline regenerates the list on main; run it there without --trusted-base"
	fi
	if ! git_at rev-parse --verify --quiet "$trusted_base" >/dev/null; then
		git_at fetch --no-tags --depth=1 origin "+refs/heads/main:refs/remotes/origin/main" >/dev/null 2>&1 || true
	fi
	if ! git_at rev-parse --verify --quiet "$trusted_base" >/dev/null; then
		die "the trusted base $trusted_base is not in this repository"
	fi
	mkdir -p "$tmp/trusted"
	trusted_ok=1
	for f in $gate_files; do
		git_at show "$trusted_base:$f" >"$tmp/trusted/$(basename "$f")" 2>/dev/null || trusted_ok=0
	done
	if [ "$trusted_ok" = 1 ]; then
		trusted_active=1
		allowlist=$tmp/trusted/fork-allowlist.txt
		upstream_file=$tmp/trusted/fork-upstream.txt
		if git_at show "$trusted_base:fork-baseline.txt" >"$tmp/trusted/fork-baseline.txt" 2>/dev/null; then
			baseline_base=$tmp/trusted/fork-baseline.txt
		fi
		if [ "${FORK_GATE_TRUSTED:-0}" != 1 ]; then
			# Run the trusted logic, not the tree's. The copy lives in the git
			# directory, outside the working tree a pull request can change.
			common=$(git_at rev-parse --git-common-dir)
			case $common in /*) ;; *) common=$root/$common ;; esac
			trusted_copy=$common/fork-gate-trusted.sh
			cp "$tmp/trusted/fork-gate.sh" "$trusted_copy"
			chmod +x "$trusted_copy"
			rm -rf "$tmp"
			set -- --root "$root" --trusted-base "$trusted_base"
			if [ "$report" = 1 ]; then set -- "$@" --report; fi
			if [ "$may_fetch" = 0 ]; then set -- "$@" --no-fetch; fi
			FORK_GATE_TRUSTED=1 exec sh "$trusted_copy" "$@"
		fi
	else
		printf 'fork-gate: %s does not carry the gate yet; checking with this tree\x27s own rules\n' "$trusted_base"
	fi
fi

allowlist=${allowlist:-$root/fork-allowlist.txt}
baseline=${baseline:-$root/fork-baseline.txt}
upstream_file=${upstream_file:-$root/.github/fork-upstream.txt}

[ -f "$allowlist" ] || die "the allowlist is missing: $allowlist"
[ -f "$upstream_file" ] || die "the upstream pin is missing: $upstream_file"

# The pin: a URL to fetch from, the release tag for the message, and the commit
# that is actually measured. The commit is what matters — a tag can move.
url=""
tag=""
sha=""
while IFS= read -r line; do
	case $line in
	url\ *) url=${line#url } ;;
	tag\ *) tag=${line#tag } ;;
	sha\ *) sha=${line#sha } ;;
	esac
done <"$upstream_file"
[ -n "$url" ] || die "$upstream_file has no 'url' line"
[ -n "$tag" ] || die "$upstream_file has no 'tag' line"
[ -n "$sha" ] || die "$upstream_file has no 'sha' line"

if ! git_at cat-file -e "${sha}^{commit}" 2>/dev/null; then
	[ "$may_fetch" = 1 ] || die "upstream commit $sha is not in this repository and --no-fetch was given"
	printf 'fork-gate: fetching upstream %s (%s) from %s\n' "$tag" "$sha" "$url"
	if ! git_at fetch --no-tags --depth=1 "$url" "refs/tags/$tag" >/dev/null 2>&1; then
		die "could not fetch $tag from $url; the boundary is measured against upstream, so this fails closed"
	fi
	actual=$(git_at rev-parse 'FETCH_HEAD^{commit}')
	if [ "$actual" != "$sha" ]; then
		die "upstream $tag now peels to $actual, but the fork pins $sha. A moved tag is not a new release: verify the release, then update .github/fork-upstream.txt in its own commit."
	fi
fi

# The trusted copy is the trusted one; the tree's copies must match it.
: >"$tmp/violations"
gate_changed=0
if [ "$trusted_active" = 1 ]; then
	for f in $gate_files; do
		want=$(git_at rev-parse --verify --quiet "$trusted_base:$f" 2>/dev/null || true)
		have=$(git_at rev-parse --verify --quiet "HEAD:$f" 2>/dev/null || true)
		if [ "$want" != "$have" ]; then
			printf 'gate:%s\n' "$f" >>"$tmp/violations"
			gate_changed=$((gate_changed + 1))
		fi
	done
fi

# The content a path has at HEAD: a blob sha, or "-" for a path HEAD deletes.
blob_at_head() {
	blob=$(git_at rev-parse --verify --quiet "HEAD:$1" 2>/dev/null || true)
	[ -n "$blob" ] || blob=-
	printf '%s' "$blob"
}

matches_allowlist() {
	while IFS= read -r glob; do
		case $glob in '' | '#'*) continue ;; esac
		# Unquoted on purpose: this is a glob match, and `*` also covers `/`.
		case $1 in $glob) return 0 ;; esac
	done <"$allowlist"
	return 1
}

# Frozen content, per path. With a trusted base the frozen set is the trusted
# one: the tree may drop a line whose file returned to upstream, and may add or
# edit nothing.
frozen_source=$baseline
if [ -n "$baseline_base" ]; then frozen_source=$baseline_base; fi
frozen_of() {
	[ -f "$frozen_source" ] || return 0
	awk -F '\t' -v path="$1" '$0 !~ /^#/ && $2 == path { print $1; exit }' "$frozen_source"
}

# The status form, not the name-only form: a rename or a copy names two paths,
# and both are checked.
git_at diff --name-status -C -M "$sha" HEAD >"$tmp/status"
: >"$tmp/entries"
: >"$tmp/changed"
while IFS="$tab" read -r kind p1 p2; do
	[ -n "${kind:-}" ] || continue
	case $kind in
	R* | C*)
		[ -n "${p2:-}" ] || die "git reported $kind without a destination path"
		printf '%s-src\t%s\n' "$kind" "$p1" >>"$tmp/entries"
		printf '%s-dst\t%s\n' "$kind" "$p2" >>"$tmp/entries"
		printf '%s\n%s\n' "$p1" "$p2" >>"$tmp/changed"
		;;
	*)
		printf '%s\t%s\n' "$kind" "$p1" >>"$tmp/entries"
		printf '%s\n' "$p1" >>"$tmp/changed"
		;;
	esac
done <"$tmp/status"
sort -u "$tmp/changed" -o "$tmp/changed"
total=$(wc -l <"$tmp/changed" | tr -d ' ')

: >"$tmp/allowed"
: >"$tmp/legacy"
: >"$tmp/frozen-order"
if [ -f "$baseline" ]; then
	while IFS= read -r line; do
		case $line in '' | '#'*) continue ;; esac
		case $line in
		*"$tab"*) ;;
		*) die "$baseline: a line has no tab between the frozen content and the path: $line" ;;
		esac
		printf '%s\n' "${line#*"$tab"}" >>"$tmp/frozen-order"
	done <"$baseline"
fi

while IFS="$tab" read -r kind path; do
	[ -n "${path:-}" ] || continue
	case $kind in
	*-src) move=src ;;
	*-dst) move=dst ;;
	D) move=deleted ;;
	*) move=none ;;
	esac
	if matches_allowlist "$path"; then
		printf '%s\n' "$path" >>"$tmp/allowed"
		continue
	fi
	recorded=$(frozen_of "$path")
	if [ -n "$recorded" ]; then
		blob=$(blob_at_head "$path")
		if [ "$blob" = "$recorded" ]; then
			printf '%s\n' "$path" >>"$tmp/legacy"
		else
			printf 'frozen:%s\t%s\n' "$path" "$move" >>"$tmp/violations"
		fi
		continue
	fi
	printf 'outside:%s\t%s\n' "$path" "$move" >>"$tmp/violations"
done <"$tmp/entries"

# The tree's baseline may only shrink, and only where the file returned to
# upstream. A line is frozen whole: its path and the content it names.
grew=0
dropped=0
stale=0
if [ -f "$baseline" ] && [ -n "$baseline_base" ] && [ -f "$baseline_base" ]; then
	while IFS= read -r line; do
		case $line in '' | '#'*) continue ;; esac
		path=${line#*"$tab"}
		if grep -q -x -F -e "$line" "$baseline_base"; then
			continue
		fi
		printf 'grew:%s\n' "$path" >>"$tmp/violations"
		grew=$((grew + 1))
	done <"$baseline"
	while IFS= read -r line; do
		case $line in '' | '#'*) continue ;; esac
		path=${line#*"$tab"}
		if grep -q -x -F -e "$line" "$baseline"; then continue; fi
		grep -q -x -F -e "$path" "$tmp/changed" || continue
		printf 'dropped:%s\n' "$path" >>"$tmp/violations"
		dropped=$((dropped + 1))
	done <"$baseline_base"
fi
if [ -f "$baseline" ]; then
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		if grep -q -x -F -e "$path" "$tmp/changed"; then continue; fi
		# An entry the trusted base does not carry is reported as growth above,
		# not as a spent line.
		if [ -f "$baseline_base" ] && ! grep -q -x -F -e "$path" "$baseline_base"; then
			continue
		fi
		printf 'stale:%s\n' "$path" >>"$tmp/violations"
		stale=$((stale + 1))
	done <"$tmp/frozen-order"
fi

if [ "$write_baseline" = 1 ]; then
	out="$tmp/baseline"
	{
		printf '# The fork'"'"'s drift against upstream %s, frozen.\n' "$tag"
		printf '#\n'
		printf '# Every line is <blob sha at HEAD><TAB><path> for a path that differs from\n'
		printf '# upstream %s and is not part of the extension point. These are upstream\n' "$tag"
		printf '# modules the panel'"'"'s transport work rewired before this gate existed.\n'
		printf '# A line is frozen whole: a path cannot be added and its content cannot be\n'
		printf '# edited. Only removing a line is possible, and only when the file has\n'
		printf '# returned to its upstream content. Regenerate\n'
		printf '# with scripts/fork-gate.sh --write-baseline on main; the commit says why.\n'
		while IFS= read -r path; do
			[ -n "$path" ] || continue
			if matches_allowlist "$path"; then continue; fi
			printf '%s\t%s\n' "$(blob_at_head "$path")" "$path"
		done <"$tmp/changed"
	} >"$out"
	cp "$out" "$baseline"
	printf 'fork-gate: wrote %s\n' "$baseline"
	exit 0
fi

allowed_count=$(wc -l <"$tmp/allowed" | tr -d ' ')
legacy_count=$(wc -l <"$tmp/legacy" | tr -d ' ')
outside=$(grep -c '^outside:' "$tmp/violations" 2>/dev/null || true)
frozen=$(grep -c '^frozen:' "$tmp/violations" 2>/dev/null || true)
outside=${outside:-0}
frozen=${frozen:-0}
violations=$((outside + frozen + gate_changed))

summary() {
	printf 'fork-gate: upstream %s (%.12s) .. HEAD: %s path(s) differ\n' "$tag" "$sha" "$total"
	printf '  %s in the extension point, %s frozen legacy, %s boundary violation(s)\n' \
		"$allowed_count" "$legacy_count" "$violations"
}

if [ "$report" = 1 ]; then
	summary
	printf '\nOutside the boundary:\n'
	sed -n 's/^outside://p' "$tmp/violations" | cut -f1
	printf '\nFrozen legacy paths:\n'
	cat "$tmp/frozen-order"
	printf '\nViolations against the trusted rules:\n'
	sed -n 's/^gate:/gate file changed: /p;s/^frozen:/frozen content changed: /p' \
		"$tmp/violations" | cut -f1
	sed -n 's/^grew:/baseline line not in the trusted list: /p;s/^dropped:/baseline line removed while the file still differs: /p;s/^stale:/spent baseline line: /p' \
		"$tmp/violations"
	exit 0
fi

fail=0
if [ "$gate_changed" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s gate file(s) that differ from the trusted base\n\n' "$gate_changed"
	sed -n 's/^gate://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    The gate is defined on origin/main, and a branch may not edit the check it\n'
		printf '    has to pass. Land the change on main first (the file is under CODEOWNERS),\n'
		printf '    then rebase this branch: the trusted copy is what runs.\n\n'
	done
fi

if [ "$outside" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s path(s) outside the fork boundary\n\n' "$outside"
	sed -n 's/^outside://p' "$tmp/violations" | while IFS="$tab" read -r path move; do
		printf '  %s\n' "$path"
		printf '    This is not part of the panel'"'"'s extension point.\n'
		case ${move:-none} in
		deleted)
			if git_at cat-file -e "$sha:$path" 2>/dev/null; then
				printf '    It deletes a file upstream has: removing it is a change to an upstream\n'
				printf '    module like any other, and the path is checked for that reason.\n'
			fi
			;;
		src)
			printf '    It is the source of a rename or a copy: upstream code cannot leave the\n'
			printf '    boundary by moving the file, so the path being moved is checked too.\n'
			;;
		dst)
			printf '    It is the destination of a rename or a copy; the path it came from is\n'
			printf '    checked as well.\n'
			;;
		esac
		printf '    The fork stays mergeable with upstream only while its product code lives in\n'
		printf '    internal/conn and internal/panel. Move the behaviour there — extend the\n'
		printf '    transport with the operation, or bind the applet to it — rather than editing\n'
		printf '    an upstream module, which every upstream release will fight. If the pilot\n'
		printf '    really needs this path, that is a scope decision: fork-allowlist.txt is under\n'
		printf '    CODEOWNERS and the change lands on main, not in this branch.\n\n'
	done
fi

if [ "$frozen" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s frozen legacy path(s) whose content changed\n\n' "$frozen"
	sed -n 's/^frozen://p' "$tmp/violations" | while IFS="$tab" read -r path move; do
		printf '  %s\n' "$path"
		case ${move:-none} in
		src)
			printf '    It is the source of a rename or a copy, so the file is gone or rewritten\n'
			printf '    where upstream keeps it; both paths are checked.\n'
			;;
		deleted)
			printf '    It deletes a file the fork had already changed: the file is gone, and the\n'
			printf '    behaviour has to move, not disappear.\n'
			;;
		esac
		printf '    It was frozen at a content that predates this gate, and it must not grow:\n'
		printf '    move the behaviour into internal/conn (a transport capability) or\n'
		printf '    internal/panel (an applet binding), let the file return to its upstream\n'
		printf '    content, and drop its baseline line in the same commit.\n\n'
	done
fi

if [ "$grew" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s baseline line(s) the trusted base does not carry\n\n' "$grew"
	sed -n 's/^grew://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    fork-baseline.txt records drift, it does not create it, and a line is frozen\n'
		printf '    whole: a path cannot be added to it and a line'"'"'s content cannot be edited.\n'
		printf '    Unfreezing a file means moving its behaviour into the extension point and\n'
		printf '    letting the file return to upstream — not rewriting the record.\n\n'
	done
fi

if [ "$dropped" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s baseline line(s) removed while the file still differs\n\n' "$dropped"
	sed -n 's/^dropped://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    A line may be dropped only when its file is back to the upstream content;\n'
		printf '    until then it is what keeps the frozen file frozen.\n\n'
	done
fi

if [ "$stale" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s spent baseline line(s)\n\n' "$stale"
	sed -n 's/^stale://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    It no longer differs from upstream %s. Drop its line: the list only shrinks.\n\n' "$tag"
	done
fi

if [ "$fail" = 1 ]; then
	summary
	printf '\nSee docs/fork-boundary.md. The same check runs before a push\n'
	printf '(`make hooks`) and in CI, where the script, the allowlist and the pin come\n'
	printf 'from origin/main.\n'
	exit 1
fi

summary
exit 0
