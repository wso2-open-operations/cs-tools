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
"""Unit tests for query_importers.py.

Run from the repository root:
  python3 -m unittest discover -s .github/scripts/pr-gate -p 'test_*.py' -v
"""
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import query_importers as q  # noqa: E402


def find(changed, files):
    return q.find_query_importers(changed, sorted(files), lambda p: files[p])


class QueryImporterTest(unittest.TestCase):
    def test_stylesheet_read_raw_by_a_test(self):
        # The case from review: the page imports the stylesheet plainly (the
        # runner follows that), the contrast test reads it with ?raw (the
        # runner does not).
        files = {
            "src/features/csm-team-schedule/vacColourContrast.test.ts":
                'import css from "./teamSchedule.css?raw";\n',
            "src/features/csm-team-schedule/pages/CsmTeamSchedulePage.tsx":
                'import "../teamSchedule.css";\n',
        }
        importers, unreadable = find(["src/features/csm-team-schedule/teamSchedule.css"], files)
        self.assertEqual(importers, ["src/features/csm-team-schedule/vacColourContrast.test.ts"])
        self.assertEqual(unreadable, [])

    def test_markdown_read_raw_by_a_module(self):
        files = {
            "src/features/help/utils/helpContent.ts":
                "import overview from '../content/overview.md?raw';\nimport s from '../content/support.md?raw';\n",
            "src/features/help/utils/helpContent.test.ts": 'import { pages } from "./helpContent";\n',
        }
        importers, _ = find(["src/features/help/content/overview.md"], files)
        self.assertEqual(importers, ["src/features/help/utils/helpContent.ts"])

    def test_any_query_suffix_counts(self):
        for suffix in ("?raw", "?url", "?inline", "?worker&inline", "?react"):
            files = {"src/a/user.ts": f'import x from "./icon.svg{suffix}";\n'}
            importers, _ = find(["src/a/icon.svg"], files)
            self.assertEqual(importers, ["src/a/user.ts"], suffix)

    def test_file_name_with_spaces(self):
        for name in ("overview.md", "release notes.md"):
            files = {"src/a/help.ts": f'import a from "../x";\nimport x from "./{name}?raw";\n'}
            self.assertEqual(find([f"src/a/{name}"], files)[0], ["src/a/help.ts"], name)

    def test_plain_import_is_left_to_the_runner(self):
        files = {"src/a/user.ts": 'import "./style.css";\nconst u = "/api/x?y=1";\n'}
        self.assertEqual(find(["src/a/style.css"], files)[0], [])

    def test_relative_specifier_must_resolve_to_the_changed_file(self):
        files = {"src/b/user.ts": 'import x from "./style.css?raw";\n'}
        self.assertEqual(find(["src/a/style.css"], files)[0], [])

    def test_aliased_specifier_matches_on_its_trailing_path(self):
        files = {
            "src/x/one.ts": 'import a from "@features/help/content/overview.md?raw";\n',
            "src/x/two.ts": 'import a from "@features/other/overview.md?raw";\n',
        }
        importers, _ = find(["src/features/help/content/overview.md"], files)
        self.assertEqual(importers, ["src/x/one.ts"])

    def test_dynamic_import_with_a_query(self):
        files = {"src/a/lazy.ts": "const m = await import(`./data.json?raw`);\n"}
        self.assertEqual(find(["src/a/data.json"], files)[0], ["src/a/lazy.ts"])

    def test_glob_import_matches_by_file_name(self):
        files = {
            "src/a/all.ts": 'const pages = import.meta.glob("../content/*.md", { query: "?raw" });\n',
            "src/a/none.ts": 'const pages = import.meta.glob("../content/*.txt");\n',
        }
        self.assertEqual(find(["src/content/x.md"], files)[0], ["src/a/all.ts"])

    def test_changed_file_is_not_its_own_importer(self):
        files = {"src/a/t.test.ts": 'import x from "./t.test.ts?raw";\n'}
        self.assertEqual(find(["src/a/t.test.ts"], files)[0], [])

    def test_unreadable_source_is_reported(self):
        def read(path):
            if path == "src/bad.ts":
                raise UnicodeDecodeError("utf-8", b"\xff", 0, 1, "bad")
            return ""
        importers, unreadable = q.find_query_importers(["src/a.css"], ["src/bad.ts", "src/ok.ts"], read)
        self.assertEqual(unreadable, ["src/bad.ts"])

    def test_cli_appends_importers_and_fails_closed_on_unreadable_source(self):
        with tempfile.TemporaryDirectory() as d:
            os.makedirs(os.path.join(d, "src", "f"))
            os.makedirs(os.path.join(d, "src", "node_modules", "p"))
            with open(os.path.join(d, "src", "f", "c.test.ts"), "w") as f:
                f.write('import css from "./c.css?raw";\n')
            with open(os.path.join(d, "src", "node_modules", "p", "i.ts"), "w") as f:
                f.write('import css from "../../f/c.css?raw";\n')
            open(os.path.join(d, "src", "f", "c.css"), "w").close()
            with open(os.path.join(d, "in"), "wb") as f:
                f.write(b"src/f/c.css\0")
            cmd = [sys.executable, os.path.join(HERE, "query_importers.py"), "--files-from", "in", "--out", "out"]
            res = subprocess.run(cmd, cwd=d, capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            with open(os.path.join(d, "out"), "rb") as f:
                self.assertEqual(f.read(), b"src/f/c.css\0src/f/c.test.ts\0")
            self.assertNotIn("c.test.ts", res.stdout)
            with open(os.path.join(d, "src", "f", "bad.ts"), "wb") as f:
                f.write(b"\xff\xfe\x00bad")
            res = subprocess.run(cmd, cwd=d, capture_output=True, text=True)
            self.assertEqual(res.returncode, 2)

    def test_finds_the_real_importers_in_this_repository(self):
        webapp = os.path.abspath(os.path.join(HERE, "..", "..", "..", "apps", "csm-portal", "webapp"))
        page = "src/features/help/content/overview.md"
        if not os.path.exists(os.path.join(webapp, page)):
            self.skipTest("not a full checkout, or the file moved")
        cwd = os.getcwd()
        os.chdir(webapp)
        try:
            def read(path):
                with open(path, encoding="utf-8") as f:
                    return f.read()
            importers, unreadable = q.find_query_importers([page], q.list_sources("src"), read)
        finally:
            os.chdir(cwd)
        self.assertEqual(unreadable, [])
        self.assertIn("src/features/help/utils/helpContent.ts", importers)


if __name__ == "__main__":
    unittest.main()
