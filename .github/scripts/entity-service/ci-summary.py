#!/usr/bin/env python3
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
"""Markdown summaries for the entity-service PR workflow.

  ci-summary.py tests <go-test.json> <check-skips.out>
      Pass / fail / skip counts from `go test -json`, plus the check-skips
      verdict. Counts cover tests and subtests as Go reports them.
  ci-summary.py migrations <report.tsv>
      Migration health from apply-migrations.sh's report: how many files
      failed and the first error line of each. Informational.

Markdown goes to stdout. Python 3 standard library only.
"""
import json
import sys


def tests(json_path, check_path):
    counts = {"pass": 0, "fail": 0, "skip": 0}
    pkg_fail = 0
    with open(json_path) as f:
        for raw in f:
            try:
                ev = json.loads(raw)
            except ValueError:
                continue
            act = ev.get("Action")
            if ev.get("Test"):
                if act in counts:
                    counts[act] += 1
            elif act == "fail":
                pkg_fail += 1
    try:
        check = open(check_path).read().strip().splitlines()
    except OSError:
        check = []
    unexpected = [l for l in check if l.startswith("  ") and not l.startswith("    ")]
    print("### Go tests (real PostgreSQL 18)\n")
    print("| Passed | Failed | Skipped | Packages failed | Unlisted skips |")
    print("|---|---|---|---|---|")
    print(f"| {counts['pass']} | {counts['fail']} | {counts['skip']} | {pkg_fail} | {len(unexpected)} |\n")
    print("Tests listed in `known-failures.txt` (suite-owned) are excluded and not "
          "counted. Every skip must be listed in `skip-allowlist.txt`; an unlisted skip fails the job.\n")
    if unexpected:
        print("Unlisted skips:\n")
        for l in unexpected[:30]:
            print(f"- `{l.strip()}`")
        print()


def migrations(report_path):
    rows = [l.rstrip("\n").split("\t", 2) for l in open(report_path) if l.strip()]
    fails = [r for r in rows if r[0] == "FAIL"]
    print("### Migration health (informational, does not fail the job)\n")
    print(f"**{len(fails)} of {len(rows)} migration files failed** when applied one by one, "
          "in canonical order, to an empty database.\n")
    if fails:
        print("| Migration | First error line |")
        print("|---|---|")
        for _, name, msg in fails:
            print(f"| `{name}` | {msg.replace('|', '/')[:200]} |")
        print()


if __name__ == "__main__":
    if len(sys.argv) == 4 and sys.argv[1] == "tests":
        tests(sys.argv[2], sys.argv[3])
    elif len(sys.argv) == 3 and sys.argv[1] == "migrations":
        migrations(sys.argv[2])
    else:
        sys.exit(__doc__)
