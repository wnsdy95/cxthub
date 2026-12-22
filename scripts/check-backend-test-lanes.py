#!/usr/bin/env python3
"""Fail when a backend test that needs -tags postgres is selected by no lane.

"go test ./..." runs every other backend test. ci-backend-contracts.sh picks
the tagged ones by name, so a new test whose name fits no pattern would never
run. This compares the tests in the source with the commands that script runs,
which DRY_RUN=1 makes it print. It builds nothing.
"""

import os
from pathlib import Path
import re
import shlex
import subprocess
import sys

ROOT = Path(__file__).resolve().parent.parent
BACKEND = ROOT / "backend"
LANES = ("store", "app", "transports")
TEST = re.compile(r"^func (Test(?![a-z])\w*)\(\w+ \*testing\.T\)", re.MULTILINE)
CONSTRAINT = re.compile(r"^//go:build (.*)$", re.MULTILINE)


def tagged_tests():
    """The (package, test) pairs that only a build with the postgres tag has."""
    found = set()
    for path in BACKEND.rglob("*_test.go"):
        source = path.read_text()
        constraint = CONSTRAINT.search(source.split("\npackage ", 1)[0])
        if constraint is None or not re.search(r"(?<![!\w])postgres\b", constraint[1]):
            continue
        package = path.parent.relative_to(BACKEND).as_posix()
        found.update((package, name) for name in TEST.findall(source))
    return found


def option(words, *names):
    for position, word in enumerate(words):
        name, equals, value = word.partition("=")
        if name in names:
            return value if equals else words[position + 1]
    return None


def lane_selections():
    """The (package, pattern) pairs the lanes run with the postgres tag."""
    selections = []
    for lane in LANES:
        # Tiers and shards only divide a selection between jobs.
        environment = {name: value for name, value in os.environ.items()
                       if name not in ("TIER", "SHARD", "WORKERS", "COUNT")}
        output = subprocess.run(
            ["bash", "../scripts/ci-backend-contracts.sh", lane], cwd=BACKEND,
            env=dict(environment, DRY_RUN="1"), stdout=subprocess.PIPE, text=True, check=True).stdout
        for line in output.splitlines():
            words = shlex.split(line)
            if option(words, "--tags", "-tags") != "postgres":
                continue
            package = next(word for word in words if word.startswith("./"))
            pattern = option(words, "--run", "-run") or "^Test"
            selections.append((package[2:].rstrip("/"), re.compile(pattern)))
    return selections


def main():
    tests, selections = tagged_tests(), lane_selections()
    if not tests or not selections:
        print("[test-lanes] found no tests or no lanes, so nothing was checked.", file=sys.stderr)
        return 1
    missing = sorted(test for test in tests
                     if not any(test[0] == package and pattern.search(test[1]) for package, pattern in selections))
    for package, name in missing:
        print(f"[test-lanes] no lane runs {name} of backend/{package}.", file=sys.stderr)
    if missing:
        print("[test-lanes] select each in scripts/ci-backend-contracts.sh.", file=sys.stderr)
        return 1
    print(f"[test-lanes] the lanes select all {len(tests)} tests that need the postgres tag.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
