#!/usr/bin/env python3
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import textwrap
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("distribution", Path(__file__).with_name("distribute-repositories.py"))
distribution = importlib.util.module_from_spec(spec)
spec.loader.exec_module(distribution)

OWNER = "63093692+wnsdy95@users.noreply.github.com"
ROOT = Path(__file__).resolve().parent.parent


class SourceFixture(unittest.TestCase):
    """A source monorepo with one commit and an empty bare CLI repository."""

    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="cxt-distribution-test-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.environment = patch.dict(os.environ, {
            "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_SYSTEM": "/dev/null",
            "GIT_AUTHOR_NAME": "Export Test", "GIT_COMMITTER_NAME": "Export Test",
            "GIT_AUTHOR_EMAIL": "test@example.invalid", "GIT_COMMITTER_EMAIL": "test@example.invalid",
            "GIT_CONFIG_COUNT": "0",
        })
        self.environment.start()
        self.addCleanup(self.environment.stop)
        self.source = self.root / "source"
        self.source.mkdir()
        distribution.git(self.source, "init", "--template=", "-b", "main")
        config = {
            "version": 1, "source": distribution.SOURCE,
            "common": [["LICENSE", "LICENSE"]],
            "components": {name: {"repository": f"wnsdy95/cxthub-{name}", "visibility": visibility, "paths": [[name + "/", ""]]} for name, visibility in distribution.COMPONENTS.items()},
        }
        self.put("distrib/repositories.json", json.dumps(config))
        self.put("LICENSE", "synthetic license\n")
        for name in distribution.COMPONENTS:
            self.put(name + "/source.txt", name + " source\n")
        self.first = self.commit()
        self.remote = self.root / "remote.git"
        distribution.git(self.root, "init", "--bare", "--template=", "-b", "main", str(self.remote))

    def put(self, path, contents):
        target = self.source / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(contents)

    def commit(self):
        distribution.git(self.source, "add", "-f", "--all")
        distribution.git(self.source, "commit", "-m", "test source")
        return distribution.revision(self.source, "HEAD")

    def publish(self, commit):
        files = distribution.export_files(self.source, commit, "cli")
        return distribution.publish_component(self.source, commit, "cli", str(self.remote), files)


class DistributionTests(SourceFixture):
    def test_only_committed_allowlisted_files_and_stable_manifest(self):
        self.put("cli/source.txt", "dirty source")
        self.put("cli/.env", "private value")
        self.put(".cxt/session", "private context")
        files = distribution.export_files(self.source, self.first, "cli")
        self.assertEqual(files["source.txt"][1], b"cli source\n")
        self.assertEqual(set(files), {"source.txt", "LICENSE", distribution.MANIFEST})
        self.assertEqual(files, distribution.export_files(self.source, self.first, "cli"))
        manifest = json.loads(files[distribution.MANIFEST][1])
        self.assertEqual(manifest["source_commit"], self.first)
        self.assertEqual(manifest["component"], "cli")

    def test_rejects_tracked_secrets_and_symlinks(self):
        self.put("cli/.env", "fake private configuration")
        bad = self.commit()
        with self.assertRaisesRegex(distribution.DistributionError, "private/generated"):
            distribution.export_files(self.source, bad, "cli")
        (self.source / "cli/.env").unlink()
        (self.source / "cli/link").symlink_to("../LICENSE")
        bad = self.commit()
        with self.assertRaisesRegex(distribution.DistributionError, "symlink/submodule"):
            distribution.export_files(self.source, bad, "cli")

    def test_rejects_path_traversal_and_control_characters(self):
        for path in ["../oops", "/tmp/oops", "a/../oops", "a\\oops", "a\nb", "a//b", "./foo"]:
            with self.subTest(path=path), self.assertRaises(distribution.DistributionError):
                distribution.safe_path(path)

    def test_only_documented_mcp_template_is_allowed(self):
        distribution.safe_path("integrations/claude-code/.mcp.json")
        for path in [".mcp.json", "other/.mcp.json", "cli/.codex/config.toml"]:
            with self.subTest(path=path), self.assertRaises(distribution.DistributionError):
                distribution.safe_path(path)

    def test_mapping_collision_and_missing_input(self):
        config = json.loads((self.source / distribution.CONFIG).read_text())
        config["common"].append(["LICENSE", "source.txt"])
        self.put(distribution.CONFIG, json.dumps(config))
        with self.assertRaisesRegex(distribution.DistributionError, "duplicate"):
            distribution.export_files(self.source, self.commit(), "cli")
        config["common"] = [["missing", "LICENSE"]]
        self.put(distribution.CONFIG, json.dumps(config))
        with self.assertRaisesRegex(distribution.DistributionError, "missing required"):
            distribution.export_files(self.source, self.commit(), "cli")

    def test_publication_has_no_source_history_and_retry_is_noop(self):
        head = self.publish(self.first)
        self.assertEqual(distribution.git(self.remote, "rev-list", "--count", "main").strip(), b"1")
        self.assertEqual(self.publish(self.first), head)
        self.put("cli/source.txt", "new source\n")
        second = self.commit()
        new_head = self.publish(second)
        self.assertNotEqual(new_head, head)
        self.assertEqual(distribution.git(self.remote, "rev-list", "--count", "main").strip(), b"2")
        with self.assertRaises(distribution.DistributionError):
            self.publish(self.first)
        self.assertEqual(distribution.remote_head(self.source, str(self.remote)), new_head)

    def test_rejects_target_drift_even_when_manifest_is_changed(self):
        self.publish(self.first)
        checkout = self.root / "manual"
        distribution.git(self.root, "clone", "--template=", str(self.remote), str(checkout))
        (checkout / "source.txt").write_text("manual target edit")
        manifest = json.loads((checkout / distribution.MANIFEST).read_text())
        manifest["files"]["source.txt"]["sha256"] = "0" * 64
        (checkout / distribution.MANIFEST).write_text(json.dumps(manifest))
        distribution.git(checkout, "add", ".")
        distribution.git(checkout, "commit", "-m", "target drift")
        distribution.git(checkout, "push")
        with self.assertRaisesRegex(distribution.DistributionError, "target drift"):
            self.publish(self.first)

    def test_all_destinations_validated_before_any_publish(self):
        with patch.object(distribution, "check_source_eligibility"), patch.object(distribution, "check_destination", side_effect=distribution.DistributionError("visibility mismatch")), patch.object(distribution, "publish_component") as write:
            with self.assertRaises(distribution.DistributionError):
                distribution.publish(self.source, self.first)
            write.assert_not_called()

    def test_partial_failure_does_not_certify_release_set(self):
        with patch.object(distribution, "check_source_eligibility"), patch.object(distribution, "check_destination"), patch.object(distribution, "scan_exports"), patch.object(distribution, "remote_head", return_value=None), patch.object(distribution, "publish_component", side_effect=["1" * 40, distribution.DistributionError("network error")]) as write:
            with self.assertRaisesRegex(distribution.DistributionError, "network error"):
                distribution.publish(self.source, self.first)
            self.assertEqual(write.call_count, 2)

    def test_release_verification_requires_the_source_ci_and_that_of_a_public_component(self):
        files = distribution.export_files(self.source, self.first, "cli")
        config = distribution.config_at(self.source, self.first)
        cli = config["components"]["cli"]
        head = "2" * 40

        def verify(visibility, source_result, component_result):
            asked = []

            def github(endpoint, source=False):
                repository = "/".join(endpoint.split("/")[1:3])
                asked.append(repository)
                commit, result = (self.first, source_result) if repository == distribution.SOURCE else (head, component_result)
                record = {"id": 1, "head_sha": commit, "event": "push", "head_branch": "main", "head_repository": {"full_name": repository}, "conclusion": result}
                return {"workflow_runs": [record] if result else []}

            cli["visibility"] = visibility
            with patch.object(distribution, "config_at", return_value=config), patch.object(distribution, "check_destination"), patch.object(distribution, "git"), patch.object(distribution, "revision", return_value=head), patch.object(distribution, "remote_files", return_value=files), patch.object(distribution, "export_files", return_value=files), patch.object(distribution, "remote_head", return_value=head), patch.object(distribution, "github", side_effect=github):
                return distribution.verify(self.source, self.first)["status"], asked

        self.assertEqual(verify("public", "success", "success"), ("ready_for_manual_deployment", [distribution.SOURCE, cli["repository"]]))
        self.assertEqual(verify("private", "success", None), ("ready_for_manual_deployment", [distribution.SOURCE]))
        for result in ["failure", "cancelled", None]:
            with self.subTest(result=result):
                with self.assertRaisesRegex(distribution.DistributionError, "cli CI is missing, pending or failed"):
                    verify("public", "success", result)
                for visibility in ["public", "private"]:
                    with self.assertRaisesRegex(distribution.DistributionError, "source main has no successful latest CI run"):
                        verify(visibility, result, "success")

    def test_concurrent_target_update_is_not_overwritten(self):
        first_head = self.publish(self.first)
        self.put("cli/source.txt", "next source")
        second = self.commit()
        original_git = distribution.git
        concurrent_head = None

        def concurrent_push(root, *arguments, data=None):
            nonlocal concurrent_head
            if arguments[:1] == ("push",):
                previous_tree = original_git(self.remote, "rev-parse", f"{first_head}^{{tree}}").decode().strip()
                concurrent_head = original_git(self.remote, "commit-tree", previous_tree, "-p", first_head, data=b"Concurrent target change\n").decode().strip()
                original_git(self.remote, "update-ref", "refs/heads/main", concurrent_head, first_head)
            return original_git(root, *arguments, data=data)

        with patch.object(distribution, "git", side_effect=concurrent_push), self.assertRaises(distribution.DistributionError):
            self.publish(second)
        self.assertIsNotNone(concurrent_head)
        self.assertEqual(distribution.remote_head(self.source, str(self.remote)), concurrent_head)

    def test_concurrent_target_reset_or_deletion_is_not_overwritten(self):
        first_head = self.publish(self.first)
        self.put("cli/source.txt", "second source")
        second = self.commit()
        second_head = self.publish(second)
        self.put("cli/source.txt", "third source")
        third = self.commit()
        original_git = distribution.git
        for delete in [False, True]:
            original_git(self.remote, "update-ref", "refs/heads/main", second_head)

            def change_remote(root, *arguments, data=None):
                if arguments[:1] == ("push",):
                    if delete:
                        original_git(self.remote, "update-ref", "-d", "refs/heads/main", second_head)
                    else:
                        original_git(self.remote, "update-ref", "refs/heads/main", first_head, second_head)
                return original_git(root, *arguments, data=data)

            with self.subTest(delete=delete), patch.object(distribution, "git", side_effect=change_remote), self.assertRaises(distribution.DistributionError):
                self.publish(third)
            self.assertEqual(distribution.remote_head(self.source, str(self.remote)), None if delete else first_head)

    def test_superseded_source_after_preflight_never_writes(self):
        with patch.object(distribution, "check_source_eligibility", side_effect=[None, distribution.DistributionError("superseded")]), patch.object(distribution, "check_destination"), patch.object(distribution, "scan_exports"), patch.object(distribution, "remote_head", return_value=None), patch.object(distribution, "publish_component") as write:
            with self.assertRaisesRegex(distribution.DistributionError, "superseded"):
                distribution.publish(self.source, self.first)
            write.assert_not_called()

    def test_source_must_be_main_with_successful_push_ci(self):
        head = {"object": {"sha": self.first}}
        record = {"id": 1, "head_sha": self.first, "head_branch": "main", "event": "push", "head_repository": {"full_name": distribution.SOURCE}, "conclusion": "success"}
        with patch.object(distribution, "github", side_effect=[head, {"workflow_runs": [record]}]):
            distribution.check_source_eligibility(self.first)
        for change in [{"event": "pull_request"}, {"conclusion": "failure"}, {"head_repository": {"full_name": "untrusted/fork"}}]:
            with patch.object(distribution, "github", side_effect=[head, {"workflow_runs": [record | change]}]), self.assertRaises(distribution.DistributionError):
                distribution.check_source_eligibility(self.first)
        with patch.object(distribution, "github", return_value={"object": {"sha": "0" * 40}}), self.assertRaises(distribution.DistributionError):
            distribution.check_source_eligibility(self.first)

    def test_a_run_for_an_older_main_commit_is_superseded(self):
        with patch.object(distribution, "github", return_value={"object": {"sha": self.first}}):
            self.assertFalse(distribution.superseded(self.first))
            self.assertTrue(distribution.superseded("0" * 40))
        with patch.object(distribution, "github") as read:
            self.assertFalse(distribution.superseded(""))
            read.assert_not_called()

    def test_workflow_ends_green_only_when_superseded(self):
        workflow = (Path(__file__).resolve().parents[1] / ".github/workflows/distribute.yml").read_text()
        program = textwrap.dedent(workflow.split("python3 - <<'PY'\n")[1].split("          PY\n")[0])
        self.assertIn("    needs: eligible\n    if: needs.eligible.outputs.current == 'true'\n", workflow)
        self.assertIn("RUN_COMMIT: ${{ github.event.workflow_run.head_sha }}", workflow)
        for older, eligible, code, wrote in [(True, False, 0, "current=false\n"), (False, True, 0, "current=true\n"), (False, False, 1, "")]:
            with self.subTest(older=older, eligible=eligible), tempfile.TemporaryDirectory() as directory:
                scripts = Path(directory, "scripts")
                scripts.mkdir()
                (scripts / "distribute-repositories.py").write_text(textwrap.dedent(f"""
                    def superseded(commit):
                        assert commit == "run"
                        return {older}
                    def revision(source, ref):
                        return ref
                    def check_source_eligibility(commit):
                        if not {eligible}:
                            raise SystemExit("refused")
                """))
                output = Path(directory, "output")
                output.touch()
                done = subprocess.run([sys.executable, "-c", program], cwd=directory, capture_output=True, env={**os.environ, "RUN_COMMIT": "run", "GITHUB_OUTPUT": str(output)})
                self.assertEqual((done.returncode, output.read_text()), (code, wrote), done.stderr)

    def test_destination_visibility_is_exact(self):
        component = {"repository": "wnsdy95/cxthub-backend", "visibility": "private"}
        info = {"full_name": component["repository"], "visibility": "private", "archived": False, "fork": False, "default_branch": "main"}
        with patch.object(distribution, "github", return_value=info):
            distribution.check_destination(component)
        with patch.object(distribution, "github", return_value=info | {"visibility": "public"}), self.assertRaises(distribution.DistributionError):
            distribution.check_destination(component)

    def test_export_refuses_existing_destination(self):
        with self.assertRaises(FileExistsError):
            distribution.write_export(distribution.export_files(self.source, self.first, "cli"), self.source)

    def test_workflow_reconciles_main_instead_of_replaying_event_revision(self):
        root = Path(__file__).resolve().parent.parent
        workflow = (root / ".github/workflows/distribute.yml").read_text()
        self.assertEqual(workflow.count("ref: main"), 2)
        self.assertNotIn("ref: ${{ github.event.workflow_run.head_sha", workflow)
        self.assertIn("needs: eligible", workflow)
        self.assertIn("vars.REPOSITORY_SYNC_ENABLED == 'true'", workflow)
        self.assertIn("github.event.workflow_run.event == 'push'", workflow)
        self.assertIn("persist-credentials: false", workflow)

    def test_workflow_attributes_generated_commits_to_the_installation_bot(self):
        root = Path(__file__).resolve().parents[1]
        workflow = (root / ".github/workflows/distribute.yml").read_text()
        self.assertIn("APP_SLUG: ${{ steps.sync-auth.outputs.app-slug }}", workflow)
        self.assertIn('gh api "users/${APP_SLUG}%5Bbot%5D" --jq .id', workflow)
        self.assertIn("%s+%s[bot]@users.noreply.github.com", workflow)
        for role in ["AUTHOR", "COMMITTER"]:
            self.assertIn(f"GIT_{role}_NAME: ${{{{ steps.publisher.outputs.name }}}}", workflow)
            self.assertIn(f"GIT_{role}_EMAIL: ${{{{ steps.publisher.outputs.email }}}}", workflow)
        self.assertNotIn("distribution@users.noreply.github.com", workflow)

    def test_the_source_checks_what_a_private_component_does_not_check_on_a_push(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / distribution.CONFIG).read_text())
        for name, component in config["components"].items():
            with self.subTest(component=name):
                workflow = (root / "distrib/repository-templates" / name / ".github/workflows/ci.yml").read_text()
                triggers = re.search(r"^on:\n((?:  .*\n)+)", workflow, re.MULTILINE).group(1)
                self.assertEqual("  push:\n" in triggers, component["visibility"] == "public")
                self.assertIn("  workflow_dispatch:\n", triggers)
        source = (root / ".github/workflows/ci.yml").read_text()
        jobs = dict(zip(*[iter(re.split(r"^  ([a-z0-9-]+):\n", source.split("\njobs:\n")[1], flags=re.MULTILINE)[1:])] * 2))
        for variant in ["", "-tags postgres "]:
            self.assertIn(f"go build {variant}./... && go vet {variant}./...\n", jobs["backend-checks"].split("Build standalone server source")[1])
        self.assertIn('docker build -t "exported-$component:preflight" "$RUNNER_TEMP/$component"', jobs["docker"])
        self.assertIn('docker build -f "$RUNNER_TEMP/backend/Dockerfile.migrate"', jobs["docker"])
        self.assertIn("npm run build\n", jobs["web"].split("Validate standalone frontend")[1])

    def test_server_packaging_preserves_variants_and_fail_closed_gate(self):
        root = Path(__file__).resolve().parents[1]
        for component, binary in [("backend", "cxtd"), ("mcp", "cxt-mcp")]:
            with self.subTest(component=component):
                workflow = (root / "distrib/repository-templates" / component / ".github/workflows/ci.yml").read_text()
                checks, packaging = workflow.split("\n  container:\n")
                container, gate = packaging.split(f"\n  {component}:\n")
                self.assertIn("fail-fast: false", checks)
                self.assertIn('variant: default\n            tags: ""', checks)
                self.assertIn("variant: postgres\n            tags: postgres", checks)
                self.assertIn("GO_BUILD_TAGS: ${{ matrix.tags }}", checks)
                self.assertIn('run: go build -tags "$GO_BUILD_TAGS" ./...', checks)
                self.assertIn('- name: Vet all packages\n        working-directory: backend\n        env:\n          GOMEMLIMIT: 4GiB\n        run: go vet -p 1 -tags "$GO_BUILD_TAGS" ./...', checks)
                self.assertEqual(checks.count("GOMEMLIMIT:"), 1)
                self.assertNotIn("GOFLAGS:", checks)
                self.assertNotIn("-gcflags", checks)
                self.assertIn("if: matrix.variant == 'postgres'", checks)
                self.assertIn(f"go build -tags postgres -o ../bin/{binary} ./cmd/{binary}", checks)
                self.assertIn("docker build -f Dockerfile", container)
                self.assertIn("if: ${{ always() }}", gate)
                self.assertIn("needs: [build-vet, container]", gate)
                self.assertIn('NEEDS_JSON: ${{ toJSON(needs) }}', gate)
                self.assertIn('keys == ["build-vet", "container"] and all(.[]; .result == "success")', gate)
                self.assertEqual(workflow.count("timeout-minutes: 20"), 3)
                self.assertEqual(workflow.count("persist-credentials: false"), 2)
                self.assertNotIn("continue-on-error", workflow)

    def test_frontend_export_carries_the_shared_markdown_display_fixture(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / distribution.CONFIG).read_text())
        source = "schemas/fixtures/markdown-display-v1.json"
        self.assertIn([source, "tests/fixtures/markdown-display-v1.json"], config["components"]["frontend"]["paths"])
        fixture = json.loads((root / source).read_text())
        self.assertEqual(fixture["version"], 1)
        self.assertGreater(len(fixture["cases"]), 30)

    def test_frontend_export_carries_event_and_tool_display_fixtures(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / distribution.CONFIG).read_text())
        for name, minimum in [("event-display-v1", 12), ("tool-display-v1", 27)]:
            source = f"schemas/fixtures/{name}.json"
            self.assertIn([source, f"tests/fixtures/{name}.json"], config["components"]["frontend"]["paths"])
            fixture = json.loads((root / source).read_text())
            self.assertEqual(fixture["version"], 1)
            self.assertGreaterEqual(len(fixture["cases"]), minimum)

    def test_cli_and_frontend_exports_carry_the_harness_text_fixture(self):
        root = Path(__file__).resolve().parents[1]
        config = json.loads((root / distribution.CONFIG).read_text())
        source = "schemas/fixtures/harness-text-v1.json"
        self.assertIn([source, source], config["components"]["cli"]["paths"])
        self.assertIn([source, "tests/fixtures/harness-text-v1.json"], config["components"]["frontend"]["paths"])
        fixture = json.loads((root / source).read_text())
        self.assertEqual(fixture["version"], 1)
        self.assertGreaterEqual(len(fixture["cases"]), 30)


class FakeClock:
    """A clock that moves only when the code under test sleeps."""

    def __init__(self, on_sleep=None):
        self.now = 0.0
        self.sleeps = []
        self.on_sleep = on_sleep

    def __call__(self):
        return self.now

    def sleep(self, seconds):
        self.sleeps.append(seconds)
        self.now += seconds
        if self.on_sleep:
            self.on_sleep(len(self.sleeps))


class ReleaseTagTests(SourceFixture):
    """The tag command, run offline against a local source and a bare CLI repository."""

    def setUp(self):
        super().setUp()
        self.verification = {}

    def change(self, text):
        self.put("cli/source.txt", text)
        return self.commit()

    def source_tag(self, name, commit, email=OWNER, lightweight=False):
        with patch.dict(os.environ, {"GIT_COMMITTER_EMAIL": email}):
            if lightweight:
                distribution.git(self.source, "tag", name, commit)
            else:
                distribution.git(self.source, "tag", "-a", "-m", f"CXTHub {name}", name, commit)
        return distribution.git(self.source, "rev-parse", f"refs/tags/{name}").decode().strip()

    def mirror_tag(self, name, commit, message=None):
        if message is None:
            distribution.git(self.remote, "tag", name, commit)
        else:
            distribution.git(self.remote, "tag", "-a", "-m", message, name, commit)
        return distribution.git(self.remote, "rev-parse", f"refs/tags/{name}").decode().strip()

    def mirror_tags(self):
        return distribution.remote_tags(self.root, str(self.remote))

    def fake_github(self, endpoint, source=False):
        if endpoint == "repos/wnsdy95/cxthub-cli":
            return {"full_name": "wnsdy95/cxthub-cli", "visibility": "public", "archived": False, "fork": False, "default_branch": "main"}
        prefix = f"repos/{distribution.SOURCE}/git/tags/"
        self.assertTrue(endpoint.startswith(prefix), endpoint)
        self.assertTrue(source, "the source tag is read with the source token")
        tag_object = endpoint[len(prefix):]
        text = distribution.git(self.source, "cat-file", "tag", tag_object).decode()
        headers = dict(line.split(" ", 1) for line in text.split("\n\n", 1)[0].splitlines())
        email = re.search(r"<([^>]*)>", headers["tagger"]).group(1)
        return {"sha": tag_object, "tag": headers["tag"], "object": {"type": headers["type"], "sha": headers["object"]},
                "tagger": {"email": email}, "verification": self.verification.get(tag_object, {"verified": True, "reason": "valid"})}

    def run_tag(self, name, clock=None, source=None, **options):
        clock = clock or FakeClock()
        with patch.object(distribution, "github", side_effect=self.fake_github):
            return distribution.tag(source or self.source, name, source_url=str(self.source), remote=str(self.remote), sleep=clock.sleep, clock=clock, **options)

    def mirror_exports(self):
        checkout = Path(tempfile.mkdtemp(dir=self.root))
        distribution.git(checkout, "init", "--quiet", "--template=")
        return checkout, distribution.mirror_exports(checkout, str(self.remote), "cli")

    def test_mirror_commit_maps_each_export_and_nothing_else(self):
        first_head = self.publish(self.first)
        second = self.change("second source\n")
        second_head = self.publish(second)
        third = self.change("third source\n")
        checkout, exports = self.mirror_exports()
        self.assertEqual(exports, [(second_head, second), (first_head, self.first)])
        self.assertEqual(distribution.mirror_commit(checkout, self.source, self.first, "cli", exports), first_head)
        self.assertEqual(distribution.mirror_commit(checkout, self.source, second, "cli", exports), second_head)
        self.assertIsNone(distribution.mirror_commit(checkout, self.source, third, "cli", exports))

    def test_mirror_commit_refuses_altered_bytes_with_matching_manifest(self):
        self.publish(self.first)
        manual = self.root / "manual"
        distribution.git(self.root, "clone", "--quiet", "--template=", str(self.remote), str(manual))
        (manual / "source.txt").write_text("edited in the CLI repository\n")
        distribution.git(manual, "commit", "--quiet", "-am", "edit the mirror")
        distribution.git(manual, "push", "--quiet")
        with self.assertRaisesRegex(distribution.DistributionError, "several CLI repository commits claim"):
            self.mirror_exports()
        # Only the edited commit names the source commit: its bytes are still refused.
        distribution.git(manual, "reset", "--quiet", "--soft", "HEAD~1")
        distribution.git(manual, "commit", "--quiet", "--amend", "-m", "replaced export")
        distribution.git(manual, "push", "--quiet", "--force", "origin", "HEAD:main")
        checkout, exports = self.mirror_exports()
        with self.assertRaisesRegex(distribution.DistributionError, "files differ from that export"):
            distribution.mirror_commit(checkout, self.source, self.first, "cli", exports)

    def test_mirror_exports_follow_the_first_parent_of_main(self):
        head = self.publish(self.first)
        second = self.change("second source\n")
        manual = self.root / "manual"
        distribution.git(self.root, "clone", "--quiet", "--template=", str(self.remote), str(manual))
        # A side commit keeps the first export's manifest; only main's own line counts.
        distribution.git(manual, "switch", "--quiet", "-c", "side")
        (manual / "source.txt").write_text("side edit\n")
        distribution.git(manual, "commit", "--quiet", "-am", "side edit")
        distribution.git(manual, "switch", "--quiet", "main")
        distribution.git(manual, "merge", "--quiet", "--no-ff", "-s", "ours", "-m", "merge side", "side")
        manifest = json.loads((manual / distribution.MANIFEST).read_text()) | {"source_commit": second}
        (manual / distribution.MANIFEST).write_text(json.dumps(manifest))
        distribution.git(manual, "commit", "--quiet", "-a", "--amend", "--no-edit")
        distribution.git(manual, "push", "--quiet", "origin", "HEAD:main")
        merge = distribution.revision(manual, "HEAD")
        _, exports = self.mirror_exports()
        self.assertEqual(exports, [(merge, second), (head, self.first)])

    def test_mirror_exports_refuses_duplicate_or_missing_provenance(self):
        head = self.publish(self.first)
        manual = self.root / "manual"
        distribution.git(self.root, "clone", "--quiet", "--template=", str(self.remote), str(manual))
        for change, error in [
            (lambda: (manual / distribution.MANIFEST).unlink(), "has no .cxthub-source.json"),
            (lambda: (manual / distribution.MANIFEST).write_text(json.dumps({"component": "backend", "source_repository": distribution.SOURCE, "source_commit": self.first})), "no valid provenance"),
            (lambda: (manual / distribution.MANIFEST).write_text(json.dumps({"component": "cli", "source_repository": "someone/else", "source_commit": self.first})), "no valid provenance"),
            (lambda: (manual / distribution.MANIFEST).write_text("not json"), "unreadable"),
        ]:
            with self.subTest(error=error):
                distribution.git(manual, "reset", "--quiet", "--hard", head)
                change()
                distribution.git(manual, "add", "-A")
                distribution.git(manual, "commit", "--quiet", "-m", "bad provenance")
                distribution.git(manual, "push", "--quiet", "--force", "origin", "HEAD:main")
                checkout = Path(tempfile.mkdtemp(dir=self.root))
                distribution.git(checkout, "init", "--quiet", "--template=")
                with self.assertRaisesRegex(distribution.DistributionError, error):
                    distribution.mirror_exports(checkout, str(self.remote), "cli")

    def test_release_tag_is_created_at_the_export_and_a_retry_changes_nothing(self):
        head = self.publish(self.first)
        tag_object = self.source_tag("v0.4.0", self.first)
        plan = self.run_tag("v0.4.0", expect_commit=self.first)
        self.assertEqual((plan["status"], plan["mirror_commit"], plan["source_commit"], plan["signed"]), ("ready", head, self.first, True))
        self.assertEqual(self.mirror_tags(), {}, "a plan writes nothing")
        result = self.run_tag("v0.4.0", expect_commit=self.first, push=True)
        self.assertEqual(result["status"], "created")
        created = self.mirror_tags()["v0.4.0"]
        self.assertEqual(created[1], head)
        self.assertNotEqual(created[0], head, "the tag is annotated")
        message = distribution.git(self.remote, "cat-file", "tag", created[0]).decode()
        self.assertIn(f"Exported from {distribution.SOURCE} v0.4.0 (tag object {tag_object}, commit {self.first}).", message)
        self.assertNotIn("not signed", message)
        for push in [False, True]:
            with self.subTest(push=push):
                self.assertEqual(self.run_tag("v0.4.0", push=push)["status"], "present")
                self.assertEqual(self.mirror_tags()["v0.4.0"], created)

    def test_existing_tag_at_another_commit_is_refused_and_left_alone(self):
        first_head = self.publish(self.first)
        second = self.change("second source\n")
        self.publish(second)
        planted = self.mirror_tag("v0.4.0", first_head, "planted by hand")
        self.source_tag("v0.4.0", second)
        for push in [False, True]:
            with self.subTest(push=push), self.assertRaisesRegex(distribution.DistributionError, "tags are immutable, so nothing was changed"):
                self.run_tag("v0.4.0", push=push)
        self.assertEqual(self.mirror_tags()["v0.4.0"], (planted, first_head))

    def test_concurrent_tag_creation_is_not_overwritten(self):
        first_head = self.publish(self.first)
        second = self.change("second source\n")
        second_head = self.publish(second)
        self.source_tag("v0.4.0", second)
        original_git = distribution.git
        for elsewhere in [False, True]:
            if "v0.4.0" in self.mirror_tags():
                distribution.git(self.remote, "tag", "-d", "v0.4.0")
            target = first_head if elsewhere else second_head

            def concurrent(root, *arguments, data=None):
                if arguments[:1] == ("push",) and arguments[-1].startswith("refs/tags/"):
                    original_git(self.remote, "tag", "-a", "-m", "another run", "v0.4.0", target)
                return original_git(root, *arguments, data=data)

            with self.subTest(elsewhere=elsewhere), patch.object(distribution, "git", side_effect=concurrent):
                if elsewhere:
                    with self.assertRaisesRegex(distribution.DistributionError, "tags are immutable"):
                        self.run_tag("v0.4.0", push=True)
                else:
                    self.assertEqual(self.run_tag("v0.4.0", push=True)["status"], "present")
            self.assertEqual(self.mirror_tags()["v0.4.0"][1], target)

    def test_untrusted_tags_are_refused(self):
        self.publish(self.first)
        distribution.git(self.source, "switch", "--quiet", "-c", "side")
        side = self.change("side branch\n")
        distribution.git(self.source, "switch", "--quiet", "main")
        unsigned = self.source_tag("v0.5.0", self.first)
        self.verification[unsigned] = {"verified": False, "reason": "unsigned"}
        invalid = self.source_tag("v0.5.1", self.first)
        self.verification[invalid] = {"verified": True, "reason": "expired_key"}
        self.source_tag("v0.4.0", self.first, lightweight=True)
        self.source_tag("v0.5.2", self.first, email="someone@example.com")
        self.source_tag("v0.5.3", self.first, email="1+wnsdy95@users.noreply.github.com")
        self.source_tag("v2.0.0", self.first)
        self.source_tag("v0.5.4", side)
        for name, error in [("v0.4.0", "lightweight"), ("v0.5.0", "no signature GitHub verified"), ("v0.5.1", "no signature GitHub verified"),
                            ("v0.5.2", "not the owner's tagger identity"), ("v0.5.3", "not the owner's tagger identity"),
                            ("v2.0.0", "major version 0 or 1"), ("v0.4", "is not a vX.Y.Z"), ("v0.5.4", "not on main"), ("v0.9.9", "has no tag")]:
            for push in [False, True]:
                with self.subTest(name=name, push=push), self.assertRaisesRegex(distribution.DistributionError, error):
                    self.run_tag(name, push=push)
        self.assertEqual(self.mirror_tags(), {})

    def test_allow_unsigned_waives_only_the_signature(self):
        self.publish(self.first)
        unsigned = self.source_tag("v0.3.0", self.first)
        self.verification[unsigned] = {"verified": False, "reason": "unsigned"}
        with self.assertRaisesRegex(distribution.DistributionError, "no signature"):
            self.run_tag("v0.3.0", push=True)
        stranger = self.source_tag("v0.3.1", self.first, email="someone@example.com")
        self.verification[stranger] = {"verified": False, "reason": "unsigned"}
        self.source_tag("v0.3.2", self.first, lightweight=True)
        backfill = {"v0.3.0": unsigned, "v0.3.1": stranger, "v0.3.2": self.first}
        with patch.dict(distribution.UNSIGNED_BACKFILL, backfill, clear=True):
            for name, error in [("v0.3.1", "tagger identity"), ("v0.3.2", "lightweight")]:
                with self.subTest(name=name), self.assertRaisesRegex(distribution.DistributionError, error):
                    self.run_tag(name, push=True, allow_unsigned=True)
            result = self.run_tag("v0.3.0", push=True, allow_unsigned=True)
        self.assertEqual((result["status"], result["signed"]), ("created", False))
        tag_object = self.mirror_tags()["v0.3.0"][0]
        self.assertIn("The source tag is not signed", distribution.git(self.remote, "cat-file", "tag", tag_object).decode())

    def test_allow_unsigned_covers_only_the_tags_made_before_signing(self):
        self.assertEqual(distribution.UNSIGNED_BACKFILL, {"v0.2.0": "9fa926bec32f092e46ed909f87a1dc950ba7beeb",
                                                          "v0.3.0": "55a683afdc06ae8ad0882de135115a31fa068d76"})
        self.publish(self.first)
        # An unsigned owner tag outside the list, and one named v0.3.0 whose
        # tag object is not the listed one, as an agent with the owner's
        # credentials could make.
        for name in ["v0.3.1", "v0.3.0"]:
            unsigned = self.source_tag(name, self.first)
            self.verification[unsigned] = {"verified": False, "reason": "unsigned"}
            for push in [False, True]:
                with self.subTest(name=name, push=push), self.assertRaisesRegex(distribution.DistributionError, "allow_unsigned covers only the tag objects of v0.2.0, v0.3.0"):
                    self.run_tag(name, push=push, allow_unsigned=True)
        self.assertEqual(self.mirror_tags(), {})

    def test_waits_until_the_export_appears_then_is_ready(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.source_tag("v0.4.0", second)
        clock = FakeClock(on_sleep=lambda count: self.publish(second) if count == 2 else None)
        plan = self.run_tag("v0.4.0", clock=clock, expect_commit=second, wait=2400)
        self.assertEqual(plan["status"], "ready")
        self.assertEqual(plan["mirror_commit"], distribution.remote_head(self.source, str(self.remote)))
        self.assertEqual(clock.sleeps, [distribution.POLL_SECONDS] * 2)
        self.assertEqual(plan["waited_seconds"], 2 * distribution.POLL_SECONDS)

    def test_pending_when_the_wait_ends_without_an_export(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.source_tag("v0.4.0", second)
        clock = FakeClock()
        with self.assertRaisesRegex(distribution.DistributionError, "is pending: after 100 seconds"):
            self.run_tag("v0.4.0", clock=clock, wait=100, push=True)
        self.assertEqual(clock.sleeps, [30, 30, 30, 10])
        self.assertEqual(self.mirror_tags(), {})

    def test_source_tag_that_moves_during_the_wait_is_refused_at_the_next_poll(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.source_tag("v0.4.0", second)

        def move(count):
            with patch.dict(os.environ, {"GIT_COMMITTER_EMAIL": OWNER}):
                distribution.git(self.source, "tag", "-f", "-a", "-m", "moved", "v0.4.0", self.first)

        clock = FakeClock(on_sleep=move)
        with self.assertRaisesRegex(distribution.DistributionError, "changed while it was being mirrored"):
            self.run_tag("v0.4.0", clock=clock, wait=2400)
        self.assertEqual(clock.sleeps, [distribution.POLL_SECONDS])

    def test_wrong_version_or_tag_elsewhere_is_refused_before_the_wait(self):
        head = self.publish(self.first)
        self.mirror_tag("v0.3.0", head, f"cxt v0.3.0\n\nExported from {distribution.SOURCE} v0.3.0 (tag object {'1' * 40}, commit {self.first}).\n")
        second = self.change("second source\n")  # not exported yet
        self.source_tag("v0.30.0", second)
        self.mirror_tag("v0.4.0", head, "planted by hand")
        self.source_tag("v0.4.0", second)
        # v0.4.0 is the version before v0.30.0, since the monorepo has it.
        for name, error in [("v0.30.0", "skips versions after v0.4.0"), ("v0.4.0", "tags are immutable, so nothing was changed")]:
            for push in [False, True]:
                clock = FakeClock()
                with self.subTest(name=name, push=push), self.assertRaisesRegex(distribution.DistributionError, error):
                    self.run_tag(name, clock=clock, wait=2400, push=push)
                self.assertEqual(clock.sleeps, [])

    def test_passed_over_commit_is_refused_at_once(self):
        self.publish(self.first)
        second = self.change("second source\n")
        third = self.change("third source\n")
        self.publish(third)
        self.source_tag("v0.4.0", second)
        clock = FakeClock()
        with self.assertRaisesRegex(distribution.DistributionError, "passed over without exporting"):
            self.run_tag("v0.4.0", clock=clock, wait=2400)
        self.assertEqual(clock.sleeps, [])
        # A tag on a commit the CLI repository has not reached yet is waited for instead.
        fourth = self.change("fourth source\n")
        self.source_tag("v0.4.1", fourth)
        with self.assertRaisesRegex(distribution.DistributionError, "is pending"):
            self.run_tag("v0.4.1", wait=0)

    def test_passed_over_is_found_when_the_checkout_is_older_than_the_export(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.source_tag("v0.4.0", second)
        # The job's checkout of main was taken before main moved on and the
        # CLI repository exported the later commit.
        stale = self.root / "stale"
        distribution.git(self.root, "clone", "--quiet", "--template=", str(self.source), str(stale))
        third = self.change("third source\n")
        self.publish(third)
        self.assertFalse(distribution.git_succeeds(stale, "cat-file", "-e", f"{third}^{{commit}}"))
        clock = FakeClock()
        with self.assertRaisesRegex(distribution.DistributionError, f"passed over without exporting: the CLI repository's main exports {third}"):
            self.run_tag("v0.4.0", clock=clock, wait=2400, source=stale)
        self.assertEqual(clock.sleeps, [])

    def test_expect_commit_mismatch_is_refused(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.publish(second)
        self.source_tag("v0.4.0", self.first)
        with self.assertRaisesRegex(distribution.DistributionError, f"points at {self.first}, not at {second}"):
            self.run_tag("v0.4.0", expect_commit=second, push=True)
        self.assertEqual(self.mirror_tags(), {})

    def test_source_tag_that_moves_before_the_push_is_refused(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.publish(second)
        self.source_tag("v0.4.0", second)
        original = distribution.remote_tags
        reads = []

        def moving(root, remote):
            if remote == str(self.source):
                reads.append(remote)
                if len(reads) == 2:
                    with patch.dict(os.environ, {"GIT_COMMITTER_EMAIL": OWNER}):
                        distribution.git(self.source, "tag", "-f", "-a", "-m", "moved", "v0.4.0", self.first)
            return original(root, remote)

        with patch.object(distribution, "remote_tags", side_effect=moving), self.assertRaisesRegex(distribution.DistributionError, "changed while it was being mirrored"):
            self.run_tag("v0.4.0", push=True)
        self.assertEqual(self.mirror_tags(), {})

    def test_source_tag_made_again_at_the_same_commit_before_the_push_is_refused(self):
        self.publish(self.first)
        second = self.change("second source\n")
        self.publish(second)
        self.source_tag("v0.4.0", second)
        original = distribution.remote_tags
        reads = []

        def remade(root, remote):
            if remote == str(self.source):
                reads.append(remote)
                if len(reads) == 2:
                    with patch.dict(os.environ, {"GIT_COMMITTER_EMAIL": OWNER}):
                        distribution.git(self.source, "tag", "-f", "-a", "-m", "made again", "v0.4.0", second)
            return original(root, remote)

        with patch.object(distribution, "remote_tags", side_effect=remade), self.assertRaisesRegex(distribution.DistributionError, "changed while it was being mirrored"):
            self.run_tag("v0.4.0", push=True)
        self.assertEqual(self.mirror_tags(), {})

    def test_replayed_or_nested_tag_object_is_refused(self):
        head = self.publish(self.first)
        self.source_tag("v0.3.0", self.first)
        self.assertEqual(self.run_tag("v0.3.0", push=True)["status"], "created")
        second = self.change("second source\n")
        self.publish(second)
        old_object = distribution.git(self.source, "rev-parse", "refs/tags/v0.3.0").decode().strip()
        # A new name for v0.3.0's signed tag object, and a tag of that tag.
        distribution.git(self.source, "update-ref", "refs/tags/v0.4.0", old_object)
        with patch.dict(os.environ, {"GIT_COMMITTER_EMAIL": OWNER}):
            distribution.git(self.source, "-c", "advice.nestedTag=false", "tag", "-a", "-m", "CXTHub v0.3.1", "v0.3.1", "v0.3.0")
        for name in ["v0.4.0", "v0.3.1"]:
            for push in [False, True]:
                with self.subTest(name=name, push=push), self.assertRaisesRegex(distribution.DistributionError, "describes tag object .* differently"):
                    self.run_tag(name, push=push)
        self.assertEqual(sorted(self.mirror_tags()), ["v0.3.0"])
        self.assertEqual(self.mirror_tags()["v0.3.0"][1], head)

    def test_tag_object_must_match_its_name_type_and_commit(self):
        tag_object, commit = "1" * 40, "2" * 40
        good = {"sha": tag_object, "tag": "v0.4.0", "object": {"type": "commit", "sha": commit}, "tagger": {"email": OWNER}, "verification": {"verified": True, "reason": "valid"}}
        for change in [{"sha": "3" * 40}, {"tag": "v0.3.0"}, {"object": {"type": "tag", "sha": commit}}, {"object": {"type": "commit", "sha": "3" * 40}}, {"object": None}]:
            with self.subTest(change=change), patch.object(distribution, "github", return_value=good | change), patch.object(distribution, "is_ancestor", return_value=True):
                with self.assertRaisesRegex(distribution.DistributionError, "differently"):
                    distribution.check_release_tag(self.source, "v0.4.0", tag_object, commit, commit)
        with patch.object(distribution, "github", return_value=good), patch.object(distribution, "is_ancestor", return_value=True):
            self.assertTrue(distribution.check_release_tag(self.source, "v0.4.0", tag_object, commit, commit))

    def test_push_that_leaves_no_tag_is_reported(self):
        self.publish(self.first)
        self.source_tag("v0.4.0", self.first)
        original_git = distribution.git

        def dropped(root, *arguments, data=None):
            if arguments[:1] == ("push",) and arguments[-1].startswith("refs/tags/"):
                return b""
            return original_git(root, *arguments, data=data)

        with patch.object(distribution, "git", side_effect=dropped), self.assertRaisesRegex(distribution.DistributionError, "is not at .* after the push"):
            self.run_tag("v0.4.0", push=True)

    def test_version_step_rule(self):
        cases = [
            ([], ["v0.2.0", "v0.3.0", "v1.0.0-rc.1"], []),
            (["v0.3.0", "v0.2.0"], ["v0.3.1", "v0.4.0", "v1.0.0", "v0.3.1-rc.1", "v0.4.0-rc.0"],
             ["v0.3.0", "v0.2.9", "v0.30.0", "v0.3.2", "v0.5.0", "v2.0.0", "v0.3.0-rc.9"]),
            (["v0.3.0", "v0.4.0-rc.1"], ["v0.4.0-rc.2", "v0.4.0", "v0.4.1", "v0.5.0", "v1.0.0"],
             ["v0.4.0-rc.1", "v0.4.0-rc.0", "v0.3.1", "v0.6.0"]),
        ]
        for existing, allowed, refused in cases:
            for name in allowed:
                with self.subTest(existing=existing, name=name):
                    distribution.check_version_step(name, existing)
            for name in refused:
                with self.subTest(existing=existing, name=name), self.assertRaises(distribution.DistributionError):
                    distribution.check_version_step(name, existing)
        # Release tags of the monorepo count as the versions before a new one.
        for mirrored, released, allowed, refused in [
            (["v0.3.0"], ["v0.3.0", "v0.4.0"], ["v0.4.1", "v0.5.0", "v1.0.0", "v0.4.1-rc.1", "v0.3.1", "v0.4.0"], ["v0.30.0", "v0.4.2", "v0.6.0", "v0.3.0"]),
            ([], ["v0.1.0", "v0.1.1", "v0.2.0", "v0.3.0"], ["v0.2.0", "v0.3.0", "v0.3.1", "v0.4.0"], ["v0.30.0", "v0.5.0", "v0.2.2"]),
            # A monorepo tag that skipped ahead is not a version before another.
            (["v0.3.0"], ["v0.30.0", "v0.3.0"], ["v0.3.1", "v0.4.0"], ["v0.30.0", "v0.31.0", "v0.30.1"]),
            ([], ["v0.3.0", "v0.30.0"], ["v0.3.1", "v0.4.0"], ["v0.31.0", "v0.30.1"]),
            (["v0.3.0"], ["v0.4.0-rc.1", "v0.4.0-rc.2"], ["v0.4.0", "v0.4.0-rc.3", "v0.4.1", "v0.5.0"], ["v0.4.2", "v0.6.0"]),
        ]:
            for name in allowed:
                with self.subTest(mirrored=mirrored, released=released, name=name):
                    distribution.check_version_step(name, mirrored, released)
            for name in refused:
                with self.subTest(mirrored=mirrored, released=released, name=name), self.assertRaises(distribution.DistributionError):
                    distribution.check_version_step(name, mirrored, released)
        head = self.publish(self.first)
        self.mirror_tag("v0.3.0", head, f"cxt v0.3.0\n\nExported from {distribution.SOURCE} v0.3.0 (tag object {'1' * 40}, commit {self.first}).\n")
        second = self.change("second source\n")
        self.publish(second)
        self.source_tag("v0.30.0", second)
        for push in [False, True]:
            with self.subTest(push=push), self.assertRaisesRegex(distribution.DistributionError, "skips versions after v0.3.0"):
                self.run_tag("v0.30.0", push=push)

    def test_next_version_follows_a_release_the_cli_repository_could_not_carry(self):
        self.publish(self.first)
        self.source_tag("v0.3.0", self.first)
        self.assertEqual(self.run_tag("v0.3.0", push=True)["status"], "created")
        second = self.change("second source\n")
        self.source_tag("v0.4.0", second)
        third = self.change("third source\n")
        third_head = self.publish(third)
        with self.assertRaisesRegex(distribution.DistributionError, "passed over without exporting"):
            self.run_tag("v0.4.0", push=True)
        # The documented recovery: the next version on the exported commit.
        self.source_tag("v0.4.1", third)
        report = self.run_tag("v0.4.1", check=True)
        self.assertEqual((report["mirror_commit"], report["signed"]), (third_head, True))
        self.assertNotIn("problem", report)
        result = self.run_tag("v0.4.1", push=True)
        self.assertEqual((result["status"], result["mirror_commit"]), ("created", third_head))
        self.assertEqual(sorted(self.mirror_tags()), ["v0.3.0", "v0.4.1"])
        self.source_tag("v0.40.0", third)
        with self.assertRaisesRegex(distribution.DistributionError, "skips versions after v0.4.1"):
            self.run_tag("v0.40.0", push=True)

    def test_pinned_tagger_emails(self):
        self.assertEqual(distribution.OWNER_TAGGER_EMAILS, {"wnsdy95@users.noreply.github.com", "63093692+wnsdy95@users.noreply.github.com"})
        tag_object, commit = "1" * 40, "2" * 40
        for email, accepted in [("wnsdy95@users.noreply.github.com", True), (OWNER, True), ("1+wnsdy95@users.noreply.github.com", False),
                                ("63093692+wnsdy95@users.noreply.github.com.example", False), ("WNSDY95@users.noreply.github.com", False),
                                ("noreply@anthropic.com", False), (None, False)]:
            info = {"sha": tag_object, "tag": "v0.4.0", "object": {"type": "commit", "sha": commit}, "tagger": {"email": email}, "verification": {"verified": True, "reason": "valid"}}
            with self.subTest(email=email), patch.object(distribution, "github", return_value=info), patch.object(distribution, "is_ancestor", return_value=True):
                if accepted:
                    self.assertTrue(distribution.check_release_tag(self.source, "v0.4.0", tag_object, commit, commit))
                else:
                    with self.assertRaisesRegex(distribution.DistributionError, "tagger identity"):
                        distribution.check_release_tag(self.source, "v0.4.0", tag_object, commit, commit)

    def test_audit_of_existing_tags_warns_and_does_not_fail(self):
        head = self.publish(self.first)
        self.mirror_tag("v0.1.0", head)
        self.mirror_tag("v0.2.0", head, "made by hand")
        self.mirror_tag("v0.2.1", head, f"cxt v0.2.1\n\nExported from {distribution.SOURCE} v0.2.1 (tag object {'1' * 40}, commit {self.first}).\n")
        second = self.change("second source\n")
        self.publish(second)
        self.source_tag("v0.3.0", second)
        result = self.run_tag("v0.3.0", push=True)
        self.assertEqual(result["status"], "created")
        self.assertEqual(len(result["warnings"]), 2, result["warnings"])
        self.assertIn("v0.1.0 is a lightweight tag", result["warnings"][0])
        self.assertIn("v0.2.0", result["warnings"][1])
        # The tag this run made explains itself.
        self.assertEqual(self.run_tag("v0.3.0")["warnings"], result["warnings"])
        # A message in the right form that names another tag or source commit.
        self.mirror_tag("v0.2.2", head, f"cxt v0.2.2\n\nExported from {distribution.SOURCE} v0.2.9 (tag object {'1' * 40}, commit {self.first}).\n")
        self.mirror_tag("v0.2.3", head, f"cxt v0.2.3\n\nExported from {distribution.SOURCE} v0.2.3 (tag object {'1' * 40}, commit {second}).\n")
        warnings = self.run_tag("v0.3.0")["warnings"]
        self.assertEqual(len(warnings), 4, warnings)
        for name, warning in zip(["v0.2.2", "v0.2.3"], warnings[2:]):
            self.assertIn(f"CLI repository tag {name} at {head} does not name {distribution.SOURCE} {name} at {self.first}", warning)

    def test_check_is_read_only_and_names_the_commit_to_tag(self):
        head = self.publish(self.first)
        before = (distribution.git(self.source, "for-each-ref").decode(), distribution.git(self.remote, "for-each-ref").decode())
        report = self.run_tag("v0.4.0", check=True)
        self.assertEqual((report["status"], report["mirror_head"], report["mirror_head_source_commit"], report["on_main"]), ("check", head, self.first, True))
        self.assertEqual(report["command"], f'git tag -s v0.4.0 -m "CXTHub v0.4.0" {self.first} && git push origin v0.4.0')
        self.source_tag("v0.4.0", self.first)
        before = (distribution.git(self.source, "for-each-ref").decode(), before[1])
        report = self.run_tag("v0.4.0", check=True)
        self.assertEqual((report["source_commit"], report["mirror_commit"], report["signed"]), (self.first, head, True))
        self.assertNotIn("problem", report)
        self.assertEqual(before, (distribution.git(self.source, "for-each-ref").decode(), distribution.git(self.remote, "for-each-ref").decode()))

    def test_check_reports_a_refused_tag_and_refuses_a_skipped_version(self):
        head = self.publish(self.first)
        unsigned = self.source_tag("v0.4.0", self.first)
        self.verification[unsigned] = {"verified": False, "reason": "unsigned"}
        report = self.run_tag("v0.4.0", check=True)
        self.assertEqual((report["source_commit"], report["mirror_commit"]), (self.first, head))
        self.assertIn("no signature GitHub verified", report["problem"])
        self.assertNotIn("signed", report)
        self.mirror_tag("v0.3.0", head, f"cxt v0.3.0\n\nExported from {distribution.SOURCE} v0.3.0 (tag object {'1' * 40}, commit {self.first}).\n")
        for name in ["v0.30.0", "v0.6.0"]:
            with self.subTest(name=name), self.assertRaisesRegex(distribution.DistributionError, "skips versions after v0.4.0"):
                self.run_tag(name, check=True)

    def test_command_line_keeps_tag_options_to_the_tag_command(self):
        script = str(Path(__file__).with_name("distribute-repositories.py"))
        for arguments, error in [(["tag"], "tag requires --tag"), (["tag", "--tag", "v0.4.0", "--ref", "HEAD"], "--ref"),
                                 (["tag", "--tag", "v0.4.0", "--check", "--push"], "--check only reports"),
                                 (["tag", "--tag", "v0.4.0", "--wait", "-1"], "--wait takes a number of seconds of 0 or more"),
                                 (["tag", "--tag", "v0.4.0", "--expect-commit", "abc"], "full commit SHA"),
                                 (["export", "--ref", "HEAD", "--push"], "belong to the tag command"), (["publish"], "publish requires --ref")]:
            with self.subTest(arguments=arguments):
                result = subprocess.run([sys.executable, script, *arguments], stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertIn(error, result.stderr)


class WorkflowTests(unittest.TestCase):
    """The workflows that mirror tags and announce versions, read as text."""

    def read(self, name):
        return (ROOT / ".github/workflows" / name).read_text()

    def jobs(self, name):
        """{job id: text} of a workflow's jobs."""
        parts = re.split(r"^  ([A-Za-z0-9_-]+):\n", self.read(name).split("\njobs:\n", 1)[1], flags=re.M)
        return dict(zip(parts[1::2], parts[2::2]))

    def test_only_jobs_of_the_main_only_environment_read_the_sync_key(self):
        readers = []
        for path in sorted((ROOT / ".github/workflows").glob("*.y*ml")):
            for job, text in self.jobs(path.name).items():
                if "REPOSITORY_SYNC_APP_PRIVATE_KEY" in text:
                    readers.append((path.name, job))
                    with self.subTest(workflow=path.name, job=job):
                        self.assertIn("\n    environment: repository-sync\n", text)
        self.assertEqual(readers, [("distribute.yml", "synchronize"), ("release-tag.yml", "tag")])
        plan = self.jobs("release-tag.yml")["plan"]
        for forbidden in ["secrets.", "environment:", "create-github-app-token"]:
            self.assertNotIn(forbidden, plan)

    def test_every_action_is_pinned_to_a_commit(self):
        for name in ["distribute.yml", "release-tag.yml", "release.yml"]:
            for use in re.findall(r"uses: (\S+)", self.read(name)):
                with self.subTest(workflow=name, use=use):
                    self.assertRegex(use, r"@[0-9a-f]{40}$")

    def test_release_tag_runs_mains_workflow_after_the_owners_release(self):
        workflow = self.read("release-tag.yml")
        self.assertIn("name: Mirror release tag\n", workflow)
        self.assertIn("  workflow_run:\n    workflows: [Release]\n    types: [completed]\n", workflow)
        self.assertNotIn("branches:", workflow)
        self.assertNotIn("push:", workflow)
        self.assertNotIn("pull_request", workflow)
        self.assertEqual(workflow.count("ref: main"), 2)
        self.assertNotIn("ref: ${{", workflow)
        for condition in ["github.repository == 'wnsdy95/cxthub'", "vars.REPOSITORY_SYNC_ENABLED == 'true'", "vars.CLI_RELEASE_TAGS_ENABLED == 'true'",
                          "github.event.workflow_run.event == 'push'", "github.event.workflow_run.conclusion == 'success'",
                          "github.event.workflow_run.head_repository.full_name == github.repository",
                          "github.event.workflow_run.actor.login == github.repository_owner",
                          "github.event_name == 'workflow_dispatch' && github.ref == 'refs/heads/main'", "github.actor == github.repository_owner"]:
            self.assertIn(condition, workflow)
        self.assertIn("RUN_TAG: ${{ github.event.workflow_run.head_branch }}", workflow)
        self.assertIn("RUN_COMMIT: ${{ github.event.workflow_run.head_sha }}", workflow)
        self.assertIn("\nconcurrency:\n  group: cli-release-tag-${{ github.event.workflow_run.head_branch || inputs.tag }}\n  cancel-in-progress: false\n", workflow)
        self.assertIn("permissions:\n  contents: read\n", workflow)
        self.assertEqual(list(self.jobs("release-tag.yml")), ["plan", "tag", "go-proxy"])
        self.assertIn("    timeout-minutes: 50\n", self.jobs("release-tag.yml")["plan"])

    def test_release_runbook_waits_for_every_job_of_the_mirror(self):
        """The release runbook's wait for "Mirror release tag" names each of its jobs."""
        runbook = " ".join((ROOT / "docs/RELEASING.md").read_text().split())
        start = 'Wait until the "Mirror release tag" run is green'
        self.assertIn(start, runbook)
        step = runbook[runbook.index(start) + len(start):]
        step = step[:step.index("Then check the Go module")]
        for job in self.jobs("release-tag.yml"):
            with self.subTest(job=job):
                self.assertRegex(step, rf"\b{re.escape(job)}\b")
        self.assertIn("skipped", step)

    def test_release_runbook_explains_the_module_tag_and_the_pkg_go_dev_refresh(self):
        """The CLI module sits at the root of the CLI repository, so its tags are plain vX.Y.Z; the runbook says so and names the URLs that show it."""
        config = json.loads((ROOT / "distrib/repositories.json").read_text())["components"]["cli"]
        # cli/ is exported to the root of the CLI repository, so cli/go.mod is its root module.
        self.assertIn(["cli/", ""], config["paths"])
        module = re.search(r"(?m)^module (\S+)$", (ROOT / "cli/go.mod").read_text()).group(1)
        self.assertEqual(module, "github.com/" + config["repository"])
        self.assertIn(f"      MODULE: {module}\n", self.read("release-tag.yml"))
        runbook = " ".join((ROOT / "docs/RELEASING.md").read_text().split())
        self.assertIn("### The module tag and pkg.go.dev", runbook)
        section = runbook.split("### The module tag and pkg.go.dev", 1)[1].split(" ## Signing and publishing", 1)[0]
        for text in [
            "Never create a `cli/vX.Y.Z` tag",
            f"`{module}`",
            f"https://proxy.golang.org/{module}/@v/vX.Y.Z.info",
            f"https://proxy.golang.org/{module}/@v/list",
            f"https://pkg.go.dev/v1/module/{module}",
            f"https://pkg.go.dev/{module}/cmd/cxt@vX.Y.Z",
            "go generate ./cmd/cxt",
        ]:
            with self.subTest(text=text):
                self.assertIn(text, section)
        # The step that checks the module points at the section.
        self.assertIn("(#the-module-tag-and-pkggodev)", runbook)

    def test_release_tag_mints_the_token_only_after_the_plan(self):
        workflow = self.read("release-tag.yml")
        wait = workflow.index("--wait 2400")
        token = workflow.index("actions/create-github-app-token@")
        push = workflow.index("--push")
        self.assertLess(wait, token)
        self.assertLess(token, push)
        self.assertEqual(workflow.count("repositories: cxthub-cli\n"), 1)
        self.assertEqual(workflow.count("create-github-app-token@"), 1)
        tag_job = self.jobs("release-tag.yml")["tag"]
        self.assertIn("create-github-app-token@", tag_job)
        self.assertTrue(tag_job.startswith("    needs: plan\n    if: needs.plan.outputs.status == 'ready'\n"), tag_job[:120])
        plan = workflow[workflow.index("id: plan"):token]
        self.assertNotIn("GH_TOKEN", plan)
        self.assertNotIn("secrets.", plan)
        self.assertIn('--expect-commit "$PLANNED_COMMIT"', tag_job)
        self.assertIn('[[ "$mirror_commit" = "$PLANNED_MIRROR_COMMIT" ]]', tag_job)
        # The waiver comes only from the owner's manual run, in both steps that run the script.
        self.assertEqual(workflow.count("options+=(--allow-unsigned)"), 2)
        self.assertEqual(workflow.count('if [ "$ALLOW_UNSIGNED" = true ]; then'), 2)
        self.assertEqual(workflow.count("ALLOW_UNSIGNED: ${{ github.event_name == 'workflow_dispatch' && inputs.allow_unsigned }}"), 2)
        self.assertEqual(workflow.count("ALLOW_UNSIGNED"), 4)
        for forbidden in ["--force", "git push", "PATCH"]:
            self.assertNotIn(forbidden, workflow)

    def test_go_proxy_jobs_hold_no_token_and_compare_the_commit(self):
        for name, fails in [("release-tag.yml", True), ("distribute.yml", False)]:
            with self.subTest(workflow=name):
                job = self.read(name).split("\n  go-proxy:\n", 1)[1]
                self.assertIn("permissions: {}", job)
                self.assertNotIn("secrets.", job)
                self.assertNotIn("token", job.lower())
                self.assertNotIn("actions/checkout", job)
                self.assertIn(".Origin.Hash", job)
                self.assertEqual("exit 1" in job, fails)
        tag_proxy = self.read("release-tag.yml").split("\n  go-proxy:\n", 1)[1]
        self.assertIn("needs: [plan, tag]", tag_proxy)
        self.assertIn("(needs.tag.result == 'success' || needs.tag.result == 'skipped') && !cancelled()", tag_proxy)
        self.assertIn("deadline=$((SECONDS + 35 * 60))", tag_proxy)
        self.assertIn("    timeout-minutes: 70\n", tag_proxy)
        proxy, pkgsite = tag_proxy.split("      - name: Check that pkg.go.dev shows the release (warning only)\n", 1)
        self.assertIn("        timeout-minutes: 45\n", proxy)
        # The warning-only check can neither fail the job nor outlast it.
        self.assertIn("        continue-on-error: true\n        timeout-minutes: 22\n", pkgsite)
        self.assertIn("deadline=$((SECONDS + 20 * 60))", pkgsite)
        self.assertIn("--max-time 20", pkgsite)
        self.assertNotIn("exit 1", pkgsite)
        self.assertIn("https://pkg.go.dev/v1/module/$MODULE", pkgsite)
        self.assertIn(".isLatest", pkgsite)
        self.assertIn("::warning title=pkg.go.dev", pkgsite)

    def test_distribution_announces_the_exported_cli_commit(self):
        workflow = self.read("distribute.yml")
        self.assertIn("cli_commit: ${{ steps.release-set.outputs.cli_commit }}", workflow)
        self.assertLess(workflow.index("actions/upload-artifact@"), workflow.index("id: release-set"))
        self.assertIn("jq -er '.components.cli.commit'", workflow)
        job = workflow.split("\n  go-proxy:\n", 1)[1]
        self.assertIn("needs: synchronize", job)
        self.assertIn("@v/$CLI_COMMIT.info", job)
        self.assertIn("::warning", job)
        self.assertNotIn("distribute-repositories.py tag", workflow)
        self.assertNotIn("push:", workflow)

    def test_release_workflow_holds_no_cross_repository_credential(self):
        workflow = self.read("release.yml")
        self.assertNotIn("REPOSITORY_SYNC", workflow)
        self.assertNotIn("create-github-app-token", workflow)

    def test_release_workflow_never_signs(self):
        """The Release workflow only makes a draft; the owner signs and publishes it
        on the owner's own computer (scripts/sign-release.sh), so CI holds no
        signing key and has only its own GITHUB_TOKEN."""
        workflow = self.read("release.yml")
        self.assertEqual(re.findall(r"secrets\.([A-Za-z0-9_]+)", workflow), ["GITHUB_TOKEN"])
        self.assertNotIn("ssh-keygen", workflow)
        self.assertNotIn("gh release", workflow)
        # It runs the signing script only to rebuild and compare, never to sign.
        self.assertEqual(re.findall(r"bash scripts/sign-release\.sh (\S+)", workflow), ["--check-reproducible"])
        config = (ROOT / ".goreleaser.yaml").read_text()
        self.assertIn("\nrelease:\n  # A draft until the owner signs and publishes it (scripts/sign-release.sh).\n  draft: true\n", config)

    def test_mirror_does_not_depend_on_a_published_release(self):
        """The Release run leaves a draft, which the owner publishes after the mirror
        may already have run, so neither the mirror workflow nor the exporter it
        runs reads GitHub Releases: they read only the tag."""
        workflow = self.read("release-tag.yml")
        exporter = (ROOT / "scripts/distribute-repositories.py").read_text()
        for text in (workflow, exporter):
            self.assertNotIn("/releases", text)
            self.assertNotIn("gh release", text)
        self.assertIn("github.event.workflow_run.conclusion == 'success'", workflow)


if __name__ == "__main__":
    unittest.main()
