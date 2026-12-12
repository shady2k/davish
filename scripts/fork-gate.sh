#!/usr/bin/env sh
#
# The davish fork's boundary against upstream.
#
# The fork carries an embedded Server Panel that upstream does not have. To stay
# mergeable it may only extend the product in one place, and this script is the
# thing that says whether a tree does. It compares the tree it is run in against
# the pinned upstream release in .github/fork-upstream.txt:
#
#     git diff --name-status <pinned-sha> HEAD
#
# Every path that comes back must match one glob in fork-allowlist.txt, or be an
# entry in fork-baseline.txt. Anything else is a boundary violation, and the run
# fails with the fix, not just the complaint.
#
# fork-baseline.txt holds the drift that predates the gate: upstream modules the
# fork's transport work rewired. Each line records the content that was frozen,
# so the file cannot quietly change again, and a line whose path no longer
# differs from upstream is refused as stale — the list only shrinks. With
# --trusted-base, the script, the allowlist and the pin come from that ref (CI
# passes origin/main), and the baseline may not grow past it.
#
# Usage:
#   scripts/fork-gate.sh                    check HEAD against the pin
#   scripts/fork-gate.sh --report           print the classification, exit 0
#   scripts/fork-gate.sh --trusted-base R   read the rules from git ref R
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
	awk 'NR > 2 && /^#!/ { exit } NR > 2 { sub(/^# ?/, ""); print }' "$0" | awk 'NR == 1 { next } /^$/{ if (seen) exit; next } { seen = 1; print }'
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

tmp=$(mktemp -d "${TMPDIR:-/tmp}/fork-gate.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

# The rules live in files. With --trusted-base they are materialised from that
# ref, so a tree being checked cannot weaken the check it has to pass.
materialise() {
	# materialise <ref> <path> <destination>
	git_at show "$1:$2" >"$3" 2>/dev/null
}

trusted_files=0
if [ -n "$trusted_base" ]; then
	git_at fetch --no-tags --depth=1 origin "+refs/heads/main:refs/remotes/origin/main" >/dev/null 2>&1 || true
	git_at rev-parse --verify --quiet "$trusted_base" >/dev/null ||
		die "the trusted base $trusted_base is not in this repository"
	mkdir -p "$tmp/trusted"
	if materialise "$trusted_base" scripts/fork-gate.sh "$tmp/trusted/fork-gate.sh" &&
		materialise "$trusted_base" fork-allowlist.txt "$tmp/trusted/fork-allowlist.txt" &&
		materialise "$trusted_base" .github/fork-upstream.txt "$tmp/trusted/fork-upstream.txt"; then
		trusted_files=1
		allowlist=$tmp/trusted/fork-allowlist.txt
		upstream_file=$tmp/trusted/fork-upstream.txt
		if materialise "$trusted_base" fork-baseline.txt "$tmp/trusted/fork-baseline.txt"; then
			baseline_base=$tmp/trusted/fork-baseline.txt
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

tab=$(printf '\t')

# The status form, not the name-only form: a rename or a copy names two paths,
# and both are checked. Upstream code may not leave the boundary by moving, and
# may not enter the extension point by being copied into it. A deletion is one
# path and is checked like any other.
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
: >"$tmp/violations"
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
	recorded=""
	if [ -f "$baseline" ]; then
		recorded=$(awk -F '\t' -v path="$path" '$0 !~ /^#/ && $2 == path { print $1; exit }' "$baseline")
	fi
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

stale_count=0
grew_count=0
if [ -f "$baseline" ]; then
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		grep -q -x -F -e "$path" "$tmp/changed" && continue
		if [ -f "$baseline_base" ] && ! grep -q -x -F -e "$path" "$baseline_base"; then
			printf 'grew:%s\n' "$path" >>"$tmp/violations"
			grew_count=$((grew_count + 1))
			continue
		fi
		printf 'stale:%s\n' "$path" >>"$tmp/violations"
		stale_count=$((stale_count + 1))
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
		printf '# The list only shrinks: a path that no longer differs from upstream is\n'
		printf '# refused as stale, and a frozen path whose content changed is refused\n'
		printf '# until its work moves into internal/conn or internal/panel. Regenerate\n'
		printf '# with scripts/fork-gate.sh --write-baseline; the commit that does it says\n'
		printf '# why.\n'
		while IFS= read -r path; do
			[ -n "$path" ] || continue
			matches_allowlist "$path" && continue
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
violations=$((outside + frozen))

summary() {
	printf 'fork-gate: upstream %s (%.12s) .. HEAD: %s path(s) differ\n' "$tag" "$sha" "$total"
	printf '  %s in the extension point, %s frozen legacy, %s outside the boundary\n' \
		"$allowed_count" "$legacy_count" "$violations"
}

if [ "$report" = 1 ]; then
	summary
	printf '\nOutside the boundary:\n'
	sed -n 's/^outside://p' "$tmp/violations" | cut -f1
	printf '\nFrozen legacy paths:\n'
	cat "$tmp/frozen-order"
	printf '\nStale or growing baseline entries:\n'
	sed -n 's/^stale://p;s/^grew://p' "$tmp/violations" | cut -f1
	exit 0
fi

fail=0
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
		printf '    CODEOWNERS and CI reads it from origin/main.\n\n'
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
		printf '    content, and delete its baseline line. A deliberate unfreeze updates the\n'
		printf '    line'"'"'s blob in the same commit, so the diff shows the decision.\n\n'
	done
fi

if [ "$stale_count" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s stale baseline entr(ies)\n\n' "$stale_count"
	sed -n 's/^stale://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    It no longer differs from upstream %s, so its line in fork-baseline.txt is\n' "$tag"
		printf '    spent. Delete it: the list only shrinks, and a leftover line would hide the\n'
		printf '    next change to that path.\n\n'
	done
fi

if [ "$grew_count" -gt 0 ]; then
	fail=1
	printf 'fork-gate: %s baseline entr(ies) that the trusted base does not carry\n\n' "$grew_count"
	sed -n 's/^grew://p' "$tmp/violations" | while IFS= read -r path; do
		printf '  %s\n' "$path"
		printf '    fork-baseline.txt records drift, it does not create it: a path is added to\n'
		printf '    it only by the commit on main that made the path drift in the first place.\n'
		printf '    Put the behaviour in the extension point instead.\n\n'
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
