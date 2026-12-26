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

# Fast tier of the pull request gate for one webapp: runs only the unit tests
# related to the source files the pull request changed.
#
# Run from the webapp directory. Environment:
#   APP            webapp name (key into RELATED_FILES)
#   RELATED_FILES  JSON object: webapp name -> list of changed files, relative
#                  to the webapp directory, all under src/. It comes from the
#                  gate's classifier, not from git state in this job.
#   RESULTS        directory for reports and logs
#   BASELINES      .github/scripts/webapp-tests of the suite checkout
#
# `vitest related <files> --run` follows the import graph from the given
# files to the test files that (transitively) import them, and runs those.
# A changed test file is related to itself. When there is no file to hand
# over, or no test imports the changed files, no test runs and the summary
# says so: that is a pass for this tier, and the full tier (the whole suite)
# is what covers the rest.
#
# The runner does not follow an import with a query suffix ("./x.css?raw"),
# so query_importers.py first adds the files that import a changed file that
# way. If that search is not reliable (a source file cannot be read), the
# whole unit test suite runs here instead of a related subset. Failures are judged with the same known-failures
# list as the full suite. Skipped tests are not checked here.
set -u

list="$RESULTS/related-files.nul"
note="$RESULTS/related-note.md"

# Validate the list: fail closed on anything that is not a plain existing
# file under src/ of this webapp.
python3 - "$list" <<'PY' || exit 1
import json, os, sys
app = os.environ["APP"]
try:
    data = json.loads(os.environ.get("RELATED_FILES") or "{}")
except ValueError:
    sys.exit("related_files is not JSON")
if not isinstance(data, dict):
    sys.exit("related_files must be a JSON object")
files = data.get(app, [])
if not isinstance(files, list) or not all(isinstance(f, str) for f in files):
    sys.exit("related_files entries must be lists of strings")
root = os.path.realpath(".")
ok = []
for f in files:
    parts = f.split("/")
    bad = (not f.startswith("src/") or ".." in parts or "" in parts
           or any(ord(ch) < 32 for ch in f) or os.path.islink(f) or not os.path.isfile(f)
           or not os.path.realpath(f).startswith(root + os.sep))
    if bad:
        sys.exit("a related file is not a plain existing file under src/ of this webapp; refusing to guess")
    ok.append(f)
with open(sys.argv[1], "wb") as out:
    out.write(b"".join(f.encode("utf-8", "surrogateescape") + b"\0" for f in ok))
PY

count=$(tr -cd '\0' < "$list" | wc -c | tr -d ' ')
if [ "$count" = "0" ]; then
  echo "No changed file under src/ maps to tests: no unit test runs in the fast tier."
  printf 'Related unit tests: none run. No changed file under `src/` maps to tests.\n' > "$note"
  printf '{"changed": 0, "test_files": 0, "passed": 0, "failed": 0, "skipped": 0}\n' > "$RESULTS/related-summary.json"
  exit 0
fi

here=$(cd "$(dirname "$0")" && pwd)
mode=related
python3 "$here/query_importers.py" --files-from "$list" --out "$RESULTS/related-files-all.nul"
case $? in
  0) list="$RESULTS/related-files-all.nul" ;;
  2) mode=all ;;
  *) echo "the importer search failed"; exit 1 ;;
esac

rm -f "$RESULTS/related.json"
if [ "$mode" = all ]; then
  echo "The importer search is not reliable for this change: running the whole unit test suite."
  pnpm exec vitest run \
    --reporter=default --reporter=json --outputFile.json="$RESULTS/related.json" \
    2>&1 | tee "$RESULTS/related.log"
  code=${PIPESTATUS[0]}
else
  xargs -0 pnpm exec vitest related --run --passWithNoTests \
    --reporter=default --reporter=json --outputFile.json="$RESULTS/related.json" \
    < "$list" 2>&1 | tee "$RESULTS/related.log"
  code=${PIPESTATUS[0]}
fi

# How many test files did the import graph reach?
python3 - "$RESULTS/related.json" "$count" "$note" "$RESULTS/related-summary.json" "$RESULTS/related-tests.txt" \
  > "$RESULTS/related-count" <<'PY'
import json, os, re, sys
report, changed, note, summary, listing = sys.argv[1:6]
try:
    d = json.load(open(report))
    files = d["testResults"]
except (OSError, ValueError, KeyError):
    print("unreadable")
    sys.exit(0)
cwd = os.getcwd() + "/"
names = sorted(f["name"].replace(cwd, "") for f in files)
counts = {"changed": int(changed), "test_files": len(names),
          "passed": d.get("numPassedTests", 0), "failed": d.get("numFailedTests", 0),
          "skipped": d.get("numPendingTests", 0) + d.get("numTodoTests", 0)}
json.dump(counts, open(summary, "w"))
with open(listing, "w") as f:
    f.write("\n".join(names) + ("\n" if names else ""))
def esc(t):
    t = re.sub(r"[\x00-\x1f\x7f]", " ", t)
    return t.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;").replace("`", "'")
with open(note, "w") as f:
    if not names:
        f.write(f"Related unit tests: none run. No test imports the {changed} changed source file(s).\n")
    else:
        f.write(f"Related unit tests: {len(names)} test file(s) reached from {changed} changed source file(s); "
                f"{counts['passed']} passed, {counts['failed']} failed, {counts['skipped']} skipped.\n\n")
        f.write("<details><summary>Test files run</summary>\n\n")
        for n in names[:200]:
            f.write(f"- {esc(n)}\n")
        if len(names) > 200:
            f.write(f"- and {len(names) - 200} more\n")
        f.write("\n</details>\n")
print(len(names))
PY
ran=$(cat "$RESULTS/related-count")

if [ "$ran" = "0" ] && [ "$code" -eq 0 ]; then
  echo "No test imports the changed files: no unit test ran in the fast tier."
  exit 0
fi

# Same judge and known-failures list as the full suite. It also fails on an
# unreadable report, on unhandled errors and on an unexplained non-zero exit.
python3 "$BASELINES/check-baseline.py" tests "$RESULTS/related.json" "$BASELINES/known-failures/$APP.txt" \
  --exit-code "$code" --log "$RESULTS/related.log"
