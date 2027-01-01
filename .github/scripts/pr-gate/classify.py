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
"""Decides which tiers of the pull request gate run, from the changed paths.

Tiering is by path and risk, never by diff size: a one-line change to a
migration or to token validation is the risky kind.

Usage:
  classify.py --changed-from <file> --tree-from <file> --base-ref <branch>
              [--labels-json '<json array of label names>']

  --changed-from  NUL-separated changed paths (old and new path of a rename).
  --tree-from     NUL-separated list of every file in the tree under test. Go
                  modules are discovered from it (a directory with a go.mod).

Writes the job outputs to $GITHUB_OUTPUT and a human explanation to
$GITHUB_STEP_SUMMARY when those variables are set, and prints the outputs as
JSON on stdout. Changed file names are untrusted: they never reach stdout
(the runner reads workflow commands from it) and are escaped in the summary.

Everything a maintainer is likely to tune is in the RULES section below.
"""
import argparse
import json
import os
import re
import sys

# ---------------------------------------------------------------------------
# RULES. This is the one place to change what the gate runs.
# Pattern syntax: "*" matches within one path segment, "**" matches across
# segments, "**/" also matches no directory at all ("**/go.mod" matches
# "go.mod" and "a/b/go.mod").
# ---------------------------------------------------------------------------

# A pull request carrying this label runs the full tier for every component,
# touched or not.
FULL_LABEL = "full-suite"

# The base branch does NOT select a tier. The gate lives on main, where most
# pull requests land, so "base is main means full tier" would run the whole
# suite for every one-line pull request. A release pull request from the
# integration branch reaches the full tier through its risky paths, and the
# nightly run covers both branches in full.

# Paths that never start a tier on their own. Deliberately narrow: Markdown
# is NOT ignored in general, because some of it is compiled in (a catalogue
# embedded with go:embed, webapp help pages) or read by tests. Any other
# Markdown file inside a Go module or a tested webapp touches that component.
IGNORED_PATHS = (
    "*.md",  # repository root only: README, issue and pull request templates
    "**/README.md",
    "**/CLAUDE.md",
    "**/docs/**/*.md",
    ".github/**/*.md",
    "**/LICENSE",
    "**/.gitignore",
    ".github/ISSUE_TEMPLATE/**",
)

# A change here alters how every pull request is judged, so every component
# runs its full tier. (Markdown under .github/ is ignored above.)
CI_PATHS = (
    ".github/workflows/**",
    ".github/scripts/**",
)

# Risky paths: (pattern, why). A match runs the full tier of the component
# that owns the file. A match outside every tested component runs nothing and
# is reported as such in the summary.
RISKY_PATHS = (
    # Schema and data access of the system of record.
    ("entity-service/migrations/**", "database migration"),
    ("entity-service/internal/repository/**", "data access layer (SQL)"),
    ("entity-service/internal/db/**", "database connection and migration runner"),
    ("entity-service/queries/**", "SQL queries"),
    ("entity-service/sqlc.yaml", "SQL code generation config"),
    # Authentication, identity and route wiring.
    ("entity-service/internal/auth/**", "token validation"),
    ("entity-service/internal/middleware/**", "request middleware (identity propagation)"),
    ("entity-service/internal/server/**", "route wiring and access guards"),
    ("**/internal/auth/**", "authentication"),
    ("apps/*/backend/internal/middleware/**", "backend auth and access middleware"),
    # Other database-backed Go modules.
    ("apps/git-internals-dashboard/backend/migrations/**", "database migration"),
    ("apps/git-internals-dashboard/backend/internal/db/**", "data access layer"),
    ("apps/today-i-learned/backend/internal/store/**", "data access layer"),
    ("integrations/sre-alert-core-service/internal/postgres/**", "data access layer"),
    ("integrations/sre-alert-core-service/internal/store/**", "data access layer"),
    ("integrations/sre-alert-core-service/internal/pglock/**", "database locking"),
    ("integrations/sre-alert-ingestion-service/internal/postgres/**", "data access layer"),
    ("**/*.sql", "SQL file"),
    # Dependencies.
    ("**/go.mod", "Go dependency change"),
    ("**/go.sum", "Go dependency change"),
    ("apps/*/webapp/package.json", "webapp dependency or script change"),
    ("apps/*/webapp/pnpm-lock.yaml", "webapp dependency change"),
    ("apps/*/webapp/pnpm-workspace.yaml", "webapp dependency change"),
    ("apps/*/webapp/vite.config.*", "webapp build config"),
    ("apps/*/webapp/tsconfig*.json", "webapp compiler config"),
    # Test harness: these are not imported by any test, so "related tests"
    # would find nothing for them.
    ("apps/*/webapp/vitest.config.*", "webapp test config"),
    ("apps/*/webapp/src/vitest.setup.*", "webapp test setup"),
)

# Webapps the suite knows how to test (they have baseline lists under
# .github/scripts/webapp-tests/). name -> path prefix.
WEBAPPS = {
    "csm-portal": "apps/csm-portal/webapp/",
    "customer-portal": "apps/customer-portal/webapp/",
}

# Webapp fast tier: only the unit tests related to the changed source files
# run (the test runner follows imports from these files to the tests). Only
# files under this directory of the webapp are handed over.
WEBAPP_SOURCE_DIR = "src/"

# Above this many changed source files in one webapp the related set is close
# to the whole suite, so the webapp runs its full tier instead.
WEBAPP_RELATED_MAX_FILES = 40

# The Go module with its own Postgres-backed workflow.
ENTITY_SERVICE = "entity-service"

# Files that tests of ANOTHER Go module read from disk: (pattern, modules
# whose tests read it). A match touches those modules as well as the file's
# own component, so a contract or fixture change cannot skip the tests that
# pin it. A file with no owning component (a compose fixture) passes its risk
# on to the readers. Found by searching the tests for "../" paths that leave
# their module; add a row when a test starts reading a file of another module.
CROSS_MODULE_READERS = (
    ("entity-service/openapi.yaml",
     ("apps/csm-portal/backend", "integrations/sre-alert-core-service")),
    ("entity-service/internal/service/testdata/**",
     ("apps/csm-portal/backend", "operations/csm-scheduled-tasks")),
    ("entity-service/internal/handler/schedule_reminder_handler.go",
     ("operations/csm-scheduled-tasks",)),
    ("operations/csm-scheduled-tasks/internal/acp/testdata/contract/**",
     ("entity-service",)),
    ("integrations/csm-ai-integration-service/internal/catalogue/**",
     ("apps/csm-portal/backend",)),
    ("apps/csm-portal/webapp/src/features/csm-cases/utils/githubIssueOptions.json",
     ("apps/csm-portal/backend",)),
    ("scripts/csm-compose/paging-alert*.yaml",
     ("integrations/csm-notification-service",)),
    ("scripts/csm-compose/seed-entity-service.sql",
     ("entity-service",)),
)

# Files outside a tested webapp that the webapp's unit tests read from disk
# (a parity fixture, or a contract test importing a Go source or a spec):
# (pattern, webapp, test files relative to the webapp). A match
# touches the webapp and hands those test files to the related-tests run
# (a test file handed to the runner runs itself). If none of the listed test
# files exists any more, the webapp runs its full tier: a fast tier with
# nothing to run must never be the outcome for these files. Found by
# resolving every "../" path in both webapps' sources; the customer portal
# has none in its unit tests.
CROSS_WEBAPP_READERS = (
    ("entity-service/internal/service/testdata/relative_date_parity.json", "csm-portal",
     ("src/utils/resolveRelativeDatePlaceholder.parity.test.ts",)),
)

# Directories that never hold a module or count towards "has tests". Must
# stay equal to SKIP_DIRS in go-tests/discover-modules.py (a unit test checks
# it), so this script and the full suite agree on what a module is.
SKIP_DIRS = frozenset({".git", "node_modules", "vendor", "testdata"})

OPENAPI_PATHS = ("**/*openapi*.yaml", "**/*openapi*.yml")

# ---------------------------------------------------------------------------
# End of RULES.
# ---------------------------------------------------------------------------

SAFE_DIR = re.compile(r"[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*")


def glob_to_regex(pattern):
    out, i = [], 0
    while i < len(pattern):
        if pattern.startswith("**/", i):
            out.append("(?:.*/)?")
            i += 3
        elif pattern.startswith("**", i):
            out.append(".*")
            i += 2
        elif pattern[i] == "*":
            out.append("[^/]*")
            i += 1
        else:
            out.append(re.escape(pattern[i]))
            i += 1
    return re.compile("".join(out))


_CACHE = {}


def matches(path, pattern):
    rx = _CACHE.get(pattern)
    if rx is None:
        rx = _CACHE[pattern] = glob_to_regex(pattern)
    return rx.fullmatch(path) is not None


def matches_any(path, patterns):
    return any(matches(path, p) for p in patterns)


def module_name(module_dir):
    """Same naming as go-tests/discover-modules.py."""
    return "root-module" if module_dir == "." else module_dir.replace("/", "-")


def owning_module(path, modules):
    """The nearest enclosing Go module directory of a path, or None."""
    best = None
    for m in modules:
        if m == "." or path.startswith(m + "/"):
            if best is None or (m != "." and (best == "." or len(m) > len(best))):
                best = m
    return best


def in_skipped_dir(path):
    return any(seg in SKIP_DIRS for seg in path.split("/")[:-1])


def discover_modules(tree):
    """Returns {module_dir: has_tests} for the tree under test.

    Same rules as go-tests/discover-modules.py: a go.mod under a SKIP_DIRS
    directory is not a module, and a _test.go under one does not count.
    """
    tree = [p for p in tree if not in_skipped_dir(p)]
    modules = set()
    for p in tree:
        if p == "go.mod":
            modules.add(".")
        elif p.endswith("/go.mod"):
            modules.add(p[: -len("/go.mod")])
    has_tests = dict.fromkeys(modules, False)
    for p in tree:
        if p.endswith("_test.go"):
            m = owning_module(p, modules)
            if m is not None:
                has_tests[m] = True
    return has_tests


def classify(changed, tree, base_ref, labels):
    """Pure decision function. Returns (outputs, explanation)."""
    modules = discover_modules(tree)
    for m in modules:
        if not SAFE_DIR.fullmatch(m):
            raise ValueError("refusing a Go module directory with unusual characters")

    label_full = FULL_LABEL in labels
    ci_changed = False

    touched_modules = set()  # module dirs
    touched_webapps = set()  # webapp names
    webapp_sources = {}  # webapp name -> changed source files that still exist
    webapp_reader_lost = {}  # webapp name -> why its reader tests cannot be run
    tree_set = set(tree)
    openapi = False
    risky_modules = {}  # module dir -> first reason
    risky_webapps = {}  # webapp name -> first reason
    risky_unowned = []  # (path, reason) with no tested component
    missing_readers = set()  # reader modules named in the table, absent here
    ignored = unowned = 0

    for path in changed:
        if matches_any(path, IGNORED_PATHS):
            ignored += 1
            continue
        if matches_any(path, CI_PATHS):
            ci_changed = True
            continue

        is_spec = matches_any(path, OPENAPI_PATHS)
        if is_spec:
            openapi = True

        # The owning component. A spec touches its module too: route and
        # contract tests read it.
        webapp = next((n for n, prefix in WEBAPPS.items() if path.startswith(prefix)), None)
        module = None if webapp else owning_module(path, modules)
        # Modules whose tests read this file from outside their own tree.
        named = {m for pat, mods in CROSS_MODULE_READERS if matches(path, pat) for m in mods}
        readers = sorted(m for m in named if m in modules and m != module)
        # A reader that does not exist on this branch is skipped, with a note
        # in the summary: the table is shared by main and the integration
        # branch, and a module can exist on only one of them.
        missing_readers.update(m for m in named if m not in modules)
        reason = next((why for pat, why in RISKY_PATHS if matches(path, pat)), None)

        # Webapps whose unit tests read this file from outside their tree.
        webapp_readers = False
        for pat, app, test_files in CROSS_WEBAPP_READERS:
            if app == webapp or not matches(path, pat):
                continue
            webapp_readers = True
            touched_webapps.add(app)
            present = [t for t in test_files if WEBAPPS[app] + t in tree_set]
            if present:
                webapp_sources.setdefault(app, []).extend(present)
            else:
                webapp_reader_lost.setdefault(
                    app, f"a test that reads {path} is listed in CROSS_WEBAPP_READERS but is not in the tree")

        touched_modules.update(readers)
        if webapp:
            touched_webapps.add(webapp)
            rel = path[len(WEBAPPS[webapp]):]
            # A deleted file cannot be handed to the test runner; whatever
            # imported it changed too, or the typecheck fails.
            if rel.startswith(WEBAPP_SOURCE_DIR) and path in tree_set:
                webapp_sources.setdefault(webapp, []).append(rel)
            if reason:
                risky_webapps.setdefault(webapp, f"{reason}: {path}")
        elif module is not None:
            touched_modules.add(module)
            if reason:
                risky_modules.setdefault(module, f"{reason}: {path}")
        elif readers:
            if reason:
                for m in readers:
                    risky_modules.setdefault(m, f"{reason}: {path}")
        else:
            if not is_spec and not webapp_readers:
                unowned += 1
            if reason:
                risky_unowned.append((path, reason))

    everything = label_full or ci_changed  # full tier for every component

    def why_full(specific):
        if label_full:
            return f"label `{FULL_LABEL}`"
        if ci_changed:
            return "the pull request changes the CI workflows or scripts"
        return f"risky path ({specific})" if specific else None

    # Entity service.
    entity_present = ENTITY_SERVICE in modules
    entity_touched = ENTITY_SERVICE in touched_modules
    entity_full = entity_present and (
        everything or (entity_touched and ENTITY_SERVICE in risky_modules)
    )

    # Other Go modules. The full go-services workflow only tests modules that
    # have tests; a module without any is always left to the fast tier.
    others = sorted(m for m in modules if m != ENTITY_SERVICE)
    if everything:
        go_full = [m for m in others if modules[m]]
        go_full_filter = []  # empty filter: the workflow tests every module
    else:
        go_full = [
            m for m in others
            if m in touched_modules and modules[m] and m in risky_modules
        ]
        go_full_filter = go_full
    covered = set(go_full) | ({ENTITY_SERVICE} if entity_full else set())
    go_fast = sorted(m for m in touched_modules if m not in covered)

    # Webapps, decided per webapp. Fast tier: install, typecheck, lint and
    # only the unit tests related to the changed source files. Full tier: the
    # whole unit test suite, the skip allow-list and the production build.
    apps = sorted(WEBAPPS) if everything else sorted(touched_webapps)
    webapp_full_why = {}
    for a in apps:
        if everything:
            webapp_full_why[a] = why_full(None)
        elif a in risky_webapps:
            webapp_full_why[a] = f"risky path ({risky_webapps[a]})"
        elif a in webapp_reader_lost:
            webapp_full_why[a] = webapp_reader_lost[a]
        elif len(webapp_sources.get(a, [])) > WEBAPP_RELATED_MAX_FILES:
            webapp_full_why[a] = (f"{len(webapp_sources[a])} changed source files "
                                  f"(more than {WEBAPP_RELATED_MAX_FILES})")
    fast_apps = [a for a in apps if a not in webapp_full_why]
    related_files = {a: sorted(set(webapp_sources.get(a, []))) for a in fast_apps}

    run_openapi = openapi or everything

    outputs = {
        "run_go_fast": bool(go_fast),
        "go_fast_matrix": {"include": [{"name": module_name(m), "dir": m} for m in go_fast]},
        "run_entity_service": entity_full,
        "run_go_services": bool(go_full),
        "go_services_modules": go_full_filter,
        "run_webapps": bool(apps),
        "webapp_apps": apps,
        "webapp_fast_apps": fast_apps,
        "webapp_related_files": related_files,
        "run_openapi": run_openapi,
        "full_tier": bool(entity_full or go_full or webapp_full_why),
    }

    rows = []
    if go_fast:
        rows.append(("Go fast tier (build, vet, tests without a database)", "runs",
                     "touched: " + ", ".join(f"`{m}`" for m in go_fast)))
    else:
        rows.append(("Go fast tier (build, vet, tests without a database)", "skipped",
                     "no Go module touched that the full tier does not already cover"))
    if entity_full:
        rows.append(("Entity service full tier (Postgres)", "runs",
                     why_full(risky_modules.get(ENTITY_SERVICE))))
    else:
        rows.append(("Entity service full tier (Postgres)", "skipped",
                     "touched, but no full tier condition holds" if entity_touched else "not touched"))
    if go_full:
        specific = next((risky_modules[m] for m in go_full if m in risky_modules), None)
        scope = "every module" if not go_full_filter else ", ".join(f"`{m}`" for m in go_full)
        rows.append(("Go services full tier (strict skips, Postgres where set up)", "runs",
                     f"{why_full(specific)}; modules: {scope}"))
    else:
        rows.append(("Go services full tier (strict skips, Postgres where set up)", "skipped",
                     "no full tier condition holds for a Go module with tests"))
    for a in apps:
        if a in webapp_full_why:
            rows.append((f"Webapp `{a}`", "runs",
                         "full tier (whole unit test suite, skip allow-list, production build): "
                         + webapp_full_why[a]))
        elif related_files[a]:
            rows.append((f"Webapp `{a}`", "runs",
                         f"fast tier: typecheck, lint, and the unit tests related to "
                         f"{len(related_files[a])} changed source file(s)"))
        else:
            rows.append((f"Webapp `{a}`", "runs",
                         "fast tier: typecheck and lint; no unit tests, because no changed file "
                         f"under `{WEBAPP_SOURCE_DIR}` maps to tests"))
    if not apps:
        rows.append(("Webapps", "skipped", "no tested webapp touched"))
    if run_openapi:
        rows.append(("OpenAPI specs", "runs",
                     "a spec changed" if openapi else why_full(None)))
    else:
        rows.append(("OpenAPI specs", "skipped", "no spec changed"))

    explanation = {
        "rows": rows,
        "changed": len(changed),
        "ignored": ignored,
        "unowned": unowned,
        "risky_unowned": risky_unowned,
        "missing_readers": sorted(missing_readers),
        "base_ref": base_ref,
        "label_full": label_full,
        "nothing": not any(r[1] == "runs" for r in rows),
    }
    return outputs, explanation


def md_escape(text):
    """Makes untrusted text safe inside a Markdown table cell."""
    text = re.sub(r"[\x00-\x1f\x7f]", " ", str(text))
    text = text.replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
    return text.replace("|", "\\|")


def render_summary(explanation):
    e = explanation
    lines = ["## Pull request gate: what runs and why", ""]
    lines.append(
        f"Base branch `{md_escape(e['base_ref'])}`, {e['changed']} changed paths "
        f"({e['ignored']} documentation or ignored, {e['unowned']} outside every tested component). "
        f"Label `{FULL_LABEL}`: {'present' if e['label_full'] else 'absent'}."
    )
    lines += ["", "| Tier | Decision | Why |", "|---|---|---|"]
    for tier, decision, why in e["rows"]:
        shown = "**runs**" if decision == "runs" else "skipped"
        lines.append(f"| {tier} | {shown} | {md_escape(why)} |")
    if e["nothing"]:
        lines += ["", "No tier runs for this change. Only `changes` and `gate` report."]
    if e["risky_unowned"]:
        lines += ["", "Risky paths outside every tested component (nothing in this suite tests them):", ""]
        for path, reason in e["risky_unowned"][:20]:
            lines.append(f"- {md_escape(reason)}: {md_escape(path)}")
    if e.get("missing_readers"):
        lines += ["", "Reader modules named in `CROSS_MODULE_READERS` that are not in this tree (skipped): "
                  + ", ".join(f"`{md_escape(m)}`" for m in e["missing_readers"]) + "."]
    lines += ["", f"Add the label `{FULL_LABEL}` to run the full tier for every component."]
    return "\n".join(lines) + "\n"


def format_outputs(outputs):
    """GITHUB_OUTPUT lines: booleans as true/false, the rest as compact JSON."""
    lines = []
    for key, value in outputs.items():
        if isinstance(value, bool):
            text = "true" if value else "false"
        else:
            text = json.dumps(value, separators=(",", ":"))
        if "\n" in text or "\r" in text:
            raise ValueError("output value must be a single line")
        lines.append(f"{key}={text}")
    return "\n".join(lines) + "\n"


def read_nul_list(path):
    with open(path, "rb") as f:
        data = f.read()
    return [p.decode("utf-8", "surrogateescape") for p in data.split(b"\0") if p]


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--changed-from", required=True)
    ap.add_argument("--tree-from", required=True)
    ap.add_argument("--base-ref", required=True)
    ap.add_argument("--labels-json", default="[]")
    args = ap.parse_args(argv)

    labels = json.loads(args.labels_json or "[]")
    if not isinstance(labels, list) or not all(isinstance(x, str) for x in labels):
        sys.exit("labels must be a JSON array of strings")

    outputs, explanation = classify(
        read_nul_list(args.changed_from), read_nul_list(args.tree_from), args.base_ref, labels
    )
    text = format_outputs(outputs)
    if os.environ.get("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as f:
            f.write(text)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", errors="replace") as f:
            f.write(render_summary(explanation))
    # Module and app names only: both are validated or fixed in this file.
    print(json.dumps(outputs, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
