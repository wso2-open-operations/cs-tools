#!/usr/bin/env python3
"""Baseline gates for tsc output, eslint output and vitest known failures.

  check-baseline.py tsc  <tsc.log> <baseline.txt>
      Fails on any `file(line,col): error TSxxxx` whose "file TSxxxx" key is not
      in the baseline (line numbers are ignored so unrelated edits do not churn it).
  check-baseline.py lint <eslint.json> <baseline.txt>
      Fails if total eslint errors exceed the number in the baseline.
  check-baseline.py skips <vitest.json> <skip-baseline.txt>
      Fails if skipped+todo tests at runtime exceed the number in the baseline.
      (includes it.skip, describe.skip, it.todo and it.runIf(false)).
  check-baseline.py tests <vitest.json> <known-failures.txt>
      Fails on any failing test whose "<file> > <full name>" is not listed.
      Baseline lines: `<relative file> > <full test name> | reason`. `#` comments ok.
"""
import json
import pathlib
import re
import sys


def lines(path):
    p = pathlib.Path(path)
    if not p.exists():
        return []
    return [l.strip() for l in p.read_text().splitlines() if l.strip() and not l.startswith("#")]


def tsc(log, base):
    known = {l.rsplit(" | ", 1)[0].strip() for l in lines(base)}
    new = []
    for l in pathlib.Path(log).read_text().splitlines():
        m = re.match(r"^(.+?)\(\d+,\d+\): error (TS\d+):", l)
        if m and f"{m.group(1)} {m.group(2)}" not in known:
            new.append(l)
    for l in new:
        print("NEW tsc error:", l)
    return 1 if new else 0


def lint(js, base):
    limit = int((lines(base) or ["0"])[0].split()[0])
    data = json.loads(pathlib.Path(js).read_text())
    errs = sum(f["errorCount"] for f in data)
    print(f"eslint errors: {errs} (baseline {limit})")
    return 1 if errs > limit else 0


def skips(js, base):
    limit = int((lines(base) or ["0"])[0].split()[0])
    d = json.loads(pathlib.Path(js).read_text())
    n = d["numPendingTests"] + d.get("numTodoTests", 0)
    print(f"skipped tests: {n} (allow-list {limit})")
    for f in d["testResults"]:
        for a in f["assertionResults"]:
            if a["status"] in ("pending", "skipped", "todo"):
                print(f"  skipped: {f['name'].replace(str(pathlib.Path.cwd()) + '/', '')} > {a['fullName']}")
    return 1 if n > limit else 0


def tests(js, base):
    known = {l.rsplit(" | ", 1)[0].strip() for l in lines(base)}
    data = json.loads(pathlib.Path(js).read_text())
    cwd = str(pathlib.Path.cwd()) + "/"
    bad = []
    for f in data["testResults"]:
        name = f["name"].replace(cwd, "")
        if f["status"] == "failed" and not f["assertionResults"]:
            bad.append(f"{name} > (suite failed to run)")
        for a in f["assertionResults"]:
            if a["status"] == "failed":
                bad.append(f"{name} > {a['fullName']}")
    new = [b for b in bad if b not in known]
    print(f"failing tests: {len(bad)}, of which known: {len(bad) - len(new)}")
    for n in new:
        print("NEW failure:", n)
    return 1 if new else 0


if __name__ == "__main__":
    sys.exit({"tsc": tsc, "lint": lint, "tests": tests, "skips": skips}[sys.argv[1]](sys.argv[2], sys.argv[3]))
