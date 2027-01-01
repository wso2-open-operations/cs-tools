#!/usr/bin/env python3
# Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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
"""Checks on the reusable workflows (_pr-*.yml) that the callers rely on.

Run from the repository root:
  python3 -m unittest discover -s .github/scripts/pr-gate -p 'test_*.py' -v
"""
import glob
import os
import re
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
WORKFLOWS = os.path.join(HERE, "..", "..", "workflows")


class ReusableWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.texts = {}
        for path in sorted(glob.glob(os.path.join(WORKFLOWS, "_pr-*.yml"))):
            with open(path, encoding="utf-8") as f:
                self.texts[os.path.basename(path)] = f.read()
        self.assertEqual(len(self.texts), 4)

    def test_artifact_names_are_unique_per_tested_commit(self):
        # The nightly run calls each workflow once per commit in one run, and
        # an artifact name can be used only once in a run.
        for name, text in self.texts.items():
            steps = re.findall(r"uses: actions/(?:up|down)load-artifact@.*\n\s+with:\n\s+(.*)", text)
            self.assertEqual(len(steps), len(re.findall(r"load-artifact@", text)), name)
            self.assertTrue(steps, name)
            for step in steps:
                self.assertRegex(step, r"^(name|pattern): .*\$\{\{ inputs\.ref \}\}", name)

    def test_callers_do_not_cancel_each_other(self):
        for name, text in self.texts.items():
            group = re.search(r"^concurrency:\n  group: (.*)$", text, re.M)
            self.assertIsNotNone(group, name)
            self.assertIn("${{ github.workflow }}", group.group(1), name)
            self.assertIn("${{ inputs.ref }}", group.group(1), name)


if __name__ == "__main__":
    unittest.main()
