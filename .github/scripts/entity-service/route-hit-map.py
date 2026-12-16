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
# under the License.
"""Static route hit map for entity-service. STATIC ESTIMATE, not coverage.

Extracts every route registered with mux.HandleFunc("METHOD /path", handler)
(or mux.Handle) from the non-test Go files under internal/ and cmd/, then
counts, for each route, the test files that mention it:

  * path match: the test file contains the route path as a literal, with each
    {param} segment matching any text ("/cases/{id}/x" matches "/cases/%s/x",
    "/cases/abc/x" and "/cases/{id}/x"). The HTTP method is not compared.
  * handler match: the test file mentions the handler's method name as a whole
    word (for "caseHandler.Get" that is "Get"). Short or shared names inflate
    this count; the column handler_name_shared marks names used by more than
    one route.

A route with zero mentions of either kind has no test file that so much as
names it. A route with mentions may still be untested (a mention is not an
assertion), and a route reached through a helper that builds the path at run
time looks untouched. Use it to find where to look, not as a coverage number.
Real coverage needs `go test -coverprofile`, which this does not run.

Test files are "integration" when their name contains "integration" or they
read a *_TEST_DSN / *_TEST_DATABASE_URL / *_TEST_PG_DSN variable; all others
are "unit".

Usage: route-hit-map.py [--root DIR] [--csv FILE] [--md FILE]
  --root  entity-service module directory (required; this script lives in the
          suite checkout and scans the module under test)
  --csv   write the per-route table here (default: route-hit-map.csv)
  --md    write the Markdown summary here (default: route-hit-map.md)
Python 3 standard library only.
"""
import argparse
import csv
import os
import re
import sys
from collections import Counter

# mux.HandleFunc("GET /path", <expr>)  /  mux.Handle("GET /path", <expr>)
REG = re.compile(r'\.Handle(?:Func)?\(\s*"(?:([A-Z]+)\s+)?(/[^"\s]*)"\s*,\s*([^\n]*)')
IDENT_CHAIN = re.compile(r'[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)+')
INTEGRATION_ENV = re.compile(r'_TEST_(?:DSN|DATABASE_URL|PG_DSN)')


def read(path):
    with open(path, encoding="utf-8", errors="replace") as f:
        return f.read()


def go_files(root, subdirs):
    for sub in subdirs:
        for dirpath, _, names in os.walk(os.path.join(root, sub)):
            for n in names:
                if n.endswith(".go"):
                    yield os.path.join(dirpath, n)


def extract_routes(root):
    routes = {}  # (method, path) -> (handler expression, source file:line)
    for p in go_files(root, ["internal", "cmd"]):
        if p.endswith("_test.go"):
            continue
        for lineno, line in enumerate(read(p).splitlines(), 1):
            if line.lstrip().startswith("//"):
                continue
            m = REG.search(line)
            if not m:
                continue
            method, path, expr = m.group(1) or "ANY", m.group(2), m.group(3)
            chains = IDENT_CHAIN.findall(expr)
            # handler = last selector of the last identifier chain in the
            # expression ("serviceOnly(svc, h.Check))" -> "Check"); a bare
            # function reference ("handler.HealthCheck") works the same.
            handler = chains[-1].split(".")[-1] if chains else ""
            key = (method, path)
            routes.setdefault(key, (handler, f"{os.path.relpath(p, root)}:{lineno}"))
    return routes


def path_regex(path):
    parts = []
    for seg in path.split("/")[1:]:
        if seg.startswith("{") and seg.endswith("...}"):
            parts.append(r".+")
        elif seg.startswith("{") and seg.endswith("}"):
            parts.append(r"[^/\"'`\s]+")
        else:
            parts.append(re.escape(seg))
    # Whole path, ending at a character that cannot continue a path segment.
    return re.compile("/" + "/".join(parts) + r"(?![A-Za-z0-9_\-/{%])")


def main():
    here = os.path.dirname(os.path.abspath(__file__))
    ap = argparse.ArgumentParser(description="Static route hit map (estimate).")
    ap.add_argument("--root", required=True, help="entity-service module directory to scan")
    ap.add_argument("--csv", default="route-hit-map.csv")
    ap.add_argument("--md", default="route-hit-map.md")
    a = ap.parse_args()

    routes = extract_routes(a.root)
    if not routes:
        sys.exit("no routes found: wrong --root?")

    tests = {}  # relpath -> (text, is_integration)
    for p in go_files(a.root, ["internal", "cmd"]):
        if p.endswith("_test.go"):
            text = read(p)
            rel = os.path.relpath(p, a.root)
            tests[rel] = (text, "integration" in os.path.basename(p).lower() or bool(INTEGRATION_ENV.search(text)))

    handler_use = Counter(h for h, _ in routes.values() if h)
    handler_rx = {h: re.compile(r"\b" + re.escape(h) + r"\b") for h in handler_use}

    rows = []
    for (method, path), (handler, src) in sorted(routes.items(), key=lambda kv: (kv[0][1], kv[0][0])):
        prx = path_regex(path)
        pu = pi = hu = hi = 0
        files = set()
        for rel, (text, integ) in tests.items():
            by_path = bool(prx.search(text))
            by_handler = bool(handler) and bool(handler_rx[handler].search(text))
            if by_path:
                pi, pu = pi + integ, pu + (not integ)
            if by_handler:
                hi, hu = hi + integ, hu + (not integ)
            if by_path or by_handler:
                files.add(rel)
        rows.append({
            "method": method, "path": path, "handler": handler,
            "handler_name_shared": "yes" if handler_use[handler] > 1 else "no",
            "path_unit_files": pu, "path_integration_files": pi,
            "handler_unit_files": hu, "handler_integration_files": hi,
            "distinct_test_files": len(files), "registered_at": src,
        })

    with open(a.csv, "w", newline="") as f:
        w = csv.DictWriter(f, fieldnames=list(rows[0]))
        w.writeheader()
        w.writerows(rows)

    total = len(rows)
    zero = [r for r in rows if r["distinct_test_files"] == 0]
    zero_path = [r for r in rows if r["path_unit_files"] + r["path_integration_files"] == 0]
    with open(a.md, "w") as f:
        f.write("### Route hit map (static estimate, not coverage)\n\n")
        f.write("| Measure | Count |\n|---|---|\n")
        f.write(f"| Routes registered (method + path) | {total} |\n")
        f.write(f"| Test files scanned | {len(tests)} |\n")
        f.write(f"| Routes with **zero** test mentions (path or handler name) | **{len(zero)}** |\n")
        f.write(f"| Routes whose path literal appears in no test file | {len(zero_path)} |\n\n")
        f.write("Static text search over route registrations and `_test.go` files. A mention is "
                "not an assertion, and paths built at run time are invisible, so read this as a "
                "pointer to where to look. Full per-route table: `route-hit-map.csv` artifact.\n")
        if zero:
            f.write("\nRoutes with zero test mentions (first 40):\n\n")
            for r in zero[:40]:
                f.write(f"- `{r['method']} {r['path']}` (handler `{r['handler']}`)\n")
            if len(zero) > 40:
                f.write(f"- ... and {len(zero) - 40} more in the CSV\n")
    print(f"routes: {total}, zero mentions: {len(zero)}, path literal unmentioned: {len(zero_path)}")


if __name__ == "__main__":
    main()
