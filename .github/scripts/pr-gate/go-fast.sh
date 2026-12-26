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

# Fast tier of the pull request gate for one Go module: build, vet, and the
# tests that need no database or other external service.
# Usage: go-fast.sh <name> <module-dir> <out-dir>
#
# <module-dir> is relative to $PR_ROOT (default: the current directory).
# <name> is the module dir with "/" replaced by "-", as in the full suite.
#
# No database variable is set here, so tests that need one skip themselves.
# Unlike the full suite (go-tests/run-module.sh and the entity-service
# workflow), skips are counted and reported but never fail the run: the
# strict skip allow-lists only make sense when the database is there. The
# full tier is what proves those tests.
#
# The known-failures lists of the full suite are honoured, so the two tiers
# agree on which tests are excluded as debt.
set -u

name=$1 dir=$2 out=$3
here=$(cd "$(dirname "$0")" && pwd)
scripts=$(cd "$here/.." && pwd)
mkdir -p "$out"
json="$out/go-test.json"
: > "$json"
build=pass vet=pass tests=pass
cd "${PR_ROOT:-.}/$dir" || exit 2

go build ./... 2>&1 | tee "$out/build.log"
[ "${PIPESTATUS[0]}" -eq 0 ] || build=fail

go vet ./... 2>&1 | tee "$out/vet.log"
[ "${PIPESTATUS[0]}" -eq 0 ] || vet=fail

if [ "$name" = entity-service ]; then
  kf="$scripts/entity-service/known-failures.txt"
else
  kf="$scripts/go-tests/known-failures/$name.txt"
fi
skip_args=()
if [ -f "$kf" ]; then
  exclude=$(grep -Ev '^[[:space:]]*(#|$)' "$kf" | sed 's/[[:space:]]*|.*$//' | paste -sd'|' - || true)
  if [ -n "$exclude" ]; then skip_args=(-skip "^Test(${exclude})\$"); fi
fi

if [ "$build" = pass ]; then
  go test -json -count=1 ${skip_args[@]+"${skip_args[@]}"} ./... > "$json" 2> "$out/test-stderr.log" || tests=fail
else
  tests=skipped-build-failed
fi

# Reuses the full suite's reader to print the output of failed tests. The
# allow-everything list means a skip is never an error in this tier.
printf '.*\n' > "$out/allow-all-skips.txt"
python3 "$scripts/go-tests/check-skips.py" "$json" "$out/allow-all-skips.txt" "$(go list -m)" 2>&1 \
  | grep -v '^warning: allowlist entry matched no skip' | tee "$out/check-skips.log"
if [ "$tests" = fail ]; then tail -n 40 "$out/test-stderr.log"; fi

python3 "$scripts/go-tests/summarize-result.py" "$name" "$dir" "$build" "$vet" "$tests" "$json" > "$out/result.json"
cat "$out/result.json"

if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  python3 - "$out/result.json" >> "$GITHUB_STEP_SUMMARY" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
print(f"### Go fast tier: `{r['name']}`\n")
print("| Build | Vet | Tests | Passed | Failed | Skipped (no database or service) |")
print("|---|---|---|---|---|---|")
print(f"| {r['build']} | {r['vet']} | {r['tests']} | {r['passed']} | {r['failed']} | {r['skipped']} |")
print("\nSkips do not fail this tier. Tests that need a database only run in the full tier.")
PY
fi

[ "$build" = pass ] && [ "$vet" = pass ] && [ "$tests" = pass ]
