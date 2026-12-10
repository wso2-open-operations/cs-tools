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

# Runs the real resolve-pr.sh against a stubbed `gh` (first in PATH, canned
# JSON) for a table of hostile pull request titles, and checks that
#  - the summary's Title line is exactly one valid table row (3 unescaped pipes
#    are not allowed beyond the two cell delimiters),
#  - the title never reaches stdout (no workflow command can be injected),
#  - the run still succeeds.
# Local use: .github/scripts/test-resolve-pr.sh
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
sha=0123456789abcdef0123456789abcdef01234567
base=89abcdef0123456789abcdef0123456789abcdef

mkdir -p "$tmp/bin"
cat >"$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
# Fake gh: serves canned JSON from $STUB_DIR.
args="$*"
case "$args" in
  "api repos/wso2-open-operations/cs-tools") echo '{"full_name":"wso2-open-operations/cs-tools"}' ;;
  "api repos/wso2-open-operations/cs-tools/pulls/7") cat "$STUB_DIR/pr.json" ;;
  api\ --paginate*) printf 'a/b.go\n' ;;
  *) echo "stub gh: unexpected call: $args" >&2; exit 1 ;;
esac
STUB
chmod +x "$tmp/bin/gh"

fails=0
n=0
run_case() {
  local label="$1" title="$2"
  n=$((n + 1))
  jq -n --arg t "$title" --arg h "$sha" --arg b "$base" \
    '{title:$t,state:"closed",merged:false,draft:false,mergeable:null,merge_commit_sha:null,
      changed_files:1,user:{login:"jane-doe"},base:{ref:"main",sha:$b},head:{sha:$h}}' >"$tmp/pr.json"
  : >"$tmp/summary"
  local out rc=0
  out="$(STUB_DIR="$tmp" PATH="$tmp/bin:$PATH" PR_INPUT=7 COMPONENTS=openapi \
    GITHUB_OUTPUT="$tmp/output" GITHUB_STEP_SUMMARY="$tmp/summary" \
    bash "$here/resolve-pr.sh" 2>&1)" || rc=$?
  local row problems=""
  row="$(grep -c '^| Title | ' "$tmp/summary" || true)"
  [ "$rc" -eq 0 ] || problems="$problems exit=$rc;"
  [ "$row" = 1 ] || problems="$problems title-rows=$row;"
  # Table rows directly after the Title row must still be the Author row.
  grep -A1 '^| Title | ' "$tmp/summary" | tail -1 | grep -q '^| Author | ' || problems="$problems row-not-single-line;"
  # Unescaped pipes in the Title row: exactly 3 (leading, middle, trailing).
  local cell unesc
  cell="$(grep '^| Title | ' "$tmp/summary")"
  unesc="$(printf '%s' "$cell" | sed -e 's/\\\\/@@/g' -e 's/\\|//g' | tr -cd '|' | wc -c | tr -d ' ')"
  [ "$unesc" = 3 ] || problems="$problems unescaped-pipes=$unesc;"
  # No unescaped HTML tag opener or backtick in the cell.
  printf '%s' "$cell" | sed -e 's/\\\\/@@/g' -e 's/\\[<`]//g' | grep -q '[<`]' && problems="$problems raw-html-or-backtick;"
  # Title text must not appear on stdout at all.
  case "$out" in *"::set-output"* | *"::error::"*"$title"* | *"<script>"*) problems="$problems title-on-stdout;" ;; esac
  if [ -n "$title" ] && printf '%s' "$out" | grep -qF -- "$title"; then problems="$problems title-on-stdout;"; fi
  if [ -n "$problems" ]; then
    fails=$((fails + 1)); printf 'FAIL %-14s%s\n' "$label" "$problems"
  else
    printf 'ok   %-14s %s\n' "$label" "$cell"
  fi
}

run_case plain 'Fix login redirect'
run_case pipe 'fix | auth'
run_case pipes 'a || b | c |'
run_case backslash-pipe 'x \| y'
run_case trailing-bs 'ends with backslash \'
run_case backticks 'use `code` and ``x``'
run_case set-output '::set-output name=x::y'
run_case error-cmd '::error::pwned'
run_case script '<script>alert(1)</script>'
run_case entity '&amp; &lt;b&gt;'
run_case subshell '$(id) `id` ${HOME}'
run_case link '[click](https://example.com) ![img](x)'
run_case newline $'line one\nline two\n| Fake | row |'
run_case cr $'a\r\nb\rc'
run_case tab-ctrl $'a\tb\x01c\x1b[31m'
run_case emphasis '*bold* _it_ ~~del~~ # head ! $x$'
run_case unicode 'Café 日本語 🚀 naïve'
run_case long "$(printf 'x%.0s' $(seq 1 5000))"
run_case long-pipes "$(printf '|%.0s' $(seq 1 3000))"
run_case empty ''

printf '\n%s cases, %s failed\n' "$n" "$fails"
[ "$fails" -eq 0 ]
