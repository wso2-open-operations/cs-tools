#!/usr/bin/env python3
"""Baseline gates for tsc output, eslint output, skipped tests and vitest failures.

  check-baseline.py tsc  <tsc.log> <baseline.txt> --exit-code N
      Fails on any `error TSxxxx` diagnostic that is not in the baseline, and on
      a non-zero compiler exit that no diagnostic explains. Diagnostics with a
      position (`file(line,col): error TSxxxx: ...`) are keyed `<file> TSxxxx`
      (line numbers ignored). Diagnostics without a position (for example
      TS5083 "Cannot read file") are keyed `(global) TSxxxx: <message>`.
      Baseline lines: `<key> | reason`. `#` comments ok.
  check-baseline.py lint <eslint.json> <baseline.txt> --exit-code N
      Compares the SET of error diagnostics, not the total. Identity is
      `<file> | <rule id> | <message>` (no line numbers); duplicates are counted,
      so a second identical error in the same file is new. Baseline lines are
      the identity itself (the message is the last field, so no reason column).
      `#` comments ok. An eslint exit above 1 (crash, bad config) fails.
  check-baseline.py skips <vitest.json> <skip-baseline.txt>
      Fails on any skipped/todo test (it.skip, describe.skip, it.todo,
      it.runIf(false)) whose "<file> > <full name>" is not listed.
      Baseline lines: `<relative file> > <full test name> | reason`.
      A listed skip that no longer exists is reported, not failed.
  check-baseline.py tests <vitest.json> <known-failures.txt> --exit-code N --log <vitest.log>
      Fails on any failing test or suite-level error whose
      "<file> > <full name>" (or "<file> > (suite failed to run)") is not listed,
      on any unhandled error reported in the vitest log, on a missing or
      unreadable report, and on a non-zero vitest exit that is not fully
      explained by listed failures.
      Baseline lines: `<relative file> > <full test name> | reason`. `#` comments ok.
"""
import argparse
import collections
import json
import pathlib
import re
import sys

ANSI = re.compile(r"\x1b\[[0-9;]*[A-Za-z]")


def lines(path):
    p = pathlib.Path(path)
    if not p.exists():
        return []
    return [l.strip() for l in p.read_text().splitlines() if l.strip() and not l.startswith("#")]


def keys(path):
    """Baseline identities: everything before the trailing ` | reason`."""
    return {l.rsplit(" | ", 1)[0].strip() for l in lines(path)}


def rel(name):
    return name.replace(str(pathlib.Path.cwd()) + "/", "")


def tsc(log, base, exit_code):
    known = keys(base)
    cwd = str(pathlib.Path.cwd()) + "/"
    diag = re.compile(r"^(?:(.+?)\(\d+,\d+\): )?error (TS\d+): (.*)$")
    seen, new = 0, []
    for l in ANSI.sub("", pathlib.Path(log).read_text(errors="replace")).splitlines():
        m = diag.match(l.strip())
        if not m:
            continue
        seen += 1
        key = f"{m.group(1)} {m.group(2)}" if m.group(1) else f"(global) {m.group(2)}: {m.group(3).replace(cwd, '')}"
        if key not in known:
            new.append(l)
    for l in new:
        print("NEW tsc error:", l)
    print(f"tsc: exit {exit_code}, {seen} diagnostics, {len(new)} not in the baseline")
    if exit_code != 0 and seen == 0:
        print("tsc exited non-zero without any parsable diagnostic")
        return 1
    return 1 if new else 0


LOCATION = re.compile(r"\s\S+:\d+:\d+\s")
MARKED = re.compile(r"^>\s*\d+ \| (.*)$")


def fingerprint(message):
    """Message text without anything that moves when unrelated lines are edited.

    Some rules (the React compiler ones) append a source frame: a `file:line:col`
    marker and numbered code lines. Cut at the marker and keep the first flagged
    source line (its text, not its number) so two different errors of the same
    rule in one file stay distinguishable.
    """
    m = LOCATION.search(message)
    if not m:
        return " ".join(message.split())
    code = ""
    for part in re.split(r"\s(?=>\s*\d+ \| )", message[m.end():]):
        c = MARKED.match(part.strip())
        if c:
            code = " ".join(c.group(1).split())
            break
    # Drop the frame's own trailing "| ^^^ hint" text from the flagged line.
    code = re.split(r"\s\|\s", code)[0]
    head = " ".join(message[:m.start()].split())
    return f"{head} @ {code}" if code else head


def lint_identities(js):
    cwd = str(pathlib.Path.cwd()) + "/"
    ids = collections.Counter()
    for f in json.loads(pathlib.Path(js).read_text()):
        for m in f["messages"]:
            if m.get("severity") == 2 or m.get("fatal"):
                rule = m.get("ruleId") or "(no rule)"
                msg = fingerprint(m["message"].replace(cwd, ""))
                ids[f"{f['filePath'].replace(cwd, '')} | {rule} | {msg}"] += 1
    return ids


def lint(js, base, exit_code):
    if exit_code > 1:
        print(f"eslint exited {exit_code} (crash or configuration error)")
        return 1
    current = lint_identities(js)
    known = collections.Counter(lines(base))
    new = current - known
    gone = known - current
    print(f"eslint errors: {sum(current.values())} (baseline {sum(known.values())}); "
          f"new: {sum(new.values())}, baseline entries no longer reported: {sum(gone.values())}")
    for k, n in sorted(new.items()):
        print(f"NEW lint error{f' (x{n})' if n > 1 else ''}:", k)
    for k in sorted(gone):
        print("  fixed (could be removed from the baseline):", k)
    return 1 if new else 0


def skips(js, base):
    known = keys(base)
    d = json.loads(pathlib.Path(js).read_text())
    if not any(a["status"] in ("passed", "failed") for f in d["testResults"] for a in f["assertionResults"]):
        print("the report has no executed test, so the skip check proves nothing")
        return 1
    found = []
    for f in d["testResults"]:
        for a in f["assertionResults"]:
            if a["status"] in ("pending", "skipped", "todo"):
                found.append(f"{rel(f['name'])} > {a['fullName']}")
    new = [k for k in found if k not in known]
    print(f"skipped tests: {len(found)}, approved: {len(found) - len(new)}")
    for k in new:
        print("NEW skipped test:", k)
    for k in sorted(known - set(found)):
        print("  approved skip no longer present (could be removed from the baseline):", k)
    return 1 if new else 0


def tests(js, base, exit_code, log):
    known = keys(base)
    problems = []
    try:
        data = json.loads(pathlib.Path(js).read_text())
        files = data["testResults"]
    except (OSError, ValueError, KeyError) as e:
        print(f"vitest report missing or unreadable: {e}")
        return 1
    # A runner that exits zero because nothing ran (passWithNoTests, an include
    # glob that matches no file) proves nothing: require at least one executed test.
    executed = sum(1 for f in files for a in f["assertionResults"] if a["status"] in ("passed", "failed"))
    if executed == 0:
        problems.append("the report has no executed test (no passed or failed assertion): a run that executes nothing is not a pass")
    bad = []
    for f in files:
        name = rel(f["name"])
        failed = [a for a in f["assertionResults"] if a["status"] == "failed"]
        for a in failed:
            bad.append(f"{name} > {a['fullName']}")
        # A suite-level error (a throwing top-level beforeAll/afterAll, an import
        # failure) sets a file message even when every assertion passed.
        if f.get("message") or (f["status"] == "failed" and not failed):
            bad.append(f"{name} > (suite failed to run)")
    new = [b for b in bad if b not in known]
    print(f"failing tests and suites: {len(bad)}, of which known: {len(bad) - len(new)}")
    for n in new:
        print("NEW failure:", n)
    for k in sorted(known - set(bad)):
        print("  known failure not seen this run:", k)
    unhandled = ""
    lp = pathlib.Path(log)
    if lp.exists():
        m = re.search(r"Vitest caught \d+ unhandled errors?[^\n]*", ANSI.sub("", lp.read_text(errors="replace")))
        unhandled = m.group(0) if m else ""
    else:
        problems.append("vitest log missing")
    if unhandled:
        problems.append(f"unhandled errors: {unhandled}")
    if exit_code != 0 and not bad and not unhandled:
        problems.append(f"vitest exited {exit_code} with no failing test, suite error or unhandled error in the report")
    if exit_code != 0 and bad and not new and data.get("success") is True:
        problems.append(f"vitest exited {exit_code} but the report says success")
    for p in problems:
        print("PROBLEM:", p)
    print(f"vitest exit status: {exit_code}")
    return 1 if new or problems else 0


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("mode", choices=["tsc", "lint", "tests", "skips"])
    ap.add_argument("report")
    ap.add_argument("baseline")
    ap.add_argument("--exit-code", type=int)
    ap.add_argument("--log")
    a = ap.parse_args()
    if a.mode in ("tsc", "lint", "tests") and a.exit_code is None:
        ap.error(f"{a.mode} requires --exit-code")
    if a.mode == "tests" and not a.log:
        ap.error("tests requires --log")
    if a.mode == "tsc":
        sys.exit(tsc(a.report, a.baseline, a.exit_code))
    if a.mode == "lint":
        sys.exit(lint(a.report, a.baseline, a.exit_code))
    if a.mode == "tests":
        sys.exit(tests(a.report, a.baseline, a.exit_code, a.log))
    sys.exit(skips(a.report, a.baseline))
