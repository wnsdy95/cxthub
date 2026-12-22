#!/usr/bin/env python3
"""Look for forbidden identifiers in every file the public history holds.

A commit repeats almost all files of its parent, so this reads each distinct
file (blob) that any commit of any ref holds once, instead of searching every
commit's whole tree. As in the tree check of public-preflight.sh, binary files
are left out (as git grep -I does: a NUL in the first 8000 bytes), and a line
that is only a lockfile's integrity value is not text.
"""

import re
import subprocess
import sys


FORBIDDEN_IDENTIFIERS = (b"s" b"wyg", b"rii" b"do", b"team-context-save-" b"fork", b"jy" b"min")
INTEGRITY_ONLY = re.compile(rb'\s*"integrity":\s*"sha(256|384|512)-[A-Za-z0-9+/]+=*",?\s*')
BINARY_PROBE = 8000


def forbidden(content):
    if b"\0" in content[:BINARY_PROBE]:
        return False
    lowered = content.lower()
    if not any(term in lowered for term in FORBIDDEN_IDENTIFIERS):
        return False
    return any(
        any(term in line.lower() for term in FORBIDDEN_IDENTIFIERS) and not INTEGRITY_ONLY.fullmatch(line)
        for line in content.split(b"\n")
    )


def history_blobs():
    """The ID of every blob a commit of any ref holds, with one path it has."""
    listed = subprocess.run(["git", "rev-list", "--objects", "--all"],
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True).stdout
    paths = {}
    for line in listed.splitlines():
        name, _, path = line.partition(b" ")
        paths.setdefault(name, path)
    checked = subprocess.run(["git", "cat-file", "--batch-check=%(objectname) %(objecttype)"],
                             input=b"".join(name + b"\n" for name in paths),
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True).stdout.splitlines()
    if len(checked) != len(paths):
        raise ValueError("git cat-file left objects out")
    blobs = []
    for line in checked:
        name, _, kind = line.partition(b" ")
        if name not in paths or kind not in (b"blob", b"tree", b"commit", b"tag"):
            raise ValueError("git cat-file does not know an object of the history")
        if kind == b"blob":
            blobs.append((name, paths[name]))
    return blobs


def read_exactly(stream, size):
    content = stream.read(size)
    if len(content) != size:
        raise ValueError("git cat-file ended early")
    return content


def violations(blobs):
    found = []
    # One request at a time: neither side ever waits for a full pipe.
    with subprocess.Popen(["git", "cat-file", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as git:
        for name, path in blobs:
            git.stdin.write(name + b"\n")
            git.stdin.flush()
            header = git.stdout.readline().split()
            if len(header) != 3 or header[0] != name or header[1] != b"blob":
                raise ValueError("git cat-file did not answer with the blob")
            content = read_exactly(git.stdout, int(header[2]))
            if read_exactly(git.stdout, 1) != b"\n":
                raise ValueError("malformed git cat-file answer")
            if forbidden(content):
                found.append((name.decode("ascii"), path.decode("utf-8", "backslashreplace")))
        git.stdin.close()
        if git.wait() != 0:
            raise ValueError("git cat-file failed")
    return found


def main():
    try:
        blobs = history_blobs()
        # A repository always has files; none read means nothing was checked.
        if not blobs:
            raise ValueError("no files in the history")
        found = violations(blobs)
    except (OSError, subprocess.CalledProcessError, ValueError) as error:
        print(f"[public-check] could not search the Git blob history, so nothing was checked: {error}", file=sys.stderr)
        return 1
    if found:
        for name, path in found:
            print(f"[public-check] Git blob history contains a forbidden identifier: {name} ({path})", file=sys.stderr)
        return 1
    print(f"[public-check] Git blob history passed: {len(blobs)} distinct files.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
