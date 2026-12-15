#!/usr/bin/env bash
# Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
#
# WSO2 LLC. licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
# under the License.

# Resolves the pr-test-suite.yml inputs into a validated PR, test ref and
# component selection. Pull request title and body are untrusted: they are
# only ever written to the step summary through printf '%s', never to stdout
# (workflow commands) and never into a shell command line.
#
# The tested ref is always ONE exact 40-hex commit sha, resolved here once, so
# every component tests the same bytes even if the PR moves mid-run.
#
# Env in:  PR_INPUT, REPOSITORY, COMPONENTS, GH_TOKEN (for gh),
#          UPSTREAM_REPO (optional, default wso2-open-operations/cs-tools)
# Files:   GITHUB_OUTPUT, GITHUB_STEP_SUMMARY (default to /dev/null when
#          unset, so the script can be run locally)
# Outputs: repository number head_sha base_sha ref ref_kind run_entity_service
#          run_go_services run_webapps run_openapi components
set -euo pipefail

OUT="${GITHUB_OUTPUT:-/dev/null}"
SUM="${GITHUB_STEP_SUMMARY:-/dev/null}"
GH="${GH_BIN:-gh}"
UPSTREAM="${UPSTREAM_REPO:-wso2-open-operations/cs-tools}"

fail() {
  printf '::error::%s\n' "$1"
  printf '### PR resolution failed\n\n%s\n' "$1" >>"$SUM"
  exit 1
}

# Make untrusted text safe to place inside ONE Markdown table cell.
#  - CR, LF and every other control character become a space, so the text can
#    never end the table row or start a new block.
#  - Every character with Markdown or HTML meaning gets a backslash escape
#    (GFM accepts a backslash before any ASCII punctuation). Backslash itself
#    is escaped, so an escape cannot be neutralised by the input.
# In a sed bracket expression backslash is literal, and ']' only counts as a
# member when it is first, hence the odd-looking class: ] [ \ ` * _ { } < > |
# # ! & ~ $. The text is only ever passed on stdin/argument of printf '%s'.
md_escape() {
  printf '%s' "$1" | tr '[:cntrl:]' ' ' | sed -e 's/[][\\`*_{}<>|#!&~$]/\\&/g'
}

# ---- 1. parse the PR reference -------------------------------------------
pr_input="$(printf '%s' "${PR_INPUT:-}" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
repository="${REPOSITORY:-wso2-open-operations/cs-tools}"
repository="$(printf '%s' "$repository" | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
repo_re='^[A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+$'

if [[ "$pr_input" =~ ^https://github\.com/([A-Za-z0-9][A-Za-z0-9._-]*/[A-Za-z0-9._-]+)/pull/([0-9]+)([/?#].*)?$ ]]; then
  repository="${BASH_REMATCH[1]}"
  number="${BASH_REMATCH[2]}"
elif [[ "$pr_input" =~ ^\#?([0-9]+)$ ]]; then
  number="${BASH_REMATCH[1]}"
else
  fail "Cannot parse the pr input. Use a full URL such as https://github.com/<owner>/<repo>/pull/123 or a bare number."
fi
[[ "$repository" =~ $repo_re ]] || fail "The repository input is not an owner/name pair."
number=$((10#$number))
[ "$number" -gt 0 ] || fail "The PR number must be positive."

# ---- 1b. the repository must be upstream or a fork of it ------------------
repo_json="$("$GH" api "repos/$repository" 2>/dev/null)" \
  || fail "Repository $repository was not found (or the token cannot see it)."
repo_full="$(jq -r '.full_name' <<<"$repo_json")"
repo_parent="$(jq -r '.parent.full_name // ""' <<<"$repo_json")"
repo_source="$(jq -r '.source.full_name // ""' <<<"$repo_json")"
lc() { printf '%s' "$1" | tr 'A-Z' 'a-z'; }
if [ "$(lc "$repo_full")" != "$(lc "$UPSTREAM")" ] \
  && [ "$(lc "$repo_parent")" != "$(lc "$UPSTREAM")" ] \
  && [ "$(lc "$repo_source")" != "$(lc "$UPSTREAM")" ]; then
  fail "Repository $repository is neither $UPSTREAM nor a fork of it. Refusing to test arbitrary repositories."
fi

# ---- 2. component selection ----------------------------------------------
all_components="entity-service go-services webapps openapi"
raw_components="$(printf '%s' "${COMPONENTS:-all}" | tr 'A-Z' 'a-z' | tr -d '[:space:]')"
[ -n "$raw_components" ] || raw_components="all"
selected=" "
IFS=',' read -r -a parts <<<"$raw_components"
for c in "${parts[@]}"; do
  case "$c" in
    all) selected=" $all_components " ;;
    entity-service | go-services | webapps | openapi)
      case "$selected" in *" $c "*) ;; *) selected="$selected$c " ;; esac ;;
    "") ;;
    *) fail "Unknown component '$(printf '%s' "$c" | tr -cd 'a-z0-9-' | cut -c1-40)'. Allowed: all, entity-service, go-services, webapps, openapi." ;;
  esac
done
flag() { case "$selected" in *" $1 "*) echo true ;; *) echo false ;; esac; }
selected_list="$(printf '%s' "$selected" | sed -e 's/^ *//' -e 's/ *$//' -e 's/ /, /g')"
[ -n "$selected_list" ] || fail "No components selected."

# ---- 3. query the PR ------------------------------------------------------
pr_json=""
for attempt in 1 2 3 4 5; do
  if ! pr_json="$("$GH" api "repos/$repository/pulls/$number" 2>/tmp/resolve-pr-err.$$)"; then
    if grep -q '404' /tmp/resolve-pr-err.$$ 2>/dev/null; then
      rm -f /tmp/resolve-pr-err.$$
      fail "Pull request #$number was not found in $repository (or the token cannot see it)."
    fi
    rm -f /tmp/resolve-pr-err.$$
    fail "The GitHub API call for pull request #$number in $repository failed."
  fi
  mergeable="$(jq -r '.mergeable' <<<"$pr_json")"
  state="$(jq -r '.state' <<<"$pr_json")"
  # mergeable is null while GitHub computes it, and only for open PRs.
  if [ "$mergeable" != "null" ] || [ "$state" != "open" ]; then break; fi
  sleep 4
done
rm -f /tmp/resolve-pr-err.$$

merged="$(jq -r '.merged' <<<"$pr_json")"
draft="$(jq -r '.draft' <<<"$pr_json")"
base_ref="$(jq -r '.base.ref' <<<"$pr_json" | tr -cd 'A-Za-z0-9._/-')"
head_sha="$(jq -r '.head.sha' <<<"$pr_json")"
merge_sha="$(jq -r '.merge_commit_sha // ""' <<<"$pr_json")"
# Cap the title at 200 code points (jq slices by character, not byte).
title="$(jq -r '(.title // "") | .[0:200]' <<<"$pr_json")"
author_assoc="$(jq -r '.user.login' <<<"$pr_json" | tr -cd 'A-Za-z0-9-')"
[[ "$head_sha" =~ ^[0-9a-f]{40}$ ]] || fail "The API returned an unexpected head sha."

n_files="$(jq -r '.changed_files' <<<"$pr_json")"
files_file="$(mktemp)"
"$GH" api --paginate "repos/$repository/pulls/$number/files" --jq '.[].filename' >"$files_file" 2>/dev/null || : >"$files_file"

# ---- 4. choose the commit under test --------------------------------------
note=""
base_sha="$(jq -r '.base.sha' <<<"$pr_json")"
is_sha() { [[ "$1" =~ ^[0-9a-f]{40}$ ]]; }
is_sha "$base_sha" || fail "The API returned an unexpected base sha."
ref=""; ref_kind=""
if [ "$merged" = "true" ] && is_sha "$merge_sha"; then
  ref="$merge_sha"; ref_kind="merged commit"
  note="This PR is already merged. Testing the commit it was merged as."
elif [ "$state" = "open" ] && [ "$mergeable" = "true" ] && is_sha "$merge_sha"; then
  # The test merge commit must be a merge of exactly this head; a stale one
  # would silently test something else.
  parents="$("$GH" api "repos/$repository/commits/$merge_sha" --jq '[.parents[].sha]|join(" ")' 2>/dev/null || true)"
  p_base="${parents%% *}"; p_head="${parents##* }"
  if [ "$p_head" = "$head_sha" ] && is_sha "$p_base" && [ "$p_base" != "$p_head" ]; then
    ref="$merge_sha"; ref_kind="merge commit (PR merged into base)"
    base_sha="$p_base"
  else
    note="GitHub's test merge commit does not match the PR head (stale). Testing the head commit on its own, WITHOUT the base. Re-run in a minute for a merge result."
  fi
elif [ "$state" = "open" ]; then
  note="The PR is NOT mergeable (mergeable=$mergeable, usually conflicts with the base). A merge commit does not exist, so the PR head commit is tested on its own, WITHOUT the base. Results do not show how it behaves once merged."
else
  note="The PR is closed without being merged. Testing its head commit on its own."
fi
if [ -z "$ref" ]; then
  ref="$head_sha"; ref_kind="head commit only"
fi
is_sha "$ref" || fail "Internal error: the tested ref is not a 40-hex sha."

# ---- 5. outputs -----------------------------------------------------------
{
  echo "repository=$repository"
  echo "number=$number"
  echo "head_sha=$head_sha"
  echo "base_sha=$base_sha"
  echo "ref=$ref"
  echo "components=$selected_list"
  echo "run_entity_service=$(flag entity-service)"
  echo "run_go_services=$(flag go-services)"
  echo "run_webapps=$(flag webapps)"
  echo "run_openapi=$(flag openapi)"
} >>"$OUT"

# ---- 6. summary (untrusted text goes through printf '%s' only) -----------
{
  printf '## PR test suite\n\n'
  if [ -n "$note" ]; then
    printf '> [!WARNING]\n> %s\n\n' "$note"
  fi
  printf '| | |\n|---|---|\n'
  printf '| Repository | %s |\n' "$repository"
  printf '| PR | #%s |\n' "$number"
  printf '| Title | %s |\n' "$(md_escape "$title")"
  printf '| Author | %s |\n' "$author_assoc"
  printf '| State | %s%s%s |\n' "$state" "$([ "$merged" = true ] && printf ' (merged)')" "$([ "$draft" = true ] && printf ', draft')"
  printf '| Base | %s |\n' "$base_ref"
  printf '| Base sha | `%s` |\n' "$base_sha"
  printf '| Head sha | `%s` |\n' "$head_sha"
  printf '| Tested commit | `%s` (%s) |\n' "$ref" "$ref_kind"
  printf '| Components | %s |\n' "$selected_list"
  printf '| Changed files | %s |\n' "$n_files"
  printf '\n<details><summary>Changed files (first 60)</summary>\n\n'
  head -n 60 "$files_file" | while IFS= read -r f; do printf -- '- `%s`\n' "$(printf '%s' "$f" | tr -d '`')"; done
  printf '\n</details>\n\n'
} >>"$SUM"
rm -f "$files_file"

printf 'Resolved %s#%s -> %s (%s); components: %s\n' "$repository" "$number" "$ref" "$ref_kind" "$selected_list"
