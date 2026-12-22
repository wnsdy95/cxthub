#!/usr/bin/env python3

import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


CHECKER = Path(__file__).resolve().with_name("check-public-git-blobs.py")
FORBIDDEN_TERMS = (b"s" b"wyg", b"rii" b"do", b"team-context-save-" b"fork", b"jy" b"min")
TERM = FORBIDDEN_TERMS[1]


class HistoryTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.repository = self.root / "repository"
        self.repository.mkdir()
        self.environment = {
            **os.environ, "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull,
            "GIT_AUTHOR_NAME": "Author", "GIT_AUTHOR_EMAIL": "author@example.invalid",
            "GIT_COMMITTER_NAME": "Author", "GIT_COMMITTER_EMAIL": "author@example.invalid",
        }
        self.git("init", "-q", "-b", "main")
        self.commit("README.md", b"Public text\n")

    def git(self, *arguments):
        return subprocess.run(["git", *arguments], cwd=self.repository, env=self.environment,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, check=True).stdout

    def commit(self, name, content):
        path = self.repository / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        self.git("add", "--", name)
        self.git("commit", "-q", "-m", "change")

    def check(self, **environment):
        result = subprocess.run([sys.executable, str(CHECKER)], cwd=self.repository, env={**self.environment, **environment},
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        return result.returncode, result.stdout + result.stderr

    def test_a_clean_history_passes(self):
        self.commit("docs/a file.md", "Öffentlich\n".encode())
        self.commit("empty", b"")
        status, output = self.check()
        self.assertEqual(status, 0, output)
        self.assertIn("3 distinct files", output)

    def test_every_term_is_found_in_any_case(self):
        for term in FORBIDDEN_TERMS:
            with self.subTest(term=term):
                self.commit("notes/found.txt", b"first line\nsee " + term.upper() + b" here\n")
                status, output = self.check()
                self.assertEqual(status, 1)
                self.assertIn("(notes/found.txt)", output)
                self.git("reset", "-q", "--hard", "HEAD^")
                self.git("reflog", "expire", "--expire=now", "--all")

    def test_a_file_an_old_commit_held_is_found(self):
        self.commit("old.txt", TERM)
        self.git("rm", "-q", "old.txt")
        self.git("commit", "-q", "-m", "remove it")
        status, output = self.check()
        self.assertEqual(status, 1)
        self.assertIn("(old.txt)", output)

    def test_a_file_of_another_branch_or_tag_is_found(self):
        for keep in (("branch", "other"), ("tag", "v1")):
            with self.subTest(ref=keep):
                self.commit("elsewhere.txt", TERM)
                self.git(*keep)
                self.git("reset", "-q", "--hard", "HEAD^")
                self.assertEqual(self.check()[0], 1)
                self.git(keep[0], "-D" if keep[0] == "branch" else "-d", keep[1])
                self.assertEqual(self.check()[0], 0)

    def test_an_integrity_value_alone_is_not_text(self):
        value = b'      "integrity": "sha512-AAAA' + TERM + b'BBBB==",\n'
        self.commit("package-lock.json", b"{\n" + value + b"}\n")
        self.assertEqual(self.check()[0], 0)
        self.commit("package-lock.json", b"{\n" + value + b'"name": "' + TERM + b'"\n}\n')
        self.assertEqual(self.check()[0], 1)

    def test_a_binary_file_is_left_out_and_a_late_nul_is_text(self):
        self.commit("image.bin", b"\0" + TERM)
        self.assertEqual(self.check()[0], 0)
        self.commit("long.txt", TERM + b"\n" + b"a" * 8000 + b"\0")
        self.assertEqual(self.check()[0], 1)

    def test_what_git_cannot_answer_fails(self):
        real = subprocess.run(["git", "--exec-path"], stdout=subprocess.PIPE, text=True, check=True).stdout.strip()
        for broken, body in {
            "rev-list": "exit 1",
            "cat-file --batch-check": "exit 1",
            "cat-file --batch": "exit 1",
            "an empty history": "exit 0",
        }.items():
            with self.subTest(broken=broken):
                programs = self.root / broken.replace(" ", "-")
                programs.mkdir()
                match = {"rev-list": "rev-list*", "an empty history": "rev-list*", "cat-file --batch-check": "'cat-file --batch-check='*",
                         "cat-file --batch": "'cat-file --batch'"}[broken]
                fake = programs / "git"
                fake.write_text(f'#!/bin/sh\ncase "$*" in {match}) {body} ;; esac\nexec "{real}/git" "$@"\n')
                fake.chmod(0o755)
                status, output = self.check(PATH=f"{programs}{os.pathsep}{os.environ['PATH']}")
                self.assertEqual(status, 1, output)
                self.assertIn("nothing was checked", output)

    def test_outside_a_repository_fails(self):
        result = subprocess.run([sys.executable, str(CHECKER)], cwd=self.root, env={**self.environment, "GIT_CEILING_DIRECTORIES": str(self.root.parent)},
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE)
        self.assertEqual(result.returncode, 1)


if __name__ == "__main__":
    unittest.main()
