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

# Enforce a standalone module graph across every preflight gate
# (ignoring any ambient go.work workspace file).
export GOWORK=off

TMP_DIR="$(mktemp -d)"
trap 'rm -rf -- "$TMP_DIR"' EXIT

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-lib.sh
source "${SCRIPT_DIR}/release-lib.sh"

print_commits_since_last_tag() {
	local last_tag
	last_tag="$(git describe --tags --abbrev=0 --match 'v[0-9]*' 2>/dev/null || true)"
	if [[ -z "$last_tag" ]]; then
		echo "No previous root release tag found reachable from HEAD."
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

discovered_mods_file="$TMP_DIR/gomod_files.nul"
discover_gomod_files "$LOCAL_SHA" > "$discovered_mods_file" || fail "Could not discover go.mod files at ${LOCAL_SHA:0:7}."
GO_MOD_FILES=()
while IFS= read -r -d '' mod_file; do
	GO_MOD_FILES+=("$mod_file")
done < "$discovered_mods_file"
if (( ${#GO_MOD_FILES[@]} == 0 )); then
	fail "No root or pkg/**/go.mod files found at ${LOCAL_SHA:0:7}."
fi

# 3. Mode-specific pre-gate checks:
#    - prerelease on next: require full history and all main maintenance commits & go.mod updates synced
#      against the single captured MAIN_START_SHA revision.
#    - release on main: reject development dependency versions and local replaces in root and pkg/**/go.mod
#      (unless explicitly exempted with exact `// x-release-please-version`).
if [[ "$MODE" == "prerelease" ]]; then
	is_shallow="$(git rev-parse --is-shallow-repository)" || fail "Could not determine whether repository is shallow."
	if [[ "$is_shallow" == "true" ]]; then
		fail "Repository is shallow; run 'git fetch --unshallow' before 'make prerelease'."
	fi

	step "Checking for unsynced commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) missing from ${NEXT_BRANCH}"
	unsynced="$(find_unsynced_commits "$LOCAL_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")"
	unsynced_merges="$(find_unsynced_merges "$LOCAL_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")"
	if [[ -n "$unsynced" || -n "$unsynced_merges" ]]; then
		if [[ -n "$unsynced" ]]; then
			echo "Found commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) not yet cherry-picked onto ${NEXT_BRANCH}:" >&2
			echo "$unsynced" | sed 's/^/  /' >&2
			shas="$(echo "$unsynced" | awk '{ printf "%s ", substr($1, 1, 7) }' | sed 's/ $//')"
			echo "" >&2
			echo "Sync them with:" >&2
			echo "  git cherry-pick -x ${shas}" >&2
		fi
		if [[ -n "$unsynced_merges" ]]; then
			if [[ -n "$unsynced" ]]; then
				echo "" >&2
			fi
			echo "Found merge commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) with merge-only changes not acknowledged on ${NEXT_BRANCH}:" >&2
			echo "$unsynced_merges" | sed 's/^/  /' >&2
			echo "" >&2
			echo "Inspect with 'git show --remerge-diff <sha>' and sync with 'git cherry-pick -x -m 1 <sha>' if needed." >&2
		fi
		exit 1
	fi
	echo "All non-release commits (and merge-only changes) from ${MAIN_REF} (${MAIN_START_SHA:0:7}) are present on ${NEXT_BRANCH}."

	step "Checking go.mod versions against ${MAIN_REF} (${MAIN_START_SHA:0:7})"
	all_regressions=""
	for mod_file in "${GO_MOD_FILES[@]}"; do
		reg_status=0
		regressions="$(check_gomod_regressions "$MAIN_START_SHA" "$LOCAL_SHA" "$mod_file" "$MAIN_REF")" || reg_status=$?
		if [[ "$reg_status" -eq 1 ]]; then
			all_regressions+="${regressions}"$'\n'
		elif [[ "$reg_status" -ne 0 ]]; then
			fail "Could not compare ${mod_file} against ${MAIN_REF} (${MAIN_START_SHA:0:7})."
		fi
	done
	if [[ -n "$all_regressions" ]]; then
		echo "Dependencies on ${MAIN_REF} (${MAIN_START_SHA:0:7}) are newer than on ${NEXT_BRANCH}:" >&2
		printf '%s' "$all_regressions" >&2
		fail "Sync go.mod updates from ${MAIN_REF} before cutting a prerelease."
	fi
	echo "All go.mod files are at or ahead of ${MAIN_REF} (${MAIN_START_SHA:0:7})."
else
	step "Checking go.mod files for development dependency versions and local replaces"
	all_dev_violations=""
	for mod_file in "${GO_MOD_FILES[@]}"; do
		dev_status=0
		dev_violations="$(check_gomod_dev_versions "$LOCAL_SHA" "$mod_file")" || dev_status=$?
		if [[ "$dev_status" -eq 1 ]]; then
			all_dev_violations+="${dev_violations}"$'\n'
		elif [[ "$dev_status" -ne 0 ]]; then
			fail "Could not inspect ${mod_file} for development versions."
		fi
	done
	if [[ -n "$all_dev_violations" ]]; then
		echo "Found disallowed development dependency versions or local replaces:" >&2
		printf '%s' "$all_dev_violations" >&2
		fail "Replace development versions/local replaces with stable releases (or mark release-please-managed entries with exact '// x-release-please-version') before cutting a stable release."
	fi
	echo "All checked go.mod files (${GO_MOD_FILES[*]}) are free of disallowed development versions and local replaces."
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
	if ! NEXT_START_SHA="$(git rev-parse --verify --quiet "$NEXT_REF" 2>/dev/null)"; then
		warn "Remote ref '${NEXT_REF}' not found locally; skipping cross-branch sync audit."
	else
		is_shallow="$(git rev-parse --is-shallow-repository 2>/dev/null || true)"
		if [[ "$is_shallow" == "true" ]]; then
			warn "Repository is shallow; cross-branch sync audit may omit older commits."
		fi

		if main_only="$(find_unsynced_commits "$NEXT_START_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")" \
			&& main_only_merges="$(find_unsynced_merges "$NEXT_START_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")"; then
			if [[ -n "$main_only" ]]; then
				warn "Commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) not yet cherry-picked onto ${NEXT_REF} (${NEXT_START_SHA:0:7}):"
				echo "$main_only" | sed 's/^/  /' >&2
			fi
			if [[ -n "$main_only_merges" ]]; then
				warn "Merge commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) with merge-only changes not acknowledged on ${NEXT_REF} (${NEXT_START_SHA:0:7}):"
				echo "$main_only_merges" | sed 's/^/  /' >&2
			fi
			if [[ -z "$main_only" && -z "$main_only_merges" ]]; then
				echo "No unsynced ${MAIN_BRANCH} commits or merge-only changes missing from ${NEXT_BRANCH}."
			fi
		else
			warn "Could not audit commits on ${MAIN_REF} missing from ${NEXT_REF} (e.g., shallow history)."
		fi

		if next_only="$(find_unsynced_commits "$MAIN_START_SHA" "$NEXT_START_SHA" "$NEXT_RELEASE_REGEX")" \
			&& next_only_merges="$(find_unsynced_merges "$MAIN_START_SHA" "$NEXT_START_SHA" "$NEXT_RELEASE_REGEX")"; then
			if [[ -n "$next_only" ]]; then
				echo "Commits on ${NEXT_REF} (${NEXT_START_SHA:0:7}) ahead of ${MAIN_REF} (${MAIN_START_SHA:0:7}) (pending promotion):"
				echo "$next_only" | sed 's/^/  /'
			fi
			if [[ -n "$next_only_merges" ]]; then
				echo "Merge commits on ${NEXT_REF} (${NEXT_START_SHA:0:7}) with merge-only changes ahead of ${MAIN_REF} (${MAIN_START_SHA:0:7}):"
				echo "$next_only_merges" | sed 's/^/  /'
			fi
			if [[ -z "$next_only" && -z "$next_only_merges" ]]; then
				echo "No unpromoted commits or merge-only changes on ${NEXT_REF}."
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
