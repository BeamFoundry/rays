#!/usr/bin/env bash
set -euo pipefail

if (( $# > 0 )); then
	echo "Usage: $0" >&2
	echo "Environment variables: REMOTE, MAIN_BRANCH, NEXT_BRANCH, RELEASE_BRANCH, DROP_NEXT_RELEASES=0|1, RELEASE_NO_FETCH=0|1, RUN_CHECKS=0|1" >&2
	exit 2
fi

REMOTE="${REMOTE:-origin}"
MAIN_BRANCH="${MAIN_BRANCH:-main}"
NEXT_BRANCH="${NEXT_BRANCH:-next}"
RELEASE_BRANCH="${RELEASE_BRANCH:-}"
DROP_NEXT_RELEASES="${DROP_NEXT_RELEASES:-0}"
RELEASE_NO_FETCH="${RELEASE_NO_FETCH:-0}"
RUN_CHECKS="${RUN_CHECKS:-0}"
MAKE_BIN="${MAKE_BIN:-make}"
GO_BIN="${GO:-go}"

# Enforce a standalone module graph across every check
# (ignoring any ambient go.work workspace file).
export GOWORK=off

TMP_DIR="$(mktemp -d)"
trap 'rm -rf -- "$TMP_DIR"' EXIT

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release-lib.sh
source "${SCRIPT_DIR}/release-lib.sh"

validate_bool_flag() {
	local name="$1"
	local value="$2"
	if [[ "$value" != "0" && "$value" != "1" ]]; then
		fail "Invalid value for ${name}='${value}' (expected '0' or '1')."
	fi
}

shell_quote() {
	printf '%q' "$1"
}

require_no_git_in_progress() {
	local p
	for p in rebase-merge rebase-apply; do
		if [[ -d "$(git rev-parse --git-path "$p")" ]]; then
			fail "A Git rebase is already in progress. Finish or abort it before running 'make prepare-release'."
		fi
	done
	for p in MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG; do
		if [[ -f "$(git rev-parse --git-path "$p")" ]]; then
			fail "A Git operation (${p}) is already in progress. Finish or abort it before running 'make prepare-release'."
		fi
	done
}

# Derive default promotion branch name from <sha>:.release-please-next-manifest.json:
# when "." holds a SemVer prerelease (e.g. "0.6.0-rc.5"), emit "release/v0.6.0";
# otherwise fall back to "release/prepare-main".
derive_release_branch() {
	local sha="$1"
	local manifest_path=".release-please-next-manifest.json"
	if ! git cat-file -e "${sha}:${manifest_path}" 2>/dev/null; then
		printf '%s\n' "release/prepare-main"
		return 0
	fi

	local version
	version="$(git show "${sha}:${manifest_path}" | awk '
		{
			if (match($0, /"\."[[:space:]]*:[[:space:]]*"[^"]+"/)) {
				seg = substr($0, RSTART, RLENGTH)
				sub(/^"\."[[:space:]]*:[[:space:]]*"/, "", seg)
				sub(/"$/, "", seg)
				print seg
				exit
			}
		}
	')"

	if [[ "$version" =~ ^([0-9]+\.[0-9]+\.[0-9]+)-.+ ]]; then
		printf 'release/v%s\n' "${BASH_REMATCH[1]}"
	else
		printf '%s\n' "release/prepare-main"
	fi
}

# Emit NUL-delimited paths modified by chore(main): release commits in
# merge_base..main_sha. These paths (typically CHANGELOG.md and
# .release-please-manifest.json) are legitimately expected to remain at main's
# state after rebasing next onto main.
collect_main_release_paths() {
	local merge_base="$1"
	local main_sha="$2"
	local out_file="$3"

	: > "$out_file"

	local commits
	commits="$(git rev-list "${merge_base}..${main_sha}")" || {
		echo "ERROR: Could not inspect commits in '${merge_base}..${main_sha}'." >&2
		return 1
	}

	local sha subject
	while IFS= read -r sha; do
		[[ -n "$sha" ]] || continue
		subject="$(git log -1 --format='%s' "$sha")" || {
			echo "ERROR: Could not read subject for commit '${sha}'." >&2
			return 1
		}
		if [[ "$subject" =~ $MAIN_RELEASE_REGEX ]]; then
			git diff-tree --no-commit-id --name-only -r -m --first-parent -z "$sha" >> "$out_file" || {
				echo "ERROR: Could not inspect files changed by '${sha}'." >&2
				return 1
			}
		fi
	done <<< "$commits"
}

path_in_nul_file() {
	local needle="$1"
	local nul_file="$2"
	local item
	while IFS= read -r -d '' item; do
		if [[ "$item" == "$needle" ]]; then
			return 0
		fi
	done < "$nul_file"
	return 1
}

validate_bool_flag "DROP_NEXT_RELEASES" "$DROP_NEXT_RELEASES"
validate_bool_flag "RELEASE_NO_FETCH" "$RELEASE_NO_FETCH"
validate_bool_flag "RUN_CHECKS" "$RUN_CHECKS"

if [[ "$MAIN_BRANCH" == "$NEXT_BRANCH" ]]; then
	fail "MAIN_BRANCH and NEXT_BRANCH must be different (both are '${MAIN_BRANCH}')."
fi

git rev-parse --is-inside-work-tree >/dev/null 2>&1 || fail "Must be run inside a Git working tree."

START_BRANCH="$(git symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
START_SHA="$(git rev-parse HEAD)"
START_REF_DISPLAY="${START_BRANCH:-${START_SHA:0:7}}"

# 1. Verify local Git hygiene before fetching or mutating anything.
step "Verifying local Git hygiene"
require_no_git_in_progress
require_clean_worktree "Working tree is not clean. Commit or stash changes before running 'make prepare-release'."

is_shallow="$(git rev-parse --is-shallow-repository)" || fail "Could not determine whether repository is shallow."
if [[ "$is_shallow" == "true" ]]; then
	fail "Repository is shallow; run 'git fetch --unshallow' before 'make prepare-release'."
fi
echo "Working tree is clean and repository history is complete (current: ${START_REF_DISPLAY})."

# 2. Fetch remote refs unless explicitly skipped.
MAIN_REF="${REMOTE}/${MAIN_BRANCH}"
NEXT_REF="${REMOTE}/${NEXT_BRANCH}"
MAIN_REFSPEC="+refs/heads/${MAIN_BRANCH}:refs/remotes/${REMOTE}/${MAIN_BRANCH}"
NEXT_REFSPEC="+refs/heads/${NEXT_BRANCH}:refs/remotes/${REMOTE}/${NEXT_BRANCH}"

if [[ "$RELEASE_NO_FETCH" != "1" ]]; then
	step "Fetching ${MAIN_REF}, ${NEXT_REF}, and tags"
	git fetch "$REMOTE" "$MAIN_REFSPEC" "$NEXT_REFSPEC" --tags
else
	warn "RELEASE_NO_FETCH=1 — comparing against cached local remote-tracking refs only (live remote tips will not be verified)."
fi

git rev-parse --verify --quiet "$MAIN_REF" >/dev/null || fail "Remote ref '${MAIN_REF}' not found."
git rev-parse --verify --quiet "$NEXT_REF" >/dev/null || fail "Remote ref '${NEXT_REF}' not found."

MAIN_START_SHA="$(git rev-parse "$MAIN_REF")"
NEXT_START_SHA="$(git rev-parse "$NEXT_REF")"

# 3. Verify local main/next refs (when present) match their remote-tracking tips.
step "Verifying local/remote branch parity for ${MAIN_BRANCH} and ${NEXT_BRANCH}"
if git show-ref --verify --quiet "refs/heads/${MAIN_BRANCH}"; then
	local_main_sha="$(git rev-parse "refs/heads/${MAIN_BRANCH}")"
	if [[ "$local_main_sha" != "$MAIN_START_SHA" ]]; then
		fail "Local '${MAIN_BRANCH}' (${local_main_sha:0:7}) does not match '${MAIN_REF}' (${MAIN_START_SHA:0:7}). Pull or push first."
	fi
fi
if git show-ref --verify --quiet "refs/heads/${NEXT_BRANCH}"; then
	local_next_sha="$(git rev-parse "refs/heads/${NEXT_BRANCH}")"
	if [[ "$local_next_sha" != "$NEXT_START_SHA" ]]; then
		fail "Local '${NEXT_BRANCH}' (${local_next_sha:0:7}) does not match '${NEXT_REF}' (${NEXT_START_SHA:0:7}). Pull or push first."
	fi
fi
echo "Refs verified: ${MAIN_REF}@${MAIN_START_SHA:0:7}, ${NEXT_REF}@${NEXT_START_SHA:0:7}."

MERGE_BASE="$(git merge-base "$MAIN_START_SHA" "$NEXT_START_SHA")" || \
	fail "Could not determine merge-base between '${MAIN_REF}' and '${NEXT_REF}'."

# 4. Verify next has promotable commits ahead of main.
step "Checking promotion candidates (${MAIN_REF}..${NEXT_REF})"
if [[ "$NEXT_START_SHA" == "$MAIN_START_SHA" ]] || git merge-base --is-ancestor "$NEXT_START_SHA" "$MAIN_START_SHA"; then
	fail "'${NEXT_REF}' (${NEXT_START_SHA:0:7}) has no commits ahead of '${MAIN_REF}' (${MAIN_START_SHA:0:7}) to promote."
fi

promote_ignore_regex=""
if [[ "$DROP_NEXT_RELEASES" == "1" ]]; then
	promote_ignore_regex="$NEXT_RELEASE_REGEX"
fi

promotable_merges="$(find_unsynced_merges "$MAIN_START_SHA" "$NEXT_START_SHA" "$promote_ignore_regex")"
if [[ -n "$promotable_merges" ]]; then
	echo "Found merge commits on ${NEXT_REF} (${NEXT_START_SHA:0:7}) with merge-only changes:" >&2
	echo "$promotable_merges" | sed 's/^/  /' >&2
	echo "" >&2
	echo "Linear promotion ('git rebase --no-rebase-merges') drops merge commits and cannot preserve merge-only edits." >&2
	echo "Inspect with 'git show --remerge-diff <sha>' and record those changes in regular commits on '${NEXT_BRANCH}' before promoting." >&2
	exit 1
fi

promotable_commits="$(find_unsynced_commits "$MAIN_START_SHA" "$NEXT_START_SHA" "$promote_ignore_regex")"
if [[ -z "$promotable_commits" ]]; then
	fail "No promotable commits found on '${NEXT_REF}' ahead of '${MAIN_REF}'."
fi
echo "Found promotable changes on ${NEXT_REF} ahead of ${MAIN_REF}."

# 5. Ensure all non-release commits from main are already synced onto next.
step "Checking for unsynced commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) missing from ${NEXT_REF}"
unsynced="$(find_unsynced_commits "$NEXT_START_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")"
unsynced_merges="$(find_unsynced_merges "$NEXT_START_SHA" "$MAIN_START_SHA" "$MAIN_RELEASE_REGEX")"
if [[ -n "$unsynced" || -n "$unsynced_merges" ]]; then
	if [[ -n "$unsynced" ]]; then
		echo "Found commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) not yet cherry-picked onto ${NEXT_REF}:" >&2
		echo "$unsynced" | sed 's/^/  /' >&2
		shas="$(echo "$unsynced" | awk '{ printf "%s ", substr($1, 1, 7) }' | sed 's/ $//')"
		echo "" >&2
		echo "Sync them onto '${NEXT_BRANCH}' first with:" >&2
		echo "  git checkout $(shell_quote "$NEXT_BRANCH") && git cherry-pick -x ${shas}" >&2
	fi
	if [[ -n "$unsynced_merges" ]]; then
		if [[ -n "$unsynced" ]]; then
			echo "" >&2
		fi
		echo "Found merge commits on ${MAIN_REF} (${MAIN_START_SHA:0:7}) with merge-only changes not acknowledged on ${NEXT_REF}:" >&2
		echo "$unsynced_merges" | sed 's/^/  /' >&2
		echo "" >&2
		echo "Inspect with 'git show --remerge-diff <sha>' and sync with 'git cherry-pick -x -m 1 <sha>' if needed." >&2
	fi
	exit 1
fi
echo "All non-release commits (and merge-only changes) from ${MAIN_REF} (${MAIN_START_SHA:0:7}) are present on ${NEXT_REF}."

# 6. Check go.mod files on origin/next for regressions vs main and disallowed dev versions.
discovered_mods_file="$TMP_DIR/gomod_files.nul"
discover_gomod_files "$NEXT_START_SHA" > "$discovered_mods_file" || fail "Could not discover go.mod files at ${NEXT_START_SHA:0:7}."
GO_MOD_FILES=()
while IFS= read -r -d '' mod_file; do
	GO_MOD_FILES+=("$mod_file")
done < "$discovered_mods_file"
if (( ${#GO_MOD_FILES[@]} == 0 )); then
	fail "No root or pkg/**/go.mod files found at ${NEXT_START_SHA:0:7}."
fi

step "Checking go.mod versions on ${NEXT_REF} against ${MAIN_REF} (${MAIN_START_SHA:0:7})"
all_regressions=""
for mod_file in "${GO_MOD_FILES[@]}"; do
	reg_status=0
	regressions="$(check_gomod_regressions "$MAIN_START_SHA" "$NEXT_START_SHA" "$mod_file" "$MAIN_REF")" || reg_status=$?
	if [[ "$reg_status" -eq 1 ]]; then
		all_regressions+="${regressions}"$'\n'
	elif [[ "$reg_status" -ne 0 ]]; then
		fail "Could not compare ${mod_file} against ${MAIN_REF} (${MAIN_START_SHA:0:7})."
	fi
done
if [[ -n "$all_regressions" ]]; then
	echo "Dependencies on ${MAIN_REF} (${MAIN_START_SHA:0:7}) are newer than on ${NEXT_REF}:" >&2
	printf '%s' "$all_regressions" >&2
	fail "Sync go.mod updates from ${MAIN_REF} onto '${NEXT_BRANCH}' before preparing a release."
fi
echo "All go.mod files are at or ahead of ${MAIN_REF} (${MAIN_START_SHA:0:7})."

step "Checking go.mod files on ${NEXT_REF} for development dependency versions and local replaces"
all_dev_violations=""
for mod_file in "${GO_MOD_FILES[@]}"; do
	dev_status=0
	dev_violations="$(check_gomod_dev_versions "$NEXT_START_SHA" "$mod_file")" || dev_status=$?
	if [[ "$dev_status" -eq 1 ]]; then
		all_dev_violations+="${dev_violations}"$'\n'
	elif [[ "$dev_status" -ne 0 ]]; then
		fail "Could not inspect ${mod_file} for development versions."
	fi
done
if [[ -n "$all_dev_violations" ]]; then
	echo "Found disallowed development dependency versions or local replaces on ${NEXT_REF}:" >&2
	printf '%s' "$all_dev_violations" >&2
	fail "Replace development versions/local replaces with stable releases (or mark release-please-managed entries with exact '// x-release-please-version') before preparing a stable release."
fi
echo "All checked go.mod files (${GO_MOD_FILES[*]}) are free of disallowed development versions and local replaces."

# 7. Derive and validate target release branch name.
if [[ -z "$RELEASE_BRANCH" ]]; then
	RELEASE_BRANCH="$(derive_release_branch "$NEXT_START_SHA")"
fi

# Validate the literal branch name (without `--branch`, which expands `@{-1}`
# checkout-history shortcuts) and reject leading '-', 'HEAD', and '@'.
if [[ -z "$RELEASE_BRANCH" || "$RELEASE_BRANCH" == -* || "$RELEASE_BRANCH" == "HEAD" || "$RELEASE_BRANCH" == "@" ]] || \
	! git check-ref-format "refs/heads/${RELEASE_BRANCH}" >/dev/null 2>&1; then
	fail "Invalid RELEASE_BRANCH name: '${RELEASE_BRANCH}'."
fi
if [[ "$RELEASE_BRANCH" == "$MAIN_BRANCH" || "$RELEASE_BRANCH" == "$NEXT_BRANCH" ]]; then
	fail "RELEASE_BRANCH ('${RELEASE_BRANCH}') must not be '${MAIN_BRANCH}' or '${NEXT_BRANCH}'."
fi
if git show-ref --verify --quiet "refs/heads/${RELEASE_BRANCH}"; then
	fail "Local branch '${RELEASE_BRANCH}' already exists. Delete it or set RELEASE_BRANCH=<name>."
fi

# 8. Create branch from origin/next and rebase linearly onto origin/main.
step "Creating branch '${RELEASE_BRANCH}' from ${NEXT_REF} (${NEXT_START_SHA:0:7})"
git checkout -b "$RELEASE_BRANCH" "$NEXT_START_SHA"

DROPPED_LOG="$TMP_DIR/dropped.log"
: > "$DROPPED_LOG"

rebase_rc=0
if [[ "$DROP_NEXT_RELEASES" == "1" ]]; then
	step "Rebasing '${RELEASE_BRANCH}' linearly onto ${MAIN_REF} (${MAIN_START_SHA:0:7}) (dropping chore(next): release commits)"
	seq_editor="$TMP_DIR/drop-next-releases.sh"
	cat <<'EOF' > "$seq_editor"
#!/usr/bin/env bash
set -euo pipefail
todo_file="$1"
out_file="${todo_file}.filtered"
dropped_log="${DROPPED_LOG_FILE:?}"
regex="${DROP_REGEX:?}"
while IFS= read -r line || [[ -n "$line" ]]; do
	if [[ "$line" =~ ^(pick|p)[[:space:]]+([0-9a-f]+)([[:space:]].*)?$ ]]; then
		sha="${BASH_REMATCH[2]}"
		subject="$(git log -1 --format='%s' "$sha")"
		if [[ "$subject" =~ $regex ]]; then
			printf '%s %s\n' "$sha" "$subject" >> "$dropped_log"
			printf 'drop %s\n' "${line#* }" >> "$out_file"
			continue
		fi
	fi
	printf '%s\n' "$line" >> "$out_file"
done < "$todo_file"
mv -- "$out_file" "$todo_file"
EOF
	chmod +x "$seq_editor"
	DROPPED_LOG_FILE="$DROPPED_LOG" DROP_REGEX="$NEXT_RELEASE_REGEX" GIT_SEQUENCE_EDITOR="$seq_editor" \
		git rebase --interactive --no-autosquash --no-rebase-merges --no-update-refs "$MAIN_START_SHA" || rebase_rc=$?
else
	step "Rebasing '${RELEASE_BRANCH}' linearly onto ${MAIN_REF} (${MAIN_START_SHA:0:7}) (keeping chore(next): release commits)"
	git rebase --no-rebase-merges --no-update-refs "$MAIN_START_SHA" || rebase_rc=$?
fi

if [[ "$rebase_rc" -ne 0 ]]; then
	echo "" >&2
	echo "ERROR: Rebase paused or failed on branch '${RELEASE_BRANCH}'." >&2
	echo "Options:" >&2
	echo "  1. Resolve conflicts, stage files, and continue:" >&2
	echo "       git rebase --continue" >&2
	echo "       git diff --stat $(shell_quote "$NEXT_REF") HEAD" >&2
	echo "  2. Abort and clean up '${RELEASE_BRANCH}':" >&2
	echo "       git rebase --abort" >&2
	echo "       git checkout $(shell_quote "$START_REF_DISPLAY")" >&2
	echo "       git branch -D $(shell_quote "$RELEASE_BRANCH")" >&2
	exit 1
fi

# 9. Verify linear ancestry and audit resulting tree against origin/next.
step "Verifying linear history and auditing tree against ${NEXT_REF} (${NEXT_START_SHA:0:7})"
PREPARED_BRANCH="$(git symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
if [[ "$PREPARED_BRANCH" != "$RELEASE_BRANCH" ]]; then
	fail "Expected HEAD to be on '${RELEASE_BRANCH}' after rebase (current: '${PREPARED_BRANCH:-DETACHED}')."
fi
PREPARED_SHA="$(git rev-parse HEAD)"

if ! git merge-base --is-ancestor "$MAIN_START_SHA" "$PREPARED_SHA"; then
	fail "Prepared branch '${RELEASE_BRANCH}' is not a descendant of ${MAIN_REF} (${MAIN_START_SHA:0:7})."
fi

merge_count="$(git rev-list --merges --count "${MAIN_START_SHA}..${PREPARED_SHA}")"
if [[ "$merge_count" -ne 0 ]]; then
	fail "Prepared branch '${RELEASE_BRANCH}' contains ${merge_count} merge commit(s) in ${MAIN_REF}..HEAD; expected strictly linear history."
fi

promoted_count="$(git rev-list --count "${MAIN_START_SHA}..${PREPARED_SHA}")"
if [[ "$promoted_count" -eq 0 ]]; then
	fail "Prepared branch '${RELEASE_BRANCH}' ended up with zero commits ahead of ${MAIN_REF}."
fi

allowed_diff_file="$TMP_DIR/allowed_diffs.nul"
collect_main_release_paths "$MERGE_BASE" "$MAIN_START_SHA" "$allowed_diff_file"
if [[ "$DROP_NEXT_RELEASES" == "1" ]]; then
	printf '%s\0' ".release-please-next-manifest.json" >> "$allowed_diff_file"
fi

diff_paths_file="$TMP_DIR/actual_diffs.nul"
git diff --name-only -z "$NEXT_START_SHA" "$PREPARED_SHA" > "$diff_paths_file"

# Guard against go.mod dependency regressions vs origin/next even if a
# chore(main): release commit touched go.mod and placed it in the allowed list.
post_regressions=""
for mod_file in "${GO_MOD_FILES[@]}"; do
	reg_status=0
	regressions="$(check_gomod_regressions "$NEXT_START_SHA" "$PREPARED_SHA" "$mod_file" "$NEXT_REF" "$RELEASE_BRANCH")" || reg_status=$?
	if [[ "$reg_status" -eq 1 ]]; then
		post_regressions+="${regressions}"$'\n'
	elif [[ "$reg_status" -ne 0 ]]; then
		fail "Could not compare ${mod_file} on '${RELEASE_BRANCH}' against ${NEXT_REF} (${NEXT_START_SHA:0:7})."
	fi
done
if [[ -n "$post_regressions" ]]; then
	echo "Prepared branch '${RELEASE_BRANCH}' has go.mod versions older than ${NEXT_REF} (${NEXT_START_SHA:0:7}):" >&2
	printf '%s' "$post_regressions" >&2
	fail "Inspect '${RELEASE_BRANCH}' or remove it with 'git checkout $(shell_quote "$START_REF_DISPLAY") && git branch -D $(shell_quote "$RELEASE_BRANCH")'."
fi

expected_diffs=()
unexpected_diffs=()
while IFS= read -r -d '' diff_path; do
	if path_in_nul_file "$diff_path" "$allowed_diff_file"; then
		expected_diffs+=("$diff_path")
	else
		unexpected_diffs+=("$diff_path")
	fi
done < "$diff_paths_file"

if (( ${#expected_diffs[@]} > 0 )); then
	echo "Expected tree differences vs ${NEXT_REF} (preserved from ${MAIN_REF} release files or dropped next manifest):"
	for p in "${expected_diffs[@]}"; do
		printf '  %s\n' "$p"
	done
fi

if (( ${#unexpected_diffs[@]} > 0 )); then
	echo "Found unexpected tree differences between ${NEXT_REF} (${NEXT_START_SHA:0:7}) and '${RELEASE_BRANCH}':" >&2
	for p in "${unexpected_diffs[@]}"; do
		printf '  %s\n' "$p" >&2
	done
	echo "" >&2
	git diff --stat "$NEXT_START_SHA" "$PREPARED_SHA" >&2 || true
	echo "" >&2
	echo "Inspect the diff on '${RELEASE_BRANCH}' (or remove it with 'git checkout $(shell_quote "$START_REF_DISPLAY") && git branch -D $(shell_quote "$RELEASE_BRANCH")')." >&2
	exit 1
fi

if (( ${#expected_diffs[@]} == 0 )); then
	echo "Tree is byte-for-byte identical to ${NEXT_REF} (${NEXT_START_SHA:0:7})."
fi

# 10. Optional quality gates on the prepared branch.
if [[ "$RUN_CHECKS" == "1" ]]; then
	step "Running read-only quality gates (make check)"
	"$MAKE_BIN" --no-print-directory check

	step "Running cross-OS, no-CGO, and benchmark compile checks (make build-check)"
	"$MAKE_BIN" --no-print-directory build-check
fi

# 11. Re-verify Git state and remote tips have not drifted while preparing the branch.
step "Re-verifying Git state and remote refs"
FINAL_BRANCH="$(git symbolic-ref --quiet --short HEAD 2>/dev/null || true)"
if [[ "$FINAL_BRANCH" != "$RELEASE_BRANCH" ]]; then
	fail "HEAD branch changed during 'make prepare-release' (expected '${RELEASE_BRANCH}', now '${FINAL_BRANCH:-DETACHED}')."
fi
FINAL_SHA="$(git rev-parse HEAD)"
if [[ "$FINAL_SHA" != "$PREPARED_SHA" ]]; then
	fail "HEAD changed during 'make prepare-release' (audited ${PREPARED_SHA:0:7}, now ${FINAL_SHA:0:7})."
fi
BRANCH_SHA="$(git rev-parse --verify "refs/heads/${RELEASE_BRANCH}")" || \
	fail "Could not resolve local branch '${RELEASE_BRANCH}'."
if [[ "$BRANCH_SHA" != "$PREPARED_SHA" ]]; then
	fail "Branch '${RELEASE_BRANCH}' moved during 'make prepare-release' (audited ${PREPARED_SHA:0:7}, now ${BRANCH_SHA:0:7})."
fi
require_clean_worktree "Working tree became dirty during 'make prepare-release'."
if [[ "$RELEASE_NO_FETCH" != "1" ]]; then
	MAIN_LATEST_SHA="$(git ls-remote --exit-code "$REMOTE" "refs/heads/${MAIN_BRANCH}" | awk '{ print $1 }')" || \
		fail "Could not re-verify remote ref '${MAIN_REF}'."
	if [[ "$MAIN_LATEST_SHA" != "$MAIN_START_SHA" ]]; then
		fail "Remote '${MAIN_REF}' advanced during preparation (rebased onto ${MAIN_START_SHA:0:7}, remote is now ${MAIN_LATEST_SHA:0:7}). Delete '${RELEASE_BRANCH}' and re-run."
	fi
	NEXT_LATEST_SHA="$(git ls-remote --exit-code "$REMOTE" "refs/heads/${NEXT_BRANCH}" | awk '{ print $1 }')" || \
		fail "Could not re-verify remote ref '${NEXT_REF}'."
	if [[ "$NEXT_LATEST_SHA" != "$NEXT_START_SHA" ]]; then
		fail "Remote '${NEXT_REF}' advanced during preparation (branched from ${NEXT_START_SHA:0:7}, remote is now ${NEXT_LATEST_SHA:0:7}). Delete '${RELEASE_BRANCH}' and re-run."
	fi
fi

# 12. Summary & exact next steps.
step "Prepared release branch '${RELEASE_BRANCH}' @ ${PREPARED_SHA:0:7}"
echo "Promoted commits ahead of ${MAIN_REF} (${promoted_count}):"
git log --oneline "${MAIN_START_SHA}..${PREPARED_SHA}" | sed 's/^/  /'

if [[ "$DROP_NEXT_RELEASES" == "1" && -s "$DROPPED_LOG" ]]; then
	echo ""
	echo "Dropped chore(next): release commits:"
	sed 's/^/  /' "$DROPPED_LOG"
fi

review_hint="and run quality gates"
gates_line=$'\n       make check && make build-check'
if [[ "$RUN_CHECKS" == "1" ]]; then
	review_hint="(quality gates already passed)"
	gates_line=""
fi

q_remote="$(shell_quote "$REMOTE")"
q_main_branch="$(shell_quote "$MAIN_BRANCH")"
q_release_branch="$(shell_quote "$RELEASE_BRANCH")"
q_log_range="$(shell_quote "${MAIN_REF}..HEAD")"

if git show-ref --verify --quiet "refs/heads/${MAIN_BRANCH}"; then
	checkout_main_cmd="git checkout ${q_main_branch}"
else
	checkout_main_cmd="git checkout -b ${q_main_branch} ${MAIN_START_SHA}"
fi

release_cmd="make release"
if [[ "$REMOTE" != "origin" ]]; then
	release_cmd+=" REMOTE=${q_remote}"
fi
if [[ "$MAIN_BRANCH" != "main" ]]; then
	release_cmd+=" MAIN_BRANCH=${q_main_branch}"
fi
if [[ "$NEXT_BRANCH" != "next" ]]; then
	release_cmd+=" NEXT_BRANCH=$(shell_quote "$NEXT_BRANCH")"
fi

cat <<EOF

Next steps:
  1. Review the rebased commits ${review_hint}:
       git log --oneline ${q_log_range}${gates_line}

  2. Fast-forward local '${MAIN_BRANCH}' and push to '${REMOTE}':
       ${checkout_main_cmd}
       git merge --ff-only ${q_release_branch}
       git push ${q_remote} ${q_main_branch}

  3. Run stable release preflight before merging the release-please PR on GitHub:
       ${release_cmd}

  4. Clean up the temporary promotion branch:
       git branch -d ${q_release_branch}
EOF
