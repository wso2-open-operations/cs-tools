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
"""Prints a one-line JSON result for a module from its `go test -json` output.

Usage: summarize-result.py <name> <dir> <build> <vet> <tests> <go-test-json>
"""
import json
import sys

name, d, build, vet, tests, path = sys.argv[1:7]
passed = failed = skipped = 0
try:
    with open(path) as f:
        for raw in f:
            try:
                ev = json.loads(raw)
            except ValueError:
                continue
            if not ev.get("Test"):
                continue
            a = ev["Action"]
            if a == "pass":
                passed += 1
            elif a == "fail":
                failed += 1
            elif a == "skip":
                skipped += 1
except OSError:
    pass
print(json.dumps({"name": name, "dir": d, "build": build, "vet": vet, "tests": tests,
                  "passed": passed, "failed": failed, "skipped": skipped}))
