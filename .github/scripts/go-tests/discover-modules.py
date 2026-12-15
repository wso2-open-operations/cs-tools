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
"""Prints a JSON matrix of the Go modules to test, discovered from the tree.

A module is every directory holding a go.mod that also has at least one
_test.go file somewhere under it (not counting nested modules). Modules listed
in EXCLUDE are owned by another workflow. Output: {"include":[{"name","dir","postgres"}]},
where name is the module dir with "/" replaced by "-" ("root-module" for a go.mod
at the root, whose dir is ".") (it names the per-module
allow-list and known-failures files) and postgres says whether to start a
Postgres 18 container for the leg.

Usage: discover-modules.py [pr-root] [excluded-dir ...]

pr-root is the tree under test. This script lives in the trusted suite checkout;
the services/ scripts (which decide the postgres flag) are read from beside it,
never from pr-root.
"""
import json
import os
import sys

root = os.path.abspath(sys.argv[1] if len(sys.argv) > 1 else ".")
exclude = set(sys.argv[2:]) or {"entity-service"}
HERE = os.path.dirname(os.path.abspath(__file__))
ROOT_NAME = "root-module"
SKIP_DIRS = {".git", "node_modules", "vendor", "testdata"}

mods = []
for dirpath, dirs, files in os.walk(root):
    dirs[:] = [d for d in dirs if d not in SKIP_DIRS]
    if "go.mod" in files:
        mods.append(os.path.relpath(dirpath, root))
mods = sorted(mods)

include = []
for m in mods:
    if m in exclude:
        continue
    # The root module (".") has every other module nested inside it.
    nested = [o for o in mods if o != m and (m == "." or o.startswith(m + "/"))]
    has_tests = False
    for dirpath, dirs, files in os.walk(os.path.join(root, m)):
        dirs[:] = [d for d in dirs if d not in SKIP_DIRS]
        rel = os.path.relpath(dirpath, root)
        if any(rel == n or rel.startswith(n + "/") for n in nested):
            dirs[:] = []
            continue
        if any(f.endswith("_test.go") for f in files):
            has_tests = True
            break
    if has_tests:
        # The root module has no directory name to derive one from.
        name = ROOT_NAME if m == "." else m.replace("/", "-")
        # A module whose tests need Postgres has a services/<name>.sh that
        # prepares the database; its presence turns the container on.
        pg = os.path.exists(os.path.join(HERE, "services", name + ".sh"))
        include.append({"name": name, "dir": m, "postgres": pg})

print(json.dumps({"include": include}))
