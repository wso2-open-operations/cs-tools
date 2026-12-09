#!/usr/bin/env python3
"""Count statically skipped unit tests (it/test/describe .skip, .todo, xit, xdescribe).

Usage: count-skips.py <webapp-dir> [--baseline FILE]
Scans src/ only (Playwright specs under tests/e2e are not run here).
Prints the count on stdout. With --baseline, exits 1 if count > the baseline.
"""
import pathlib
import re
import sys

PATTERN = re.compile(r"\b(?:it|test|describe)\.(?:skip|todo)\b|\b(?:xit|xtest|xdescribe)\s*\(")
SUFFIXES = (".test.ts", ".test.tsx", ".spec.ts", ".spec.tsx")


def main() -> int:
    root = pathlib.Path(sys.argv[1]) / "src"
    count = 0
    for p in sorted(root.rglob("*")):
        if p.is_file() and p.name.endswith(SUFFIXES):
            for line in p.read_text(encoding="utf-8", errors="replace").splitlines():
                if PATTERN.search(line):
                    count += 1
                    print(f"{p}: {line.strip()}", file=sys.stderr)
    print(count)
    if "--baseline" in sys.argv:
        base = int(pathlib.Path(sys.argv[sys.argv.index("--baseline") + 1]).read_text().split()[0])
        if count > base:
            print(f"skip count {count} exceeds baseline {base}", file=sys.stderr)
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
