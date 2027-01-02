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
"""Finds the files that import a changed file with a query suffix.

The webapp fast tier hands the changed source files to `vitest related`,
which follows the import graph to the tests. It does not follow an import
that carries a query suffix (`./theme.css?raw`, `./help.md?raw`, `?url`,
`?inline`, ...), so a test that reads a stylesheet or a Markdown page that
way is not reached when only that file changes. This script finds those
importers so they can be handed to the runner as well: an importing test
file then runs itself, and any other importer is followed to its tests.

The search over-approximates on purpose (an extra importer only runs extra
tests): a relative specifier is resolved exactly; an aliased or bare one
matches on its trailing path; and a file that uses `import.meta.glob` matches
when one of its glob strings fits the changed file's name.

Usage (run from the webapp directory):
  query_importers.py --files-from <nul list> --out <nul list> [--src src]

Reads the changed files (relative to the webapp), writes them plus the
importers found to --out. Exit status 2 means a source file could not be
read as text, so the search is not reliable; the caller must then run the
whole unit test suite instead of a related subset.
"""
import argparse
import fnmatch
import os
import posixpath
import re
import sys

CODE_EXTENSIONS = (".ts", ".tsx", ".js", ".jsx", ".mts", ".cts", ".mjs", ".cjs")
SKIP_DIRS = {"node_modules", "dist", ".git"}

# A string literal whose content has a path, then "?", then a query. The path
# may hold spaces (a file name can), the query may not.
QUERY_SPEC = re.compile(r"""["'`]([^"'`\r\n\t?]+)\?[A-Za-z][^"'`\s]*["'`]""")
STRING = re.compile(r"""["'`]([^"'`\n]+)["'`]""")


def _alias_tail(spec):
    """An aliased or bare specifier without its first segment ("@x/a/b" -> "a/b")."""
    parts = [p for p in spec.split("/") if p]
    return "/".join(parts[1:]) if len(parts) > 1 else (parts[0] if parts else "")


def find_query_importers(changed, sources, read_text):
    """Returns (importers, unreadable).

    changed    changed files, relative to the webapp directory
    sources    candidate importing files, relative to the webapp directory
    read_text  callable(path) -> str; may raise OSError or UnicodeError
    """
    changed = set(changed)
    by_name = {}
    for c in changed:
        by_name.setdefault(posixpath.basename(c), set()).add(c)
    importers, unreadable = set(), []
    for src in sources:
        try:
            text = read_text(src)
        except (OSError, UnicodeError):
            unreadable.append(src)
            continue
        hit = False
        if "?" in text:
            for m in QUERY_SPEC.finditer(text):
                spec = m.group(1)
                if spec.startswith("."):
                    target = posixpath.normpath(posixpath.join(posixpath.dirname(src), spec))
                    hit = target in changed
                else:
                    tail = _alias_tail(spec)
                    hit = any(c == tail or c.endswith("/" + tail)
                              for c in by_name.get(posixpath.basename(spec), ()))
                if hit:
                    break
        if not hit and "import.meta.glob" in text:
            for m in STRING.finditer(text):
                lit = m.group(1)
                if "*" in lit and any(fnmatch.fnmatch(name, posixpath.basename(lit.split("?")[0]))
                                      for name in by_name):
                    hit = True
                    break
        if hit and src not in changed:
            importers.add(src)
    return sorted(importers), sorted(unreadable)


def list_sources(src_dir):
    out = []
    for dirpath, dirs, files in os.walk(src_dir):
        dirs[:] = sorted(d for d in dirs if d not in SKIP_DIRS)
        for f in sorted(files):
            if f.endswith(CODE_EXTENSIONS):
                out.append(posixpath.join(dirpath.replace(os.sep, "/"), f))
    return out


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--files-from", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--src", default="src")
    args = ap.parse_args(argv)
    with open(args.files_from, "rb") as f:
        changed = [p.decode("utf-8", "surrogateescape") for p in f.read().split(b"\0") if p]

    def read_text(path):
        with open(path, encoding="utf-8") as f:
            return f.read()

    importers, unreadable = find_query_importers(changed, list_sources(args.src), read_text)
    if unreadable:
        # Counts only: file names are untrusted and this goes to the job log.
        print(f"{len(unreadable)} source file(s) could not be read as text; the importer search is not reliable")
        return 2
    with open(args.out, "wb") as f:
        f.write(b"".join(p.encode("utf-8", "surrogateescape") + b"\0" for p in changed + importers))
    print(f"query-suffix importers added to the related list: {len(importers)}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
