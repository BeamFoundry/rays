#!/usr/bin/env bash
set -euo pipefail

MODE="${1:-}"
if [[ "$MODE" != "prerelease" && "$MODE" != "release" ]]; then
	echo "Usage: $0 <prerelease|release>" >&2
	exit 2
fi

REMOTE="${REMOTE:-origin}"
MAIN_BRANCH="${MAIN_BRANCH:-main}"
NEXT_BRANCH="${NEXT_BRANCH:-next}"
RELEASE_NO_FETCH="${RELEASE_NO_FETCH:-0}"
SKIP_VULNCHECK="${SKIP_VULNCHECK:-0}"
MAKE_BIN="${MAKE_BIN:-make}"
GO_BIN="${GO:-go}"

# Enforce a single standalone module graph across every preflight gate
# (ignoring any ambient go.work workspace file).
export GOWORK=off

TMP_DIR="$(mktemp -d)"
trap 'rm -rf -- "$TMP_DIR"' EXIT

step() {
	printf '\n==> %s\n' "$1"
}

warn() {
	printf 'WARNING: %s\n' "$1" >&2
}

fail() {
	printf 'ERROR: %s\n' "$1" >&2
	exit 1
}

require_clean_worktree() {
	local message="$1"
	local status_out
	status_out="$(git status --porcelain)" || fail "Failed to inspect working tree via 'git status --porcelain'."
	if [[ -n "$status_out" ]]; then
		git status --short >&2 || true
		fail "$message"
	fi
}

# Print "<sha> <subject>" lines for commits in target..source that are not yet
# present in target (matching both git cherry patch-IDs and cherry-pick -x
# trailers), excluding commits whose subject matches ignore_regex.
find_unsynced_commits() {
	local target_ref="$1"
	local source_ref="$2"
	local ignore_regex="$3"

	local merge_base
	merge_base="$(git merge-base "$target_ref" "$source_ref")" || {
		echo "ERROR: Could not determine merge-base between '${target_ref}' and '${source_ref}'." >&2
		return 1
	}

	local log_out
	log_out="$(git log --format='%B' "${merge_base}..${target_ref}")" || {
		echo "ERROR: Could not inspect commit log '${merge_base}..${target_ref}'." >&2
		return 1
	}

	local picked_shas
	picked_shas="$(printf '%s\n' "$log_out" \
		| sed -n 's/.*(cherry picked from commit \([0-9a-f]\{7,40\}\)).*/\1/p')"

	local cherry_out
	cherry_out="$(git cherry -v "$target_ref" "$source_ref")" || {
		echo "ERROR: 'git cherry -v ${target_ref} ${source_ref}' failed." >&2
		return 1
	}

	local line sign sha subject is_picked psha
	while IFS= read -r line; do
		[[ -n "$line" ]] || continue
		sign="${line%% *}"
		line="${line#* }"
		sha="${line%% *}"
		subject="${line#* }"

		# Already present on target by patch-ID.
		if [[ "$sign" != "+" ]]; then
			continue
		fi

		# Skip release-please commits belonging to the source branch.
		if [[ -n "$ignore_regex" && "$subject" =~ $ignore_regex ]]; then
			continue
		fi

		# Skip commits explicitly synced via `git cherry-pick -x`.
		is_picked=0
		if [[ -n "$picked_shas" ]]; then
			while IFS= read -r psha; do
				[[ -n "$psha" ]] || continue
				if [[ "$sha" == "$psha"* ]]; then
					is_picked=1
					break
				fi
			done <<< "$picked_shas"
		fi
		if [[ "$is_picked" -eq 1 ]]; then
			continue
		fi

		printf '%s %s\n' "$sha" "$subject"
	done <<< "$cherry_out"
}

# Compare require versions in origin/main:go.mod vs HEAD:go.mod.
# Returns 0 if HEAD is at or ahead of main, 1 if regressions are found (printed
# to stdout), or 2 if go.mod cannot be inspected/parsed.
check_gomod_regressions() {
	local main_ref="$1"
	local main_mod="$TMP_DIR/main.go.mod"
	local head_mod="$TMP_DIR/head.go.mod"
	local main_printed="$TMP_DIR/main.printed"
	local head_printed="$TMP_DIR/head.printed"

	git show "${main_ref}:go.mod" > "$main_mod" || {
		echo "ERROR: Could not read '${main_ref}:go.mod'." >&2
		return 2
	}
	cp -- go.mod "$head_mod" || {
		echo "ERROR: Could not copy local go.mod." >&2
		return 2
	}

	GOWORK=off "$GO_BIN" mod edit -print "$main_mod" > "$main_printed" || {
		echo "ERROR: Could not parse '${main_ref}:go.mod' with '${GO_BIN} mod edit'." >&2
		return 2
	}
	GOWORK=off "$GO_BIN" mod edit -print "$head_mod" > "$head_printed" || {
		echo "ERROR: Could not parse local go.mod with '${GO_BIN} mod edit'." >&2
		return 2
	}

	local awk_rc=0
	awk '
		function parse_reqs(file, arr,    line, in_req, mod, ver) {
			in_req = 0
			while ((getline line < file) > 0) {
				sub(/\/\/.*$/, "", line)
				gsub(/^[[:space:]]+|[[:space:]]+$/, "", line)
				if (line == "") continue
				if (line ~ /^require[[:space:]]*\($/) {
					in_req = 1
					continue
				}
				if (in_req) {
					if (line == ")") {
						in_req = 0
						continue
					}
					split(line, f, /[[:space:]]+/)
					if (f[1] != "" && f[2] != "") arr[f[1]] = f[2]
					continue
				}
				if (line ~ /^require[[:space:]]+/) {
					sub(/^require[[:space:]]+/, "", line)
					split(line, f, /[[:space:]]+/)
					if (f[1] != "" && f[2] != "") arr[f[1]] = f[2]
				}
			}
			close(file)
		}
		function cmp_uint(x, y) {
			sub(/^0+/, "", x); if (x == "") x = "0"
			sub(/^0+/, "", y); if (y == "") y = "0"
			if (length(x) != length(y)) return (length(x) > length(y)) ? 1 : -1
			if (("" x) == ("" y)) return 0
			return (("" x) > ("" y)) ? 1 : -1
		}
		function cmp_semver(a, b,    c, ap, bp, am, bm, ap_parts, bp_parts, an, bn, limit, ai, bi, anum, bnum, i) {
			sub(/\+.*$/, "", a); sub(/\+.*$/, "", b)
			sub(/^v/, "", a);    sub(/^v/, "", b)
			ap = ""; bp = ""
			if (index(a, "-") > 0) {
				ap = substr(a, index(a, "-") + 1)
				a = substr(a, 1, index(a, "-") - 1)
			}
			if (index(b, "-") > 0) {
				bp = substr(b, index(b, "-") + 1)
				b = substr(b, 1, index(b, "-") - 1)
			}
			split(a, am, "."); split(b, bm, ".")
			for (i = 1; i <= 3; i++) {
				c = cmp_uint(am[i], bm[i])
				if (c != 0) return c
			}
			if (ap == "" && bp == "") return 0
			if (ap == "") return 1
			if (bp == "") return -1
			if (("" ap) == ("" bp)) return 0

			# SemVer 2.0.0 §11.4: compare dot-separated prerelease identifiers.
			an = split(ap, ap_parts, ".")
			bn = split(bp, bp_parts, ".")
			limit = (an < bn) ? an : bn
			for (i = 1; i <= limit; i++) {
				ai = ap_parts[i]; bi = bp_parts[i]
				if (("" ai) == ("" bi)) continue
				anum = (ai ~ /^[0-9]+$/)
				bnum = (bi ~ /^[0-9]+$/)
				if (anum && bnum) {
					c = cmp_uint(ai, bi)
					if (c != 0) return c
					continue
				}
				if (anum && !bnum) return -1
				if (!anum && bnum) return 1
				return (("" ai) > ("" bi)) ? 1 : -1
			}
			if (an != bn) return (an > bn) ? 1 : -1
			return 0
		}
		BEGIN {
			parse_reqs(ARGV[1], main_req)
			parse_reqs(ARGV[2], head_req)
			regressions = 0
			for (mod in main_req) {
				if ((mod in head_req) && cmp_semver(main_req[mod], head_req[mod]) > 0) {
					printf "  %s: next has %s, %s has %s\n", mod, head_req[mod], ARGV[3], main_req[mod]
					regressions++
				}
			}
			exit (regressions > 0 ? 1 : 0)
		}
	' "$main_printed" "$head_printed" "$main_ref" || awk_rc=$?
	return "$awk_rc"
}

print_commits_since_last_tag() {
	local last_tag
	last_tag="$(git describe --tags --abbrev=0 2>/dev/null || true)"
	if [[ -z "$last_tag" ]]; then
		echo "No previous tag found reachable from HEAD."
		return
	fi
	local count
	count="$(git rev-list --count "${last_tag}..HEAD")"
	echo "Commits since ${last_tag} (${count}):"
	if [[ "$count" -eq 0 ]]; then
		echo "  (none)"
	else
		git log --oneline "${last_tag}..HEAD" | sed 's/^/  /'
	fi
}

# 1. Fetch remote refs unless explicitly skipped.
MAIN_REF="${REMOTE}/${MAIN_BRANCH}"
NEXT_REF="${REMOTE}/${NEXT_BRANCH}"
MAIN_REFSPEC="+refs/heads/${MAIN_BRANCH}:refs/remotes/${REMOTE}/${MAIN_BRANCH}"
NEXT_REFSPEC="+refs/heads/${NEXT_BRANCH}:refs/remotes/${REMOTE}/${NEXT_BRANCH}"

if [[ "$RELEASE_NO_FETCH" != "1" ]]; then
	if [[ "$MODE" == "prerelease" ]]; then
		step "Fetching ${MAIN_REF}, ${NEXT_REF}, and tags"
		git fetch "$REMOTE" "$MAIN_REFSPEC" "$NEXT_REFSPEC" --tags
	else
		step "Fetching ${MAIN_REF} and tags (plus best-effort ${NEXT_REF})"
		git fetch "$REMOTE" "$MAIN_REFSPEC" --tags
		if ! git fetch "$REMOTE" "$NEXT_REFSPEC" 2>/dev/null; then
			warn "Could not fetch '${NEXT_REF}'; cross-branch audit may be skipped or stale."
		fi
	fi
else
	warn "RELEASE_NO_FETCH=1 — comparing against cached local remote-tracking refs only (live remote tips will not be verified)."
fi

git rev-parse --verify --quiet "$MAIN_REF" >/dev/null || fail "Remote ref '${MAIN_REF}' not found."
if [[ "$MODE" == "prerelease" ]]; then
	git rev-parse --verify --quiet "$NEXT_REF" >/dev/null || fail "Remote ref '${NEXT_REF}' not found."
fi

# 2. Verify branch, clean working tree, and sync with remote.
EXPECTED_BRANCH="$NEXT_BRANCH"
EXPECTED_REF="$NEXT_REF"
if [[ "$MODE" == "release" ]]; then
	EXPECTED_BRANCH="$MAIN_BRANCH"
	EXPECTED_REF="$MAIN_REF"
fi

step "Verifying Git state for ${MODE} (expected branch: ${EXPECTED_BRANCH})"

CURRENT_BRANCH="$(git symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
if [[ "$CURRENT_BRANCH" != "$EXPECTED_BRANCH" ]]; then
	fail "Must be on branch '${EXPECTED_BRANCH}' for 'make ${MODE}' (current: '${CURRENT_BRANCH:-DETACHED}')."
fi

require_clean_worktree "Working tree is not clean. Commit or stash changes before running 'make ${MODE}'."

LOCAL_SHA="$(git rev-parse HEAD)"
REMOTE_SHA="$(git rev-parse "$EXPECTED_REF")"
MAIN_START_SHA="$(git rev-parse "$MAIN_REF")"
if [[ "$LOCAL_SHA" != "$REMOTE_SHA" ]]; then
	fail "Local '${EXPECTED_BRANCH}' (${LOCAL_SHA:0:7}) does not match '${EXPECTED_REF}' (${REMOTE_SHA:0:7}). Pull or push first."
fi
echo "Branch '${EXPECTED_BRANCH}' is clean and matches '${EXPECTED_REF}' (${LOCAL_SHA:0:7})."

# 3. For prerelease on next, require full history and all main maintenance commits & go.mod updates synced.
if [[ "$MODE" == "prerelease" ]]; then
	is_shallow="$(git rev-parse --is-shallow-repository)" || fail "Could not determine whether repository is shallow."
	if [[ "$is_shallow" == "true" ]]; then
		fail "Repository is shallow; run 'git fetch --unshallow' before 'make prerelease'."
	fi

	step "Checking for unsynced commits on ${MAIN_REF} missing from ${NEXT_BRANCH}"
	unsynced="$(find_unsynced_commits HEAD "$MAIN_REF" '^chore\(main\): release ')"
	if [[ -n "$unsynced" ]]; then
		echo "Found commits on ${MAIN_REF} not yet cherry-picked onto ${NEXT_BRANCH}:" >&2
		echo "$unsynced" | sed 's/^/  /' >&2
		shas="$(echo "$unsynced" | awk '{ printf "%s ", substr($1, 1, 7) }' | sed 's/ $//')"
		echo "" >&2
		echo "Sync them with:" >&2
		echo "  git cherry-pick -x ${shas}" >&2
		exit 1
	fi
	echo "All non-release commits from ${MAIN_REF} are present on ${NEXT_BRANCH}."

	step "Checking go.mod versions against ${MAIN_REF}"
	reg_status=0
	regressions="$(check_gomod_regressions "$MAIN_REF")" || reg_status=$?
	if [[ "$reg_status" -eq 1 ]]; then
		echo "Dependencies on ${MAIN_REF} are newer than on ${NEXT_BRANCH}:" >&2
		echo "$regressions" >&2
		fail "Sync go.mod updates from ${MAIN_REF} before cutting a prerelease."
	elif [[ "$reg_status" -ne 0 ]]; then
		fail "Could not compare go.mod against ${MAIN_REF}."
	fi
	echo "go.mod is at or ahead of ${MAIN_REF}."
fi

# 4. Run quality, cross-OS/no-CGO build, and vulnerability gates.
step "Running read-only quality gates (make check)"
"$MAKE_BIN" --no-print-directory check

step "Running cross-OS, no-CGO, and benchmark compile checks (make build-check)"
"$MAKE_BIN" --no-print-directory build-check

if [[ "$SKIP_VULNCHECK" == "1" ]]; then
	step "Skipping vulnerability scan (SKIP_VULNCHECK=1)"
	warn "govulncheck was skipped via SKIP_VULNCHECK=1."
else
	step "Running vulnerability scan (make vulncheck)"
	"$MAKE_BIN" --no-print-directory vulncheck
fi

# 5. Informative release summary (non-blocking).
step "Checking for available direct go.mod updates (informative)"
if outdated="$("$MAKE_BIN" --no-print-directory deps-outdated)"; then
	if [[ -n "$outdated" ]]; then
		echo "$outdated" | sed 's/^/  /'
		if [[ "$MODE" == "prerelease" ]]; then
			echo "Note: Land dependency updates on '${MAIN_BRANCH}' first (e.g., via Dependabot/PR), then 'git cherry-pick -x' onto '${NEXT_BRANCH}'."
		else
			echo "Note: Consider updating dependencies on '${MAIN_BRANCH}' before cutting the release."
		fi
	else
		echo "All direct dependencies are up to date."
	fi
else
	warn "Could not query upstream go.mod updates."
fi

if [[ "$MODE" == "release" ]]; then
	step "Dual-branch sync audit (${MAIN_REF} <-> ${NEXT_REF}, informative)"
	if ! git rev-parse --verify --quiet "$NEXT_REF" >/dev/null; then
		warn "Remote ref '${NEXT_REF}' not found locally; skipping cross-branch sync audit."
	else
		is_shallow="$(git rev-parse --is-shallow-repository 2>/dev/null || true)"
		if [[ "$is_shallow" == "true" ]]; then
			warn "Repository is shallow; cross-branch sync audit may omit older commits."
		fi

		if main_only="$(find_unsynced_commits "$NEXT_REF" "$MAIN_REF" '^chore\(main\): release ')"; then
			if [[ -n "$main_only" ]]; then
				warn "Commits on ${MAIN_REF} not yet cherry-picked onto ${NEXT_REF}:"
				echo "$main_only" | sed 's/^/  /' >&2
			else
				echo "No unsynced ${MAIN_BRANCH} commits missing from ${NEXT_BRANCH}."
			fi
		else
			warn "Could not audit commits on ${MAIN_REF} missing from ${NEXT_REF} (e.g., shallow history)."
		fi

		if next_only="$(find_unsynced_commits "$MAIN_REF" "$NEXT_REF" '^chore\(next\): release ')"; then
			if [[ -n "$next_only" ]]; then
				echo "Commits on ${NEXT_REF} ahead of ${MAIN_REF} (pending promotion):"
				echo "$next_only" | sed 's/^/  /'
			else
				echo "No unpromoted commits on ${NEXT_REF}."
			fi
		else
			warn "Could not audit commits on ${NEXT_REF} ahead of ${MAIN_REF} (e.g., shallow history)."
		fi
	fi
fi

step "Re-verifying Git state after gates"
FINAL_SHA="$(git rev-parse HEAD)"
if [[ "$FINAL_SHA" != "$LOCAL_SHA" ]]; then
	fail "HEAD changed during preflight (started at ${LOCAL_SHA:0:7}, now ${FINAL_SHA:0:7})."
fi
require_clean_worktree "Working tree became dirty during preflight."
if [[ "$RELEASE_NO_FETCH" != "1" ]]; then
	REMOTE_LATEST_SHA="$(git ls-remote --exit-code "$REMOTE" "refs/heads/${EXPECTED_BRANCH}" | awk '{ print $1 }')" || \
		fail "Could not re-verify remote ref '${EXPECTED_REF}'."
	if [[ "$REMOTE_LATEST_SHA" != "$LOCAL_SHA" ]]; then
		fail "Remote '${EXPECTED_REF}' advanced during preflight (tested ${LOCAL_SHA:0:7}, remote is now ${REMOTE_LATEST_SHA:0:7})."
	fi
	if [[ "$MODE" == "prerelease" ]]; then
		MAIN_LATEST_SHA="$(git ls-remote --exit-code "$REMOTE" "refs/heads/${MAIN_BRANCH}" | awk '{ print $1 }')" || \
			fail "Could not re-verify remote ref '${MAIN_REF}'."
		if [[ "$MAIN_LATEST_SHA" != "$MAIN_START_SHA" ]]; then
			fail "Remote '${MAIN_REF}' advanced during preflight (checked against ${MAIN_START_SHA:0:7}, remote is now ${MAIN_LATEST_SHA:0:7})."
		fi
	fi
fi

step "Release summary"
print_commits_since_last_tag
if [[ "$RELEASE_NO_FETCH" == "1" ]]; then
	printf '\nPreflight (%s) PASSED (CACHED REFS ONLY - RELEASE_NO_FETCH=1; remote tips not verified) for %s @ %s (%s).\n' \
		"$MODE" "$EXPECTED_BRANCH" "${LOCAL_SHA:0:7}" "$LOCAL_SHA"
else
	printf '\nPreflight (%s) PASSED (live remote verified) for %s @ %s (%s).\n' \
		"$MODE" "$EXPECTED_BRANCH" "${LOCAL_SHA:0:7}" "$LOCAL_SHA"
fi
