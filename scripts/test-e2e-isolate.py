#!/usr/bin/env python3
"""The end-to-end suites run on a Mac as they do on Linux.

The CI workflow runs this file by name. CI runs the suites on Linux only, and
docs/RELEASING.md runs them on the Mac a release is signed on, so what breaks
them only there is caught here instead:

- the temporary folder is named by its real path (macOS hands out /var/...,
  and /var is a link to /private/var), by e2e_temp_dir;
- no cxt installed on the computer can run in place of the suite's own, by
  e2e_path;
- no word holds a {a,b} that bash 3.2, the bash of macOS, expands and a later
  bash does not. Reading a word for braces, bash 3.2 ends a double-quoted
  string at the next '"' even inside a "$(...)", so a string quoted inside
  one is read as if it were not quoted.
"""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
HELPERS = ROOT / "scripts/e2e-isolate.sh"
SUITES = ("e2e.sh", "e2e-sync.sh")
DELIMITERS = " \t\n;|&()<>"


def helper(script, cwd=None, **env):
    return subprocess.run(["bash", "-c", '. "$0"\n' + script, str(HELPERS)], env=dict(os.environ, **env),
                          cwd=cwd, capture_output=True, text=True, timeout=10)


def program(path, output):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(f"#!/bin/sh\necho {output}\n")
    path.chmod(0o755)


# Shell text is read as bash reads it: what each step below skips, it skips
# whole. A quote or a "$(" that does not close is an error, never a guess.

def after_single_quoted(text, i):
    end = text.find("'", i + 1)
    if end < 0:
        raise ValueError(f"a ' that does not close at {i}")
    return end + 1


def after_double_quoted(text, i):
    j = i + 1
    while j < len(text):
        if text[j] == "\\":
            j += 2
        elif text[j] == '"':
            return j + 1
        elif text.startswith("$(", j):
            j = after_substitution(text, j)
        else:
            j += 1
    raise ValueError(f'a " that does not close at {i}')


def after_substitution(text, i):
    depth, j = 0, i + 1
    while j < len(text):
        char = text[j]
        if char == "\\":
            j += 2
            continue
        if char == "'":
            j = after_single_quoted(text, j)
            continue
        if char == '"':
            j = after_double_quoted(text, j)
            continue
        if text.startswith("$(", j):
            j = after_substitution(text, j)
            continue
        if char == "(":
            depth += 1
        elif char == ")":
            depth -= 1
            if depth == 0:
                return j + 1
        j += 1
    raise ValueError(f'a "$(" that does not close at {i}')


def after_parameter(text, i):
    depth, j = 0, i + 1
    while j < len(text):
        char = text[j]
        if char == "\\":
            j += 2
            continue
        if char == "'":
            j = after_single_quoted(text, j)
            continue
        if char == '"':
            j = after_double_quoted(text, j)
            continue
        if char == "{":
            depth += 1
        elif char == "}":
            depth -= 1
            if depth == 0:
                return j + 1
        j += 1
    raise ValueError(f'a "${{" that does not close at {i}')


def words(text, base=0):
    """(offset, word) for each word of the commands in text, and of the commands in each "$(...)" of them."""
    i = 0
    while i < len(text):
        if text[i] in DELIMITERS:
            i += 1
            continue
        if text[i] == "#":
            end = text.find("\n", i)
            i = len(text) if end < 0 else end
            continue
        start = i
        while i < len(text) and text[i] not in DELIMITERS:
            if text[i] == "\\":
                i += 2
            elif text[i] == "'":
                i = after_single_quoted(text, i)
            elif text[i] == '"':
                i = after_double_quoted(text, i)
            elif text.startswith("$(", i):
                i = after_substitution(text, i)
            elif text.startswith("${", i):
                i = after_parameter(text, i)
            else:
                i += 1
        word = text[start:i]
        yield base + start, word
        for offset, command in substitutions(word):
            yield from words(command, base + start + offset)


def substitutions(word):
    """(offset, command) for each outermost "$(...)" in word, quoted or not."""
    i, double = 0, False
    while i < len(word):
        if word[i] == "\\":
            i += 2
        elif word[i] == '"':
            double = not double
            i += 1
        elif word[i] == "'" and not double:
            i = after_single_quoted(word, i)
        elif word.startswith("$(", i):
            end = after_substitution(word, i)
            yield i + 2, word[i + 2:end - 1]
            i = end
        else:
            i += 1


def brace_lists(word, bash32):
    """Offsets of each '{' in word that bash expands as a list or a sequence.

    Both read quotes and skip a "$(...)" that is not quoted. A later bash also
    skips one inside double quotes; bash 3.2 ends the quoted string at its
    first '"' instead.
    """
    found, opened, quote, i = [], [], None, 0
    while i < len(word):
        char = word[i]
        if char == "\\" and quote != "'":
            i += 2
            continue
        if quote:
            if char == quote:
                quote = None
            elif quote == '"' and not bash32 and word.startswith("$(", i):
                i = after_substitution(word, i)
                continue
            i += 1
            continue
        if char in "\"'":
            quote = char
        elif word.startswith("$(", i):
            i = after_substitution(word, i)
            continue
        elif word.startswith("${", i):
            opened.append([i, False])
            i += 2
            continue
        elif char == "{":
            opened.append([i, True])
        elif char == "," and opened:
            opened[-1].append(",")
        elif char == "}" and opened:
            start, candidate, *comma = opened.pop()
            body = word[start + 1:i]
            if candidate and (comma or re.fullmatch(r"-?\w+\.\.-?\w+(\.\.-?\d+)?", body)):
                found.append(start)
        i += 1
    return found


def without_heredoc_bodies(source):
    lines, body_end = [], None
    for line in source.split("\n"):
        if body_end is not None:
            lines.append("")
            if line.strip() == body_end:
                body_end = None
            continue
        heredoc = re.search(r"(?<!<)<<(?!<)-?\s*['\"]?([A-Za-z_]+)['\"]?", line)
        if heredoc and not line.lstrip().startswith("#"):
            body_end = heredoc.group(1)
        lines.append(line)
    return "\n".join(lines)


def split_only_by_bash32(source):
    """(line, word) for each word bash 3.2 expands braces in and a later bash does not."""
    text = without_heredoc_bodies(source)
    for offset, word in words(text):
        if set(brace_lists(word, bash32=True)) - set(brace_lists(word, bash32=False)):
            yield text.count("\n", 0, offset) + 1, word


# Words, and whether bash 3.2 alone expands braces in them. n prints what it
# was given, at every level of "$(...)".
BRACE_CASES = [
    ('"$(n "{a,b}")"', True),
    ('"$(n "{\\"a\\":1,\\"b\\":2}")"', True),
    ('"x $(n "{\\"a\\":[{\\"b\\":1,\\"c\\":2}]}" | cat)"', True),
    ('"$(n "$(n "{a,b}")")"', True),
    ('"$(n a "{a,b}")"', True),
    ('x"$(n "{a,b}")"', True),
    ('"$(n \'"{a,b}"\')"', True),
    ('"$(n \'{"a":1,"b":2}\')"', False),
    ('"$(n \'{1,2}\')"', False),
    ('"$(n "${HOME:-a,b}")"', False),
    ('"$(n "{a}")"', False),
    ('"$(n "$PAYLOAD")"', False),
    ('$(n "{a,b}")', False),
    ('"{a,b}"', False),
]


def bash3():
    if not os.access("/bin/bash", os.X_OK):
        return False
    return subprocess.run(["/bin/bash", "-c", "[ ${BASH_VERSINFO[0]} = 3 ]"]).returncode == 0


class TempDirTest(unittest.TestCase):
    def test_the_folder_is_named_by_its_real_path(self):
        with tempfile.TemporaryDirectory() as tmp:
            real = Path(tmp).resolve() / "real"
            real.mkdir()
            link = Path(tmp) / "link"
            link.symlink_to(real)
            # Linux's mktemp makes its folder under TMPDIR, here a link; macOS's
            # under /var/folders, also through a link.
            result = helper("e2e_temp_dir", TMPDIR=str(link))
            self.assertEqual(result.returncode, 0, result.stderr)
            made = result.stdout.strip()
            try:
                self.assertTrue(os.path.isdir(made), made)
                self.assertEqual(os.path.realpath(made), made)
                self.assertEqual(os.listdir(made), [])
            finally:
                shutil.rmtree(made, ignore_errors=True)

    def test_both_suites_name_their_folder_so(self):
        for name in SUITES:
            source = (ROOT / "scripts" / name).read_text()
            self.assertIn('. "$ROOT/scripts/e2e-isolate.sh"\nTMP="$(e2e_temp_dir)" ||', source, name)
            self.assertNotIn("mktemp", source, name)


class PathTest(unittest.TestCase):
    def test_no_other_cxt_runs_and_every_other_program_still_does(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp = Path(tmp)
            program(tmp / "suite/cxt", "suite")
            program(tmp / "installed/cxt", "installed")
            program(tmp / "installed/tool", "installed-tool")
            program(tmp / "plain/tool", "plain-tool")
            program(tmp / "plain/other", "plain-other")
            program(tmp / "go/cxt", "go")
            (tmp / "installed/data").write_text("not a program\n")
            path = os.pathsep.join([str(tmp / "installed"), str(tmp / "plain"), "", str(tmp / "go"), "/usr/bin", "/bin"])
            result = helper('''set -u
PATH="$(e2e_path "$SUITE" "$LINKS")" || exit 9
echo "PATH=$PATH"
cxt; tool; other
rm "$SUITE/cxt"; hash -r
command -v cxt || echo "no cxt"
''', cwd=tmp, PATH=path, SUITE=str(tmp / "suite"), LINKS=str(tmp / "links"))
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            lines = result.stdout.splitlines()
            self.assertEqual(lines[0], "PATH=" + os.pathsep.join([
                str(tmp / "suite"), str(tmp / "links/1"), str(tmp / "plain"), "", str(tmp / "links/2"), "/usr/bin", "/bin"]))
            self.assertEqual(lines[1:], ["suite", "installed-tool", "plain-other", "no cxt"])
            self.assertEqual(os.listdir(tmp / "links/1"), ["tool"])
            self.assertEqual(os.listdir(tmp / "links/2"), [])

    def test_both_suites_run_with_it(self):
        for name in SUITES:
            source = (ROOT / "scripts" / name).read_text()
            self.assertIn('PATH="$(e2e_path "$TMP/bin" "$TMP/path")" ||', source, name)
            self.assertNotIn('PATH="$TMP/bin:$PATH"', source, name)


class BraceTest(unittest.TestCase):
    def test_the_reading_finds_what_bash32_alone_expands(self):
        for word, split in BRACE_CASES:
            with self.subTest(word=word):
                self.assertEqual(bool(list(split_only_by_bash32("echo " + word + "\n"))), split)

    def test_a_list_every_bash_expands_is_left_alone(self):
        self.assertEqual(list(split_only_by_bash32('mkdir -p "$TMP"/{a,b} "$(n {c,d})"\n')), [])

    @unittest.skipUnless(bash3(), "no bash 3 here")
    def test_bash32_expands_what_the_reading_finds(self):
        # With brace expansion turned off, bash 3.2 reads each word as a later
        # bash does: the cases hold no list that a later bash expands.
        script = 'n() { echo "$#:$*"; }; n '
        for word, split in BRACE_CASES:
            with self.subTest(word=word):
                env = dict(os.environ, PAYLOAD="{a,b}")
                expands = subprocess.run(["/bin/bash", "-c", script + word], env=env, capture_output=True, text=True)
                reads = subprocess.run(["/bin/bash", "-c", "set +B; " + script + word], env=env, capture_output=True, text=True)
                self.assertEqual(expands.stdout != reads.stdout, split, expands.stdout + reads.stdout)

    def test_the_suites_hold_none(self):
        for name in SUITES:
            with self.subTest(suite=name):
                source = (ROOT / "scripts" / name).read_text()
                substituted = [word for _, word in words(without_heredoc_bodies(source)) if '"$(' in word]
                self.assertGreater(len(substituted), 50, "the suite is no longer read as a shell script")
                self.assertEqual(list(split_only_by_bash32(source)), [],
                                 f"{name}: name the JSON in a variable before the \"$(...)\" that sends it")


if __name__ == "__main__":
    unittest.main()
