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
"""Unit tests for classify.py.

Run from the repository root:
  python3 -m unittest discover -s .github/scripts/pr-gate -p 'test_*.py' -v
"""
import json
import os
import subprocess
import sys
import tempfile
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)

import classify as c  # noqa: E402

# A small tree shaped like the repository: the entity service, a backend with
# tests, a database-backed backend, a module without tests, two webapps.
TREE = [
    "entity-service/go.mod",
    "entity-service/internal/handler/case.go",
    "entity-service/internal/handler/case_test.go",
    "entity-service/internal/repository/case.go",
    "entity-service/migrations/0001_init.up.sql",
    "entity-service/openapi.yaml",
    "apps/csm-portal/backend/go.mod",
    "apps/csm-portal/backend/internal/handler/h.go",
    "apps/csm-portal/backend/internal/handler/h_test.go",
    "apps/csm-portal/backend/internal/middleware/auth.go",
    "apps/csm-portal/backend/openapi.yaml",
    "apps/git-internals-dashboard/backend/go.mod",
    "apps/git-internals-dashboard/backend/internal/db/db.go",
    "apps/git-internals-dashboard/backend/internal/db/db_test.go",
    "integrations/sre-alert-core-service/go.mod",
    "integrations/sre-alert-core-service/internal/muterule/sync_test.go",
    "integrations/csm-ai-integration-service/go.mod",
    "integrations/csm-ai-integration-service/internal/catalogue/catalogue.go",
    "integrations/csm-ai-integration-service/internal/catalogue/catalogue.md",
    "integrations/csm-ai-integration-service/internal/catalogue/catalogue_test.go",
    "integrations/csm-notification-service/go.mod",
    "integrations/csm-notification-service/internal/paging/config_test.go",
    "scripts/csm-compose/mock-oidc/go.mod",
    "scripts/csm-compose/mock-oidc/main.go",
    "apps/csm-portal/webapp/package.json",
    "apps/csm-portal/webapp/src/App.tsx",
    "apps/csm-portal/webapp/src/utils/formatBytes.ts",
    "apps/csm-portal/webapp/src/utils/formatBytes.test.ts",
    "apps/csm-portal/webapp/src/vitest.setup.ts",
    "apps/csm-portal/webapp/src/utils/resolveRelativeDatePlaceholder.parity.test.ts",
    "entity-service/internal/service/testdata/relative_date_parity.json",
    "apps/csm-portal/webapp/public/favicon.svg",
    "apps/csm-portal/webapp/eslint.config.js",
    "apps/customer-portal/webapp/package.json",
    "apps/customer-portal/webapp/src/App.tsx",
    "apps/knowledge-portal/webapp/src/App.tsx",
    "README.md",
]


def run(changed, base="dev-app-csm-portal", labels=()):
    return c.classify(list(changed), TREE, base, list(labels))


def fast_dirs(outputs):
    return [m["dir"] for m in outputs["go_fast_matrix"]["include"]]


class GlobTest(unittest.TestCase):
    def test_single_star_stays_in_one_segment(self):
        self.assertTrue(c.matches("apps/csm-portal/webapp/package.json", "apps/*/webapp/package.json"))
        self.assertFalse(c.matches("apps/a/b/webapp/package.json", "apps/*/webapp/package.json"))

    def test_double_star_slash_matches_zero_directories(self):
        self.assertTrue(c.matches("go.mod", "**/go.mod"))
        self.assertTrue(c.matches("a/b/go.mod", "**/go.mod"))
        self.assertFalse(c.matches("a/b/go.modx", "**/go.mod"))

    def test_trailing_double_star_matches_any_depth(self):
        self.assertTrue(c.matches("entity-service/migrations/a/b.sql", "entity-service/migrations/**"))
        self.assertFalse(c.matches("entity-service/migrationsX/b.sql", "entity-service/migrations/**"))

    def test_dot_is_literal(self):
        self.assertFalse(c.matches("a/goXmod", "**/go.mod"))


class ModuleDiscoveryTest(unittest.TestCase):
    def test_modules_and_test_presence(self):
        mods = c.discover_modules(TREE)
        self.assertEqual(mods["entity-service"], True)
        self.assertEqual(mods["scripts/csm-compose/mock-oidc"], False)
        self.assertNotIn("apps/csm-portal/webapp", mods)

    def test_nearest_module_wins(self):
        mods = {"a", "a/b", "."}
        self.assertEqual(c.owning_module("a/b/x.go", mods), "a/b")
        self.assertEqual(c.owning_module("a/x.go", mods), "a")
        self.assertEqual(c.owning_module("z/x.go", mods), ".")
        self.assertIsNone(c.owning_module("z/x.go", {"a"}))

    def test_prefix_is_a_directory_boundary(self):
        self.assertIsNone(c.owning_module("entity-service-old/x.go", {"entity-service"}))

    def test_skipped_directories_hold_no_module_and_no_tests(self):
        tree = ["a/go.mod", "a/x.go", "a/testdata/fix/go.mod", "a/testdata/fix/x_test.go",
                "a/vendor/v/go.mod", "a/vendor/v/v_test.go", "a/node_modules/n/go.mod",
                "b/go.mod", "b/testdata/b_test.go"]
        self.assertEqual(c.discover_modules(tree), {"a": False, "b": False})
        # A changed file under such a directory belongs to the enclosing module.
        out, _ = c.classify(["a/testdata/fix/x_test.go"], tree, "dev-app-csm-portal", [])
        self.assertEqual(fast_dirs(out), ["a"])

    def test_skip_dirs_equal_the_full_suite_discovery(self):
        import ast
        import re as _re
        with open(os.path.join(HERE, "..", "go-tests", "discover-modules.py")) as f:
            src = f.read()
        m = _re.search(r"^SKIP_DIRS = (\{.*\})$", src, _re.M)
        self.assertIsNotNone(m, "SKIP_DIRS not found in discover-modules.py")
        self.assertEqual(set(ast.literal_eval(m.group(1))), set(c.SKIP_DIRS))

    def test_agrees_with_full_suite_discovery_on_a_hostile_tree(self):
        files = ["a/go.mod", "a/x_test.go", "a/testdata/fix/go.mod", "a/testdata/fix/y_test.go",
                 "a/sub/go.mod", "a/sub/z.go", "b/go.mod", "b/vendor/v/go.mod", "b/vendor/v/v_test.go",
                 "c/node_modules/n/go.mod", "c/node_modules/n/n_test.go", "d/go.mod", "d/testdata/d_test.go",
                 "entity-service/go.mod", "entity-service/e_test.go"]
        with tempfile.TemporaryDirectory() as d:
            for f in files:
                os.makedirs(os.path.dirname(os.path.join(d, f)), exist_ok=True)
                open(os.path.join(d, f), "w").close()
            res = subprocess.run(
                [sys.executable, os.path.join(HERE, "..", "go-tests", "discover-modules.py"), d, "entity-service"],
                capture_output=True, text=True, check=True)
        theirs = sorted(m["dir"] for m in json.loads(res.stdout)["include"])
        ours = sorted(m for m, has_tests in c.discover_modules(files).items()
                      if has_tests and m != c.ENTITY_SERVICE)
        self.assertEqual(ours, theirs)
        self.assertEqual(ours, ["a"])

    def test_agrees_with_full_suite_discovery_on_this_repository(self):
        root = os.path.abspath(os.path.join(HERE, "..", "..", ".."))
        if not os.path.exists(os.path.join(root, "entity-service", "go.mod")):
            self.skipTest("not a full checkout")
        listed = subprocess.run(["git", "-C", root, "ls-files", "-z"], capture_output=True)
        if listed.returncode != 0:
            self.skipTest("git not available")
        tree = [p for p in listed.stdout.decode("utf-8", "surrogateescape").split("\0") if p]
        res = subprocess.run(
            [sys.executable, os.path.join(HERE, "..", "go-tests", "discover-modules.py"), root, "entity-service"],
            capture_output=True, text=True, check=True)
        theirs = sorted(m["dir"] for m in json.loads(res.stdout)["include"])
        mods = c.discover_modules(tree)
        ours = sorted(m for m, has_tests in mods.items() if has_tests and m != c.ENTITY_SERVICE)
        self.assertEqual(ours, theirs)
        # The rule tables are shared by main and the integration branch, and
        # a module can exist on only one of them. So a single missing reader
        # is tolerated (classify skips it with a note), but a row that has
        # gone dead fails: its pattern matches no file, or none of its
        # readers exists.
        for pattern, readers in c.CROSS_MODULE_READERS:
            self.assertTrue(any(c.matches(p, pattern) for p in tree), f"{pattern}: matches no file")
            self.assertTrue(any(m in mods for m in readers), f"{pattern}: no reader module exists")
        # Risky patterns that name a directory or a file of this repository
        # must still match something. Generic and preventive patterns (a
        # config file no webapp has today) are exempt.
        preventive = {"apps/*/webapp/vitest.config.*"}
        for pattern, _ in c.RISKY_PATHS:
            if pattern in preventive:
                continue
            self.assertTrue(any(c.matches(p, pattern) for p in tree), f"risky path {pattern}: matches no file")
        for name, prefix in c.WEBAPPS.items():
            self.assertTrue(any(p.startswith(prefix) for p in tree), f"webapp {name}: directory is gone")
        # Every webapp reader row: the file read, the webapp and each reading
        # test exist here.
        tree_set = set(tree)
        for pattern, app, tests in c.CROSS_WEBAPP_READERS:
            self.assertIn(app, c.WEBAPPS, pattern)
            self.assertTrue(any(c.matches(p, pattern) for p in tree), f"{pattern}: matches no file")
            for t in tests:
                self.assertIn(c.WEBAPPS[app] + t, tree_set, f"{pattern}: reading test is gone")

    def test_unusual_module_directory_is_refused(self):
        with self.assertRaises(ValueError):
            c.classify([], ["bad dir;x/go.mod"], "dev-app-csm-portal", [])


class TierTest(unittest.TestCase):
    def test_docs_only_runs_nothing(self):
        out, why = run(["README.md", "entity-service/docs/design.md", ".github/workflows/README-pr-test-suite.md"])
        self.assertFalse(any(v for k, v in out.items() if k.startswith("run_")))
        self.assertFalse(out["full_tier"])
        self.assertTrue(why["nothing"])
        self.assertEqual(why["ignored"], 3)

    def test_empty_change_runs_nothing(self):
        out, why = run([])
        self.assertTrue(why["nothing"])

    def test_unrelated_path_runs_nothing(self):
        out, why = run(["apps/knowledge-portal/webapp/src/App.tsx", "docker-compose.yml"])
        self.assertTrue(why["nothing"])
        self.assertEqual(why["unowned"], 2)

    def test_plain_go_change_is_fast_only(self):
        out, _ = run(["entity-service/internal/handler/case.go"])
        self.assertTrue(out["run_go_fast"])
        self.assertEqual(fast_dirs(out), ["entity-service"])
        self.assertFalse(out["run_entity_service"])
        self.assertFalse(out["run_go_services"])
        self.assertFalse(out["run_webapps"])
        self.assertFalse(out["run_openapi"])
        self.assertFalse(out["full_tier"])

    def test_fast_matrix_names_match_the_full_suite(self):
        out, _ = run(["apps/csm-portal/backend/internal/handler/h.go"])
        self.assertEqual(out["go_fast_matrix"]["include"],
                         [{"name": "apps-csm-portal-backend", "dir": "apps/csm-portal/backend"}])

    def test_one_line_migration_is_full_for_entity_service_only(self):
        out, why = run(["entity-service/migrations/0002_x.up.sql", "apps/csm-portal/backend/internal/handler/h.go"])
        self.assertTrue(out["run_entity_service"])
        self.assertFalse(out["run_go_services"])
        self.assertEqual(fast_dirs(out), ["apps/csm-portal/backend"])
        self.assertTrue(out["full_tier"])
        row = next(r for r in why["rows"] if r[0].startswith("Entity service"))
        self.assertIn("database migration", row[2])

    def test_entity_service_risky_directories(self):
        for path in ("entity-service/internal/repository/case.go",
                     "entity-service/internal/auth/validator.go",
                     "entity-service/internal/server/routes.go",
                     "entity-service/internal/db/postgres.go",
                     "entity-service/go.mod", "entity-service/go.sum"):
            out, _ = run([path])
            self.assertTrue(out["run_entity_service"], path)
            self.assertFalse(out["run_go_fast"], path)

    def test_risky_path_in_other_module_runs_that_module_in_full(self):
        out, _ = run(["apps/git-internals-dashboard/backend/internal/db/db.go"])
        self.assertTrue(out["run_go_services"])
        self.assertEqual(out["go_services_modules"], ["apps/git-internals-dashboard/backend"])
        self.assertFalse(out["run_go_fast"])
        self.assertFalse(out["run_entity_service"])

    def test_backend_auth_middleware_is_risky(self):
        out, _ = run(["apps/csm-portal/backend/internal/middleware/auth.go"])
        self.assertEqual(out["go_services_modules"], ["apps/csm-portal/backend"])

    def test_go_mod_of_module_without_tests_stays_fast(self):
        out, _ = run(["scripts/csm-compose/mock-oidc/go.mod"])
        self.assertFalse(out["run_go_services"])
        self.assertEqual(fast_dirs(out), ["scripts/csm-compose/mock-oidc"])

    def test_base_branch_does_not_select_a_tier(self):
        for changed in (["entity-service/internal/handler/case.go"],
                        ["apps/csm-portal/webapp/src/App.tsx"],
                        ["apps/csm-portal/backend/internal/handler/h.go", "entity-service/openapi.yaml"]):
            on_main, _ = run(changed, base="main")
            on_dev, _ = run(changed, base="dev-app-csm-portal")
            self.assertEqual(on_main, on_dev, changed)
            self.assertFalse(on_main["full_tier"], changed)

    def test_plain_go_change_into_main_is_fast_only(self):
        out, _ = run(["entity-service/internal/handler/case.go"], base="main")
        self.assertEqual(fast_dirs(out), ["entity-service"])
        self.assertFalse(out["run_entity_service"])
        self.assertFalse(out["run_go_services"])

    def test_release_pull_request_into_main_is_full_through_its_risky_paths(self):
        out, why = run(["entity-service/migrations/0002_x.up.sql",
                        "entity-service/internal/handler/case.go",
                        "apps/csm-portal/backend/internal/middleware/auth.go",
                        "apps/csm-portal/webapp/pnpm-lock.yaml",
                        "apps/customer-portal/webapp/src/App.tsx"], base="main")
        self.assertTrue(out["run_entity_service"])
        self.assertEqual(out["go_services_modules"], ["apps/csm-portal/backend"])
        self.assertEqual(out["webapp_fast_apps"], ["customer-portal"])
        self.assertFalse(out["run_go_fast"])
        self.assertNotIn("base branch is", c.render_summary(why))

    def test_base_main_docs_only_runs_nothing(self):
        _, why = run(["README.md"], base="main")
        self.assertTrue(why["nothing"])

    def test_label_runs_everything_even_for_docs(self):
        out, why = run(["README.md"], labels=["App/CSM Portal", "full-suite"])
        self.assertTrue(out["run_entity_service"])
        self.assertTrue(out["run_go_services"])
        self.assertEqual(out["go_services_modules"], [])  # empty filter: every module
        self.assertEqual(out["webapp_apps"], ["csm-portal", "customer-portal"])
        self.assertEqual(out["webapp_fast_apps"], [])
        self.assertEqual(out["webapp_related_files"], {})
        self.assertTrue(out["run_openapi"])
        self.assertFalse(out["run_go_fast"])
        self.assertIn("label `full-suite`", why["rows"][1][2])

    def test_other_labels_change_nothing(self):
        out, _ = run(["README.md"], labels=["full-suite-please", "Full-Suite"])
        self.assertFalse(out["full_tier"])

    def test_label_leaves_touched_module_without_tests_to_fast(self):
        out, _ = run(["scripts/csm-compose/mock-oidc/main.go"], labels=["full-suite"])
        self.assertEqual(fast_dirs(out), ["scripts/csm-compose/mock-oidc"])

    def test_ci_change_runs_everything(self):
        for path in (".github/workflows/pr-gate.yml", ".github/scripts/go-tests/skip-allowlists/x.txt"):
            out, why = run([path])
            self.assertTrue(out["run_entity_service"], path)
            self.assertTrue(out["run_go_services"], path)
            self.assertEqual(out["webapp_fast_apps"], [], path)
            self.assertEqual(out["webapp_apps"], ["csm-portal", "customer-portal"], path)
            self.assertTrue(out["run_openapi"], path)
            self.assertIn("CI workflows", why["rows"][1][2])

    def test_issue_template_is_ignored(self):
        _, why = run([".github/ISSUE_TEMPLATE/bug_report.yml"])
        self.assertTrue(why["nothing"])

    def test_webapp_source_change_is_fast_with_related_files(self):
        out, why = run(["apps/csm-portal/webapp/src/utils/formatBytes.ts",
                        "apps/csm-portal/webapp/src/App.tsx"])
        self.assertTrue(out["run_webapps"])
        self.assertEqual(out["webapp_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_related_files"],
                         {"csm-portal": ["src/App.tsx", "src/utils/formatBytes.ts"]})
        self.assertFalse(out["run_go_fast"])
        self.assertFalse(out["full_tier"])
        self.assertIn("related to 2 changed source file", why["rows"][-2][2])

    def test_changed_test_file_is_itself_a_related_file(self):
        out, _ = run(["apps/csm-portal/webapp/src/utils/formatBytes.test.ts"])
        self.assertEqual(out["webapp_related_files"], {"csm-portal": ["src/utils/formatBytes.test.ts"]})

    def test_deleted_webapp_source_file_is_not_handed_to_the_runner(self):
        out, why = run(["apps/csm-portal/webapp/src/removed.ts"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_related_files"], {"csm-portal": []})
        self.assertIn("no unit tests", why["rows"][-2][2])

    def test_webapp_change_outside_src_runs_no_tests_and_says_so(self):
        out, why = run(["apps/csm-portal/webapp/public/favicon.svg",
                        "apps/csm-portal/webapp/eslint.config.js"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_related_files"], {"csm-portal": []})
        self.assertIn("no unit tests", c.render_summary(why))

    def test_webapp_tiers_are_decided_per_webapp(self):
        out, _ = run(["apps/customer-portal/webapp/pnpm-lock.yaml",
                      "apps/csm-portal/webapp/src/App.tsx"])
        self.assertEqual(out["webapp_apps"], ["csm-portal", "customer-portal"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_related_files"], {"csm-portal": ["src/App.tsx"]})
        self.assertTrue(out["full_tier"])

    def test_webapp_dependency_change_is_full(self):
        out, why = run(["apps/customer-portal/webapp/pnpm-lock.yaml"])
        self.assertEqual(out["webapp_apps"], ["customer-portal"])
        self.assertEqual(out["webapp_fast_apps"], [])
        self.assertIn("webapp dependency change", why["rows"][-2][2])

    def test_webapp_test_setup_change_is_full(self):
        out, _ = run(["apps/csm-portal/webapp/src/vitest.setup.ts"])
        self.assertEqual(out["webapp_fast_apps"], [])
        self.assertTrue(out["full_tier"])

    def test_webapp_into_main_is_fast(self):
        out, _ = run(["apps/csm-portal/webapp/src/App.tsx"], base="main")
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertFalse(out["full_tier"])

    def test_many_changed_webapp_source_files_run_the_full_tier(self):
        n = c.WEBAPP_RELATED_MAX_FILES
        files = [f"apps/csm-portal/webapp/src/gen/f{i}.ts" for i in range(n + 1)]
        out, why = c.classify(files, TREE + files, "dev-app-csm-portal", [])
        self.assertEqual(out["webapp_fast_apps"], [])
        self.assertIn(f"more than {n}", why["rows"][-2][2])
        out, _ = c.classify(files[:n], TREE + files, "dev-app-csm-portal", [])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(len(out["webapp_related_files"]["csm-portal"]), n)

    def test_related_file_names_survive_the_output_format(self):
        odd = "apps/csm-portal/webapp/src/pages/[id] page.tsx"
        out, _ = c.classify([odd], TREE + [odd], "dev-app-csm-portal", [])
        line = next(l for l in c.format_outputs(out).splitlines() if l.startswith("webapp_related_files="))
        self.assertEqual(json.loads(line.split("=", 1)[1]), {"csm-portal": ["src/pages/[id] page.tsx"]})

    def test_spec_change_runs_openapi_and_its_owning_module(self):
        out, _ = run(["apps/git-internals-dashboard/backend/openapi.yaml"])
        self.assertTrue(out["run_openapi"])
        self.assertEqual(fast_dirs(out), ["apps/git-internals-dashboard/backend"])
        self.assertFalse(out["full_tier"])

    def test_entity_service_spec_also_selects_the_modules_whose_tests_read_it(self):
        out, _ = run(["entity-service/openapi.yaml"])
        self.assertTrue(out["run_openapi"])
        self.assertEqual(fast_dirs(out), ["apps/csm-portal/backend", "entity-service",
                                          "integrations/sre-alert-core-service"])
        self.assertFalse(out["run_entity_service"])

    PARITY_TEST = "src/utils/resolveRelativeDatePlaceholder.parity.test.ts"
    PARITY_FIXTURE = "entity-service/internal/service/testdata/relative_date_parity.json"

    def test_parity_fixture_runs_the_webapp_parity_test(self):
        out, why = run([self.PARITY_FIXTURE])
        self.assertEqual(out["webapp_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_related_files"], {"csm-portal": [self.PARITY_TEST]})
        self.assertIn("apps/csm-portal/backend", fast_dirs(out))
        self.assertNotIn("no unit tests", c.render_summary(why))

    def test_reader_tests_are_merged_with_changed_webapp_sources_without_duplicates(self):
        out, _ = run([self.PARITY_FIXTURE,
                      "apps/csm-portal/webapp/src/App.tsx",
                      "apps/csm-portal/webapp/" + self.PARITY_TEST])
        self.assertEqual(out["webapp_related_files"],
                         {"csm-portal": sorted(["src/App.tsx", self.PARITY_TEST])})

    def test_webapp_reader_never_ends_as_a_fast_tier_with_nothing_to_run(self):
        # The listed test is gone from the tree: full tier, not an empty list.
        tree = [p for p in TREE if not p.endswith(self.PARITY_TEST)]
        out, why = c.classify([self.PARITY_FIXTURE], tree, "main", [])
        self.assertEqual(out["webapp_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_fast_apps"], [])
        self.assertTrue(out["full_tier"])
        self.assertIn("CROSS_WEBAPP_READERS", c.render_summary(why))
        for pattern, app, _ in c.CROSS_WEBAPP_READERS:
            path = next(p for p in TREE if c.matches(p, pattern))
            out, _ = run([path])
            self.assertIn(app, out["webapp_apps"], pattern)
            if app in out["webapp_fast_apps"]:
                self.assertTrue(out["webapp_related_files"][app], pattern)

    def test_entity_service_spec_with_the_label_runs_everything_in_full(self):
        out, _ = run(["entity-service/openapi.yaml"], labels=["full-suite"])
        self.assertTrue(out["run_entity_service"])
        self.assertEqual(out["go_services_modules"], [])
        self.assertFalse(out["run_go_fast"])

    def test_markdown_embedded_in_a_go_module_touches_it_and_its_reader(self):
        out, why = run(["integrations/csm-ai-integration-service/internal/catalogue/catalogue.md"])
        self.assertEqual(fast_dirs(out), ["apps/csm-portal/backend",
                                          "integrations/csm-ai-integration-service"])
        self.assertEqual(why["ignored"], 0)

    def test_other_markdown_inside_a_component_touches_it(self):
        out, _ = run(["entity-service/review.md"])
        self.assertEqual(fast_dirs(out), ["entity-service"])
        out, _ = run(["apps/csm-portal/webapp/src/features/help/content/overview.md"])
        self.assertEqual(out["webapp_apps"], ["csm-portal"])

    def test_only_the_narrow_documentation_set_is_ignored(self):
        for path in ("README.md", "pull_request_template.md", "entity-service/README.md",
                     "entity-service/CLAUDE.md", "entity-service/docs/a/b.md",
                     ".github/workflows/README-pr-test-suite.md", "apps/csm-portal/webapp/README.md"):
            _, why = run([path])
            self.assertEqual(why["ignored"], 1, path)
            self.assertTrue(why["nothing"], path)
        # Not Markdown: a file under docs/ is not ignored.
        out, _ = run(["entity-service/docs/gen.go"])
        self.assertEqual(fast_dirs(out), ["entity-service"])

    def test_webapp_file_read_by_a_backend_test_touches_both(self):
        out, _ = run(["apps/csm-portal/webapp/src/features/csm-cases/utils/githubIssueOptions.json"])
        self.assertEqual(out["webapp_apps"], ["csm-portal"])
        self.assertEqual(out["webapp_fast_apps"], ["csm-portal"])
        self.assertEqual(fast_dirs(out), ["apps/csm-portal/backend"])

    def test_scheduler_contract_fixture_touches_the_entity_service(self):
        contract = "operations/csm-scheduled-tasks/internal/acp/testdata/contract/"
        tree = TREE + ["operations/csm-scheduled-tasks/go.mod",
                       "operations/csm-scheduled-tasks/internal/acp/wire_test.go"]
        for name in ("requests.json", "responses.json", "project_types.json"):
            out, _ = c.classify([contract + name], tree, "main", [])
            self.assertEqual(fast_dirs(out), ["entity-service", "operations/csm-scheduled-tasks"], name)

    def test_unowned_fixture_read_by_a_module_touches_the_reader(self):
        out, why = run(["scripts/csm-compose/paging-alert.minimal.yaml"])
        self.assertEqual(fast_dirs(out), ["integrations/csm-notification-service"])
        self.assertEqual(why["unowned"], 0)

    def test_unowned_risky_fixture_passes_its_risk_to_the_reader(self):
        out, why = run(["scripts/csm-compose/seed-entity-service.sql"])
        self.assertTrue(out["run_entity_service"])
        self.assertEqual(why["risky_unowned"], [])

    def test_reader_missing_from_the_tree_is_not_selected(self):
        tree = [p for p in TREE if not p.startswith("integrations/sre-alert-core-service/")]
        out, why = c.classify(["entity-service/openapi.yaml"], tree, "dev-app-csm-portal", [])
        self.assertEqual(fast_dirs(out), ["apps/csm-portal/backend", "entity-service"])
        self.assertEqual(why["missing_readers"], ["integrations/sre-alert-core-service"])
        self.assertIn("not in this tree (skipped)", c.render_summary(why))

    def test_no_note_when_every_reader_is_present(self):
        _, why = run(["entity-service/openapi.yaml"])
        self.assertEqual(why["missing_readers"], [])
        self.assertNotIn("not in this tree", c.render_summary(why))

    def test_sql_outside_tested_components_is_reported_not_run(self):
        out, why = run(["scripts/csm-compose/fixtures/seed.sql"])
        self.assertTrue(why["nothing"])
        self.assertEqual(why["risky_unowned"], [("scripts/csm-compose/fixtures/seed.sql", "SQL file")])

    def test_deleted_module_file_maps_to_nothing(self):
        out, why = run(["integrations/removed-service/main.go"])
        self.assertTrue(why["nothing"])


class OutputTest(unittest.TestCase):
    def test_output_format(self):
        out, _ = run(["entity-service/internal/handler/case.go"])
        text = c.format_outputs(out)
        self.assertIn("run_go_fast=true\n", text)
        self.assertIn('go_fast_matrix={"include":[{"name":"entity-service","dir":"entity-service"}]}\n', text)
        self.assertIn("go_services_modules=[]\n", text)
        for line in text.splitlines():
            self.assertRegex(line, r"^[a-z_]+=\S")

    def test_summary_escapes_hostile_file_names(self):
        hostile = "scripts/x|y<img src=a>\n::error::boom.sql"
        _, why = run([hostile])
        text = c.render_summary(why)
        self.assertNotIn("<img", text)
        self.assertNotIn("\n::error::", text)
        self.assertIn("x\\|y", text)

    def test_summary_says_when_nothing_runs(self):
        _, why = run(["README.md"])
        self.assertIn("No tier runs", c.render_summary(why))

    def test_cli_writes_outputs_and_summary_and_keeps_file_names_off_stdout(self):
        with tempfile.TemporaryDirectory() as d:
            changed, tree = os.path.join(d, "changed"), os.path.join(d, "tree")
            hostile = "entity-service/internal/handler/::error::x.go"
            with open(changed, "wb") as f:
                f.write(hostile.encode() + b"\0")
            with open(tree, "wb") as f:
                f.write(b"\0".join(p.encode() for p in TREE) + b"\0")
            env = dict(os.environ, GITHUB_OUTPUT=os.path.join(d, "out"), GITHUB_STEP_SUMMARY=os.path.join(d, "sum"))
            res = subprocess.run(
                [sys.executable, os.path.join(HERE, "classify.py"), "--changed-from", changed,
                 "--tree-from", tree, "--base-ref", "dev-app-csm-portal", "--labels-json", '["x"]'],
                env=env, capture_output=True, text=True, check=True)
            self.assertNotIn("::error::", res.stdout)
            self.assertTrue(json.loads(res.stdout)["run_go_fast"])
            with open(env["GITHUB_OUTPUT"]) as f:
                self.assertIn("run_go_fast=true", f.read())
            with open(env["GITHUB_STEP_SUMMARY"]) as f:
                self.assertIn("what runs and why", f.read())

    def test_cli_rejects_labels_that_are_not_a_list(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "empty")
            open(p, "wb").close()
            res = subprocess.run(
                [sys.executable, os.path.join(HERE, "classify.py"), "--changed-from", p, "--tree-from", p,
                 "--base-ref", "main", "--labels-json", '{"a":1}'], capture_output=True, text=True)
            self.assertNotEqual(res.returncode, 0)


if __name__ == "__main__":
    unittest.main()
