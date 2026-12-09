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
# Builds, vets and tests one Go module and writes <out-dir>/result.json.
#
# Usage: run-module.sh <name> <module-dir> <out-dir>
#
# This script and the lists below come from the trusted suite checkout.
# <module-dir> is relative to $PR_ROOT (default: the current directory), the
# checkout of the code under test.
#
# Allow-list:     .github/scripts/go-tests/skip-allowlists/<name>.txt
# Known failures: .github/scripts/go-tests/known-failures/<name>.txt
# Extra go test flags: .github/scripts/go-tests/test-flags/<name>.txt (one line).
# All are optional; a missing file means an empty list. Exits non-zero when
# build, vet, a test, or the skip check fails; always writes result.json first.
set -u

name=$1 dir=$2 out=$3
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
json="$out/go-test.json"
: > "$json"
build=pass vet=pass tests=pass
cd "${PR_ROOT:-.}/$dir" || exit 2

go build ./... 2>&1 | tee "$out/build.log"
[ "${PIPESTATUS[0]}" -eq 0 ] || build=fail

go vet ./... 2>&1 | tee "$out/vet.log"
[ "${PIPESTATUS[0]}" -eq 0 ] || vet=fail

# Known failures are excluded with -skip. The lists are debt: do not add to
# them to get a PR green.
skip_args=()
kf="$here/known-failures/$name.txt"
if [ -f "$kf" ]; then
  exclude=$(grep -Ev '^[[:space:]]*(#|$)' "$kf" | sed 's/[[:space:]]*|.*$//' | paste -sd'|' - || true)
  if [ -n "$exclude" ]; then skip_args=(-skip "^Test(${exclude})\$"); fi
fi

# Extra `go test` flags for a module (e.g. -p 1 when packages share a database).
extra=()
tf="$here/test-flags/$name.txt"
if [ -f "$tf" ]; then read -r -a extra < <(grep -Ev '^[[:space:]]*(#|$)' "$tf" | head -1); fi

if [ "$build" = pass ]; then
  go test -json -count=1 ${extra[@]+"${extra[@]}"} ${skip_args[@]+"${skip_args[@]}"} ./... > "$json" 2> "$out/test-stderr.log" || tests=fail
else
  tests=skipped-build-failed
fi

al="$here/skip-allowlists/$name.txt"
[ -f "$al" ] || al=/dev/null
python3 "$here/check-skips.py" "$json" "$al" "$(go list -m)" 2>&1 | tee "$out/check-skips.log"
[ "${PIPESTATUS[0]}" -eq 0 ] || tests=fail

python3 "$here/summarize-result.py" "$name" "$dir" "$build" "$vet" "$tests" "$json" > "$out/result.json"
cat "$out/result.json"
[ "$build" = pass ] && [ "$vet" = pass ] && [ "$tests" = pass ]
