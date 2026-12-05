#!/usr/bin/env python3

import re
import subprocess
import sys


# Commits already on main whose message names a forbidden identifier on one
# exact line. main is protected and rewriting it would break every branch, so
# each commit is exempt for that one line only; the identifier anywhere else in
# the commit, or that line on any other commit, still fails.
APPROVED_MESSAGE_LINES = {
    # A live inspection of the public settings page.
    b"9fe43f1dee4c296b844b9576269f1bf32645a47e":
        b"- live signed-in inspection of /jy" b"min/cxthub/settings",
    # The squash merge of PR 651, whose message was taken from the PR body.
    b"e1680464d08264f5e067ba11c86378883a66e5e7":
        b"On 2026-12-05, accepting the move of jy" b"min/cxthub (58,471 storage",
}
FORBIDDEN_IDENTIFIERS = re.compile(
    b"s" b"wyg|rii" b"do|team-context-save-" b"fork|jy" b"min", re.IGNORECASE
)
METADATA_FIELDS = ("author name", "author email", "committer name", "committer email", "message")


def metadata_violations(history):
    fields = history.split(b"\0")
    if len(fields) <= 1 or fields[-1] != b"" or (len(fields) - 1) % 6:
        raise ValueError("malformed Git metadata records")
    violations = []
    for offset in range(0, len(fields) - 1, 6):
        commit, *metadata = fields[offset:offset + 6]
        if re.fullmatch(b"[0-9a-f]{40}|[0-9a-f]{64}", commit) is None:
            raise ValueError("malformed Git commit ID")
        approved = APPROVED_MESSAGE_LINES.get(commit)
        if approved is not None:
            lines = metadata[-1].split(b"\n")
            if approved in lines:
                lines.remove(approved)
            metadata[-1] = b"\n".join(lines)
        for name, value in zip(METADATA_FIELDS, metadata):
            if FORBIDDEN_IDENTIFIERS.search(value):
                violations.append((commit.decode("ascii"), name))
    return violations


def main():
    try:
        result = subprocess.run(
            ["git", "log", "--all", "--no-show-signature", "-z",
             "--format=%H%x00%an%x00%ae%x00%cn%x00%ce%x00%B"],
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True,
        )
        violations = metadata_violations(result.stdout)
    except (OSError, subprocess.CalledProcessError, ValueError):
        print("[public-check] could not validate Git metadata history.", file=sys.stderr)
        return 1
    if violations:
        for commit, name in violations:
            print(f"[public-check] forbidden identifier in Git metadata: {commit} ({name}).",
                  file=sys.stderr)
        return 1
    print("[public-check] Git metadata history passed.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
