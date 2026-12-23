#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import re
import subprocess
import sys
import tempfile
import time


MANIFEST = ".cxthub-source.json"
CONFIG = "distrib/repositories.json"
SOURCE = "wnsdy95/cxthub"
SOURCE_URL = f"https://github.com/{SOURCE}.git"
COMPONENTS = {"cli": "public", "backend": "private", "frontend": "private", "mcp": "private"}
BLOCKED_PARTS = {".git", ".cxt", "cxt-data", ".claude", ".codex", ".agents", "node_modules", "dist", "bin", "coverage", "playwright-report", "test-results", "__pycache__", "internal-private"}
BLOCKED_SUFFIXES = {".pem", ".key", ".p12", ".pfx", ".sqlite", ".sqlite3", ".db", ".dump", ".log", ".jsonl", ".tfstate", ".pyc"}


class DistributionError(Exception):
    pass


def run(arguments, cwd=None, data=None, env=None):
    result = subprocess.run(arguments, cwd=cwd, input=data, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    if result.returncode:
        raise DistributionError(f"{arguments[0]} failed (exit {result.returncode}); no release set was certified")
    return result.stdout


def git(root, *arguments, data=None):
    return run(["git", "-c", "core.hooksPath=/dev/null", "-c", "core.autocrlf=false", "-c", "core.safecrlf=false", "-c", "credential.helper=", "-c", "credential.https://github.com.helper=!gh auth git-credential", *arguments], cwd=root, data=data)


def revision(root, ref):
    return git(root, "rev-parse", "--verify", "--end-of-options", ref + "^{commit}").decode().strip()


def safe_path(path):
    parts = PurePosixPath(path).parts
    if not parts or path.startswith("/") or str(PurePosixPath(path)) != path or any(part in {"..", "."} for part in parts) or "\\" in path or any(ord(char) < 32 for char in path):
        raise DistributionError("unsafe export path")
    if any(part in BLOCKED_PARTS or (part.startswith(".env") and part != ".env.example") for part in parts):
        raise DistributionError(f"private/generated path in export: {path}")
    if PurePosixPath(path).suffix in BLOCKED_SUFFIXES or parts[-1] in {"credentials.json", "auth.json"} or (parts[-1] == ".mcp.json" and path != "integrations/claude-code/.mcp.json"):
        raise DistributionError(f"private/generated file in export: {path}")


def tree(root, commit):
    entries = {}
    for entry in git(root, "ls-tree", "-rz", "--full-tree", commit).split(b"\0"):
        if not entry:
            continue
        header, path = entry.split(b"\t", 1)
        mode, kind, object_id = header.decode().split()
        entries[path.decode()] = (mode, kind, object_id)
    return entries


def blobs(root, object_ids):
    object_ids = list(dict.fromkeys(object_ids))
    result = git(root, "cat-file", "--batch", data=("\n".join(object_ids) + "\n").encode())
    offset = 0
    contents = {}
    for object_id in object_ids:
        end = result.index(b"\n", offset)
        header = result[offset:end].decode().split()
        if len(header) != 3 or header[0] != object_id or header[1] != "blob":
            raise DistributionError("export object is not a blob")
        size = int(header[2])
        if size > 2 * 1024 * 1024:
            raise DistributionError("export file exceeds the 2 MiB public-source limit")
        offset = end + 1
        contents[object_id] = result[offset:offset + size]
        offset += size + 1
    return contents


def config_at(root, commit):
    config = json.loads(git(root, "show", f"{commit}:{CONFIG}"))
    if config.get("version") != 1 or config.get("source") != SOURCE or set(config.get("components", {})) != set(COMPONENTS):
        raise DistributionError("unexpected distribution contract")
    for name, visibility in COMPONENTS.items():
        component = config["components"][name]
        if component["repository"] != f"wnsdy95/cxthub-{name}" or component["visibility"] != visibility:
            raise DistributionError("unexpected distribution destination or visibility")
    return config


def export_files(root, commit, name):
    config = config_at(root, commit)
    entries = tree(root, commit)
    selected = {}
    for source, destination in config["common"] + config["components"][name]["paths"]:
        safe_path(source.rstrip("/"))
        if destination:
            safe_path(destination.rstrip("/"))
        if source.endswith("/") and destination and not destination.endswith("/"):
            raise DistributionError("directory mappings require a directory destination")
        matches = [(path, value) for path, value in entries.items() if path == source or (source.endswith("/") and path.startswith(source))]
        if not matches:
            raise DistributionError(f"missing required export input: {source}")
        for path, (mode, kind, object_id) in matches:
            target = destination + path[len(source):] if source.endswith("/") else destination
            safe_path(path)
            safe_path(target)
            if kind != "blob" or mode not in {"100644", "100755"}:
                raise DistributionError(f"symlink/submodule is not exportable: {path}")
            if target == MANIFEST or target in selected:
                raise DistributionError(f"duplicate/reserved export target: {target}")
            selected[target] = (mode, object_id)
    contents = blobs(root, [entry[1] for entry in selected.values()])
    files = {path: (mode, contents[object_id]) for path, (mode, object_id) in selected.items()}
    manifest = {
        "version": 1,
        "component": name,
        "source_repository": SOURCE,
        "source_commit": commit,
        "source_tree": git(root, "rev-parse", f"{commit}^{{tree}}").decode().strip(),
        "files": {path: {"mode": mode, "sha256": hashlib.sha256(content).hexdigest()} for path, (mode, content) in sorted(files.items())},
    }
    files[MANIFEST] = ("100644", (json.dumps(manifest, indent=2, sort_keys=True) + "\n").encode())
    return files


def write_export(files, destination):
    destination = Path(destination)
    destination.mkdir(parents=True, exist_ok=False)
    for path, (mode, content) in files.items():
        target = destination / path
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(content)
        target.chmod(int(mode[-3:], 8))


def remote_files(root, commit):
    entries = tree(root, commit)
    for path, (mode, kind, _) in entries.items():
        safe_path(path)
        if mode not in {"100644", "100755"} or kind != "blob":
            raise DistributionError("unexpected target file type")
    contents = blobs(root, [entry[2] for entry in entries.values()])
    return {path: (mode, contents[object_id]) for path, (mode, _, object_id) in entries.items()}


def remote_head(root, remote):
    refs = git(root, "ls-remote", remote).decode().splitlines()
    main = [line.split()[0] for line in refs if line.endswith("\trefs/heads/main")]
    if refs and not main:
        raise DistributionError("target is not empty but has no main; refusing bootstrap")
    return main[0] if main else None


def check_previous(source, commit, name, files):
    try:
        manifest = json.loads(files[MANIFEST][1])
        previous = manifest["source_commit"]
    except (KeyError, ValueError):
        raise DistributionError("target has no valid provenance; refusing overwrite") from None
    if not re.fullmatch(r"[0-9a-f]{40}", previous):
        raise DistributionError("invalid previous source identity")
    git(source, "merge-base", "--is-ancestor", previous, commit)
    if files != export_files(source, previous, name):
        raise DistributionError("target drift detected; preserve and port edits to the monorepo first")


def publish_component(source, commit, name, remote, files):
    with tempfile.TemporaryDirectory(prefix="cxt-distribution-publish-") as directory:
        checkout = Path(directory) / "checkout"
        write_export(files, checkout)
        git(checkout, "init", "--template=", "-b", "main")
        previous = remote_head(checkout, remote)
        if previous:
            git(checkout, "fetch", "--no-tags", remote, "refs/heads/main")
            fetched = revision(checkout, "FETCH_HEAD")
            if fetched != previous:
                raise DistributionError("target changed during preflight; retry")
            old_files = remote_files(checkout, previous)
            check_previous(source, commit, name, old_files)
            if old_files == files:
                return previous
            git(checkout, "update-ref", "refs/heads/main", previous)
        git(checkout, "add", "-f", "--all")
        git(checkout, "commit", "-m", f"build: synchronize {name} from {SOURCE}@{commit}")
        head = revision(checkout, "HEAD")
        if remote_files(checkout, head) != files:
            raise DistributionError("Git filters changed exported bytes")
        if previous:
            git(checkout, "merge-base", "--is-ancestor", previous, head)
        git(checkout, "push", f"--force-with-lease=refs/heads/main:{previous or ''}", remote, "HEAD:refs/heads/main")
        return head


def github(endpoint, source=False):
    env = os.environ.copy()
    if source and env.get("SOURCE_GITHUB_TOKEN"):
        env["GH_TOKEN"] = env["SOURCE_GITHUB_TOKEN"]
    return json.loads(run(["gh", "api", endpoint], env=env))


def ci_passed(repository, commit, source=False):
    """Whether the latest CI run of a push of this commit to main succeeded."""
    runs = github(f"repos/{repository}/actions/workflows/ci.yml/runs?head_sha={commit}&event=push&branch=main&per_page=100", source=source)["workflow_runs"]
    runs = [record for record in runs if record["head_sha"] == commit and record["head_branch"] == "main" and record["event"] == "push" and record["head_repository"]["full_name"] == repository]
    return bool(runs) and max(runs, key=lambda record: record["id"])["conclusion"] == "success"


def check_source_ci(commit):
    if not ci_passed(SOURCE, commit, source=True):
        raise DistributionError("source main has no successful latest CI run")


def check_source_eligibility(commit):
    head = github(f"repos/{SOURCE}/git/ref/heads/main", source=True)
    if head["object"]["sha"] != commit:
        raise DistributionError("publish requires the current source main commit")
    check_source_ci(commit)


def superseded(run_commit):
    """Whether main has moved past the commit whose CI run started this one.

    The CI run of the newer commit starts a distribution of its own. A run
    started by hand names no commit and is never superseded.
    """
    return bool(run_commit) and github(f"repos/{SOURCE}/git/ref/heads/main", source=True)["object"]["sha"] != run_commit


def check_destination(component, source=False):
    info = github("repos/" + component["repository"], source=source)
    if info["full_name"] != component["repository"] or info["visibility"] != component["visibility"] or info["archived"] or info["fork"] or info["default_branch"] != "main":
        raise DistributionError("target repository identity/visibility/state mismatch")


def scan_exports(root, commit, exports):
    with tempfile.TemporaryDirectory(prefix="cxt-distribution-scan-") as directory:
        scan_root = Path(directory)
        config = scan_root / "gitleaks.toml"
        config.write_bytes(git(root, "show", f"{commit}:.gitleaks.toml"))
        for name, files in exports.items():
            target = scan_root / name
            write_export(files, target)
            run(["gitleaks", "dir", "--redact", "--no-banner", "--max-decode-depth=2", "--max-archive-depth=1", "--config", str(config), str(target)])


def publish(source, commit):
    check_source_eligibility(commit)
    config = config_at(source, commit)
    exports = {name: export_files(source, commit, name) for name in COMPONENTS}
    for component in config["components"].values():
        check_destination(component)
    scan_exports(source, commit, exports)
    for name, component in config["components"].items():
        remote = "https://github.com/" + component["repository"] + ".git"
        with tempfile.TemporaryDirectory(prefix="cxt-distribution-preflight-") as directory:
            git(directory, "init", "--template=")
            head = remote_head(directory, remote)
            if head:
                git(directory, "fetch", "--no-tags", remote, "refs/heads/main")
                check_previous(source, commit, name, remote_files(directory, revision(directory, "FETCH_HEAD")))
    heads = {}
    for name, component in config["components"].items():
        check_source_eligibility(commit)
        remote = "https://github.com/" + component["repository"] + ".git"
        heads[name] = publish_component(source, commit, name, remote, exports[name])
    check_source_eligibility(commit)
    for name, component in config["components"].items():
        check_destination(component)
        remote = "https://github.com/" + component["repository"] + ".git"
        if remote_head(source, remote) != heads[name]:
            raise DistributionError("target advanced before release-set verification; do not deploy")
    return {"source_repository": SOURCE, "source_commit": commit, "components": {name: {"repository": config["components"][name]["repository"], "commit": head} for name, head in heads.items()}, "status": "published", "deployment": "not_performed", "component_ci": "must_be_checked_before_deployment"}


def verify(source, commit):
    """The released heads, each equal to the export of commit, and all checked.

    The source CI ran the packaging checks of every component on these bytes. A
    public component repository runs its own as well; a private one does not.
    """
    check_source_ci(commit)
    config = config_at(source, commit)
    heads = {}
    for name, component in config["components"].items():
        check_destination(component)
        remote = "https://github.com/" + component["repository"] + ".git"
        with tempfile.TemporaryDirectory(prefix="cxt-distribution-verify-") as directory:
            git(directory, "init", "--template=")
            git(directory, "fetch", "--no-tags", remote, "refs/heads/main")
            head = revision(directory, "FETCH_HEAD")
            if remote_files(directory, head) != export_files(source, commit, name):
                raise DistributionError("component does not match the requested release set")
            if component["visibility"] == "public" and not ci_passed(component["repository"], head):
                raise DistributionError(f"{name} CI is missing, pending or failed; do not deploy")
            heads[name] = {"repository": component["repository"], "commit": head}
    for component in heads.values():
        if remote_head(source, "https://github.com/" + component["repository"] + ".git") != component["commit"]:
            raise DistributionError("component changed during verification; retry")
    return {"source_commit": commit, "components": heads, "status": "ready_for_manual_deployment", "deployment": "not_performed"}


# Release tags of the CLI repository.
#
# The owner pushes a vX.Y.Z tag on the monorepo. The "Mirror release tag"
# workflow, which runs main's reviewed copy of this script after the Release
# workflow of that tag, then creates the same tag on the CLI repository, at the
# commit that exports the tagged source commit. It never moves or deletes a tag.

RELEASE_TAG = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-rc\.(0|[1-9][0-9]*))?")
# The owner's GitHub identities that tag releases: v0.1.x were tagged and
# verified with the first, later tags carry the second.
OWNER_TAGGER_EMAILS = frozenset({"wnsdy95@users.noreply.github.com", "63093692+wnsdy95@users.noreply.github.com"})
# The monorepo's tags made before signing was required, by tag object. The
# owner's manual run may mirror these without a signature, and no other tag:
# another unsigned tag needs a reviewed change here, not only a manual run.
UNSIGNED_BACKFILL = {"v0.2.0": "9fa926bec32f092e46ed909f87a1dc950ba7beeb", "v0.3.0": "55a683afdc06ae8ad0882de135115a31fa068d76"}
TAG_MESSAGE = re.compile(r"Exported from " + re.escape(SOURCE) + r" (\S+) \(tag object ([0-9a-f]{40}), commit ([0-9a-f]{40})\)\.")
POLL_SECONDS = 30


def release_version(name):
    """(major, minor, patch, 1 for a release or 0 for an rc, rc number), or None.

    The tuples sort as the versions do: v0.3.0-rc.1 < v0.3.0 < v0.3.1-rc.1.
    """
    match = RELEASE_TAG.fullmatch(name)
    if not match:
        return None
    major, minor, patch, rc = match.groups()
    return (int(major), int(minor), int(patch), 0 if rc is not None else 1, int(rc or 0))


def next_versions(version):
    """The (major, minor, patch) of the versions that may follow version: its
    next patch, minor or major, or its release when it is an rc. An rc of any
    of these may follow it too."""
    major, minor, patch = version[:3]
    allowed = {(major, minor, patch + 1), (major, minor + 1, 0), (major + 1, 0, 0)}
    if version[3] == 0:
        allowed.add((major, minor, patch))
    return allowed


def check_version_step(name, mirrored, released=()):
    """Refuse a version that is not the next one.

    A retraction takes effect only through a higher version, so a typo such as
    v0.30.0 would hold every later version above it. The version must be above
    the highest tag of the CLI repository (mirrored) and follow the version
    before it. That is the highest tag of the CLI repository, or a later
    release tag of the monorepo (released) when each tag in between was the
    next version too. So a release can follow one that the CLI repository
    could not carry, such as a tag on a commit that distribution passed over.
    A monorepo tag that skipped ahead is never the version before another, so
    a typo cannot reach the CLI repository through it.
    """
    new = release_version(name)
    mirror_versions = sorted((version, tag) for tag in mirrored if (version := release_version(tag)))
    previous = mirror_versions[-1] if mirror_versions else None
    if previous and new <= previous[0]:
        raise DistributionError(f"{name} is not above {previous[1]}, the highest tag of the CLI repository; tag the next version instead")
    for version, tag in sorted((version, tag) for tag in set(released) if (version := release_version(tag)) and version < new):
        if previous is None or (version > previous[0] and version[:3] in next_versions(previous[0])):
            previous = (version, tag)
    if previous is None:
        return
    allowed = next_versions(previous[0])
    if new[:3] not in allowed:
        steps = ", ".join("v%d.%d.%d" % triple for triple in sorted(allowed))
        raise DistributionError(f"{name} skips versions after {previous[1]}; the next version is one of {steps} (or an rc of one)")


def git_succeeds(root, *arguments):
    return subprocess.run(["git", "-c", "core.hooksPath=/dev/null", *arguments], cwd=root, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0


def is_ancestor(root, ancestor, descendant):
    """Whether ancestor is reachable from descendant; False when either commit is missing here."""
    for commit in (ancestor, descendant):
        if not git_succeeds(root, "cat-file", "-e", f"{commit}^{{commit}}"):
            return False
    return git_succeeds(root, "merge-base", "--is-ancestor", ancestor, descendant)


def remote_tags(root, remote):
    """{name: (tag object, peeled commit)} of a remote's tags, read with git ls-remote.

    A lightweight tag has its commit as its object.
    """
    objects, peeled = {}, {}
    for line in git(root, "ls-remote", "--tags", remote).decode().splitlines():
        object_id, ref = line.split("\t", 1)
        if not ref.startswith("refs/tags/"):
            continue
        name = ref[len("refs/tags/"):]
        if name.endswith("^{}"):
            peeled[name[:-3]] = object_id
        else:
            objects[name] = object_id
    return {name: (object_id, peeled.get(name, object_id)) for name, object_id in objects.items()}


def read_manifests(root, commits):
    """The parsed provenance manifest of each commit, read in one git cat-file --batch."""
    if not commits:
        return {}
    result = git(root, "cat-file", "--batch", data="".join(f"{commit}:{MANIFEST}\n" for commit in commits).encode())
    offset = 0
    manifests = {}
    for commit in commits:
        end = result.index(b"\n", offset)
        header = result[offset:end].decode().split()
        offset = end + 1
        if len(header) != 3 or header[1] != "blob":
            raise DistributionError(f"CLI repository commit {commit} has no {MANIFEST}; refusing to tag")
        size = int(header[2])
        try:
            manifests[commit] = json.loads(result[offset:offset + size])
        except ValueError:
            raise DistributionError(f"CLI repository commit {commit} has an unreadable {MANIFEST}; refusing to tag") from None
        offset += size + 1
    return manifests


def mirror_exports(root, remote, name):
    """[(mirror commit, source commit)] of the remote's main, newest first.

    Every commit must carry this component's provenance, and no two may claim
    the same source commit.
    """
    git(root, "fetch", "--no-tags", "--quiet", remote, "refs/heads/main")
    commits = git(root, "rev-list", "--first-parent", "FETCH_HEAD").decode().split()
    manifests = read_manifests(root, commits)
    exports = []
    seen = set()
    for commit in commits:
        manifest = manifests[commit] if isinstance(manifests[commit], dict) else {}
        source_commit = manifest.get("source_commit")
        if manifest.get("component") != name or manifest.get("source_repository") != SOURCE or not isinstance(source_commit, str) or not re.fullmatch(r"[0-9a-f]{40}", source_commit):
            raise DistributionError(f"CLI repository commit {commit} has no valid provenance; refusing to tag")
        if source_commit in seen:
            raise DistributionError(f"several CLI repository commits claim source commit {source_commit}; refusing to tag")
        seen.add(source_commit)
        exports.append((commit, source_commit))
    return exports


def mirror_commit(root, source, commit, name, exports):
    """The mirror commit that exports source commit, or None.

    The manifest alone is not trusted: the commit's files must equal a fresh
    export of the source commit, the same byte check verify() makes.
    """
    for mirror, source_commit in exports:
        if source_commit == commit:
            if remote_files(root, mirror) != export_files(source, commit, name):
                raise DistributionError(f"CLI repository commit {mirror} names source commit {commit} but its files differ from that export; refusing to tag")
            return mirror
    return None


def check_release_tag(source, name, tag_object, commit, main, allow_unsigned=False):
    """Refuse a source tag that is not an owner's release tag of a main commit.

    The tag must be annotated, named like vX.Y.Z or vX.Y.Z-rc.N with major
    version 0 or 1 (v2 and later need a /vN module path), made by one of the
    owner's tagger identities, signed with a signature GitHub verified, and on
    main. allow_unsigned waives the signature only for the tag objects of
    UNSIGNED_BACKFILL. Returns whether the tag is signed.
    """
    version = release_version(name)
    if version is None or version[0] > 1:
        raise DistributionError(f"{name} is not a vX.Y.Z or vX.Y.Z-rc.N tag with major version 0 or 1")
    if tag_object == commit:
        raise DistributionError(f"{name} is a lightweight tag; only an annotated, signed tag is mirrored")
    info = github(f"repos/{SOURCE}/git/tags/{tag_object}", source=True)
    target = info.get("object") or {}
    if info.get("sha") != tag_object or info.get("tag") != name or target.get("type") != "commit" or target.get("sha") != commit:
        raise DistributionError(f"GitHub describes tag object {tag_object} differently from {name} at {commit}; refusing to tag")
    email = (info.get("tagger") or {}).get("email")
    if email not in OWNER_TAGGER_EMAILS:
        raise DistributionError(f"{name} was tagged by {email!r}, which is not the owner's tagger identity")
    verification = info.get("verification") or {}
    signed = verification.get("verified") is True and verification.get("reason") == "valid"
    if not signed and not allow_unsigned:
        raise DistributionError(f"{name} has no signature GitHub verified (reason: {verification.get('reason')!r}); only signed tags are mirrored")
    if not signed and UNSIGNED_BACKFILL.get(name) != tag_object:
        raise DistributionError(f"{name} has no signature GitHub verified, and allow_unsigned covers only the tag objects of "
                                f"{', '.join(sorted(UNSIGNED_BACKFILL))}, made before signing was required; only signed tags are mirrored")
    if not is_ancestor(source, commit, main):
        raise DistributionError(f"{name} points at {commit}, which is not on main")
    return signed


def tag_message(name, tag_object, commit, signed):
    message = (f"cxt {name}\n\nExported from {SOURCE} {name} (tag object {tag_object}, commit {commit}).\n"
               f"The {MANIFEST} file of this commit records that source commit.\n")
    if not signed:
        message += "The source tag is not signed; the owner asked for it to be mirrored without a signature.\n"
    return message


def immutable(name, existing, target):
    return DistributionError(f"CLI repository tag {name} points at {existing}, not at {target}, the export of {SOURCE} {name}; tags are immutable, so nothing was changed")


def check_new_tag(name, commit, mirror_tags, exports, source_tags):
    """Refuse at once what no export of commit can put right.

    An existing CLI repository tag of this name must be at the export of
    commit, and a new tag must be the next version.
    """
    existing = mirror_tags.get(name)
    if not existing:
        check_version_step(name, mirror_tags, source_tags)
    elif dict(exports).get(existing[1]) != commit:
        raise DistributionError(f"CLI repository tag {name} points at {existing[1]}, which is not the export of {SOURCE} {name} at {commit}; tags are immutable, so nothing was changed")


def push_release_tag(root, remote, name, target, message):
    """Create tag name at target on the remote, never moving an existing tag.

    Returns "created", or "present" when the tag is already at target. A push
    is create-only: if another run created the tag first, the push is rejected
    and the tag is read again.
    """
    existing = remote_tags(root, remote).get(name)
    if existing:
        if existing[1] != target:
            raise immutable(name, existing[1], target)
        return "present"
    git(root, "-c", "tag.gpgSign=false", "tag", "-a", "-m", message, name, target)
    local = git(root, "rev-parse", f"refs/tags/{name}").decode().strip()
    try:
        git(root, "push", "--quiet", remote, f"refs/tags/{name}:refs/tags/{name}")
    except DistributionError:
        existing = remote_tags(root, remote).get(name)
        if existing and existing[1] == target:
            return "created" if existing[0] == local else "present"
        if existing:
            raise immutable(name, existing[1], target) from None
        raise
    existing = remote_tags(root, remote).get(name)
    if not existing or existing[1] != target:
        raise DistributionError(f"CLI repository tag {name} is not at {target} after the push; check the repository")
    return "created"


def audit_mirror_tags(root, remote, tags, exports):
    """Warnings for existing CLI repository tags that do not explain themselves.

    Each tag is checked only against its own message and its commit's
    manifest, never against the monorepo's tags now, which may have changed.
    """
    if not tags:
        return []
    git(root, "fetch", "--no-tags", "--quiet", remote, "refs/tags/*:refs/tags/*")
    sources = dict(exports)
    warnings = []
    for name in sorted(tags):
        tag_object, commit = tags[name]
        if release_version(name) is None:
            warnings.append(f"CLI repository tag {name} is not a release tag name")
            continue
        if commit not in sources:
            warnings.append(f"CLI repository tag {name} points at {commit}, which is not on main")
            continue
        if tag_object == commit:
            warnings.append(f"CLI repository tag {name} is a lightweight tag")
            continue
        match = TAG_MESSAGE.search(git(root, "cat-file", "tag", tag_object).decode(errors="replace"))
        if not match or match.group(1) != name or match.group(3) != sources[commit]:
            warnings.append(f"CLI repository tag {name} at {commit} does not name {SOURCE} {name} at {sources[commit]}, the source commit its manifest records")
    return warnings


def main_commit(source):
    for ref in ("refs/remotes/origin/main", "HEAD"):
        if git_succeeds(source, "rev-parse", "--verify", "--quiet", ref + "^{commit}"):
            return revision(source, ref)
    raise DistributionError("the source checkout has no main")


def tag(source, tag_name, expect_commit=None, wait=0, push=False, allow_unsigned=False, check=False,
        source_url=SOURCE_URL, remote=None, sleep=time.sleep, clock=time.monotonic, poll=POLL_SECONDS):
    """Mirror the monorepo's release tag tag_name onto the CLI repository.

    The tag is read only from the monorepo with git ls-remote. Without push,
    this checks everything, waits up to wait seconds for the export of the
    tagged commit, and returns the plan ("ready", or "present" when the tag is
    already there). A refusal that no export can put right comes before the
    wait, and the source tag is read again at each poll. With push, it checks
    again, reads the source tag once more and creates the tag. With check, it
    only reports, and never waits or writes.
    """
    if release_version(tag_name) is None:
        raise DistributionError(f"{tag_name!r} is not a vX.Y.Z or vX.Y.Z-rc.N tag")
    main = main_commit(source)
    config = config_at(source, main)
    component = config["components"]["cli"]
    check_destination(component, source=True)
    remote = remote or "https://github.com/" + component["repository"] + ".git"
    started = clock()
    source_tags = remote_tags(source, source_url)
    source_tag = source_tags.get(tag_name)
    with tempfile.TemporaryDirectory(prefix="cxt-distribution-tag-") as directory:
        git(directory, "init", "--quiet", "--template=")
        exports = mirror_exports(directory, remote, "cli")
        mirror_tags = remote_tags(directory, remote)
        report = {"source_repository": SOURCE, "repository": component["repository"], "tag": tag_name,
                  "warnings": audit_mirror_tags(directory, remote, mirror_tags, exports)}
        if check:
            existing = mirror_tags.get(tag_name)
            head, head_source = exports[0] if exports else (None, None)
            releases = sorted((release_version(name), name) for name in mirror_tags if release_version(name))
            report |= {"status": "check", "mirror_head": head, "mirror_head_source_commit": head_source,
                       "highest_mirror_tag": releases[-1][1] if releases else None, "mirror_has_tag": bool(existing)}
            if not existing:
                check_version_step(tag_name, mirror_tags, source_tags)
            if source_tag:
                report["source_commit"] = source_tag[1]
                report["mirror_commit"] = {source_commit: mirror for mirror, source_commit in exports}.get(source_tag[1])
                try:
                    report["signed"] = check_release_tag(source, tag_name, source_tag[0], source_tag[1], main, allow_unsigned)
                except DistributionError as error:
                    report["problem"] = str(error)
            elif head_source:
                report["on_main"] = is_ancestor(source, head_source, main)
                report["command"] = f'git tag -s {tag_name} -m "CXTHub {tag_name}" {head_source} && git push origin {tag_name}'
            return report
        if not source_tag:
            raise DistributionError(f"{SOURCE} has no tag {tag_name}")
        tag_object, commit = source_tag
        if expect_commit and commit != expect_commit:
            raise DistributionError(f"{SOURCE} {tag_name} points at {commit}, not at {expect_commit}, the commit its Release run built; refusing to tag")
        signed = check_release_tag(source, tag_name, tag_object, commit, main, allow_unsigned)
        report |= {"tag_object": tag_object, "source_commit": commit, "signed": signed}
        # Decided before the wait, so that a wrong version is refused at once
        # rather than reported as pending.
        check_new_tag(tag_name, commit, mirror_tags, exports, source_tags)
        while True:
            target = mirror_commit(directory, source, commit, "cli", exports)
            if target:
                break
            head_source = exports[0][1] if exports else None
            if head_source and head_source != commit:
                if not git_succeeds(source, "cat-file", "-e", f"{head_source}^{{commit}}"):
                    git(source, "fetch", "--no-tags", "--quiet", source_url, "refs/heads/main")
                if is_ancestor(source, commit, head_source):
                    raise DistributionError(f"{tag_name} points at {commit}, which distribution passed over without exporting: the CLI repository's main exports {head_source}, a later commit. "
                                            "The CLI repository can never carry this tag; tag the commit the CLI repository's main exports with the next version")
            waited = clock() - started
            if waited >= wait:
                raise DistributionError(f"{tag_name} is pending: after {int(waited)} seconds the CLI repository still has no export of {commit}; re-run this workflow once distribution has exported it")
            sleep(min(poll, max(1, wait - waited)))
            if remote_tags(source, source_url).get(tag_name) != source_tag:
                raise DistributionError(f"{SOURCE} {tag_name} changed while it was being mirrored; refusing to tag")
            exports = mirror_exports(directory, remote, "cli")
        report |= {"mirror_commit": target, "waited_seconds": int(clock() - started)}
        mirror_tags = remote_tags(directory, remote)
        existing = mirror_tags.get(tag_name)
        if existing:
            if existing[1] != target:
                raise immutable(tag_name, existing[1], target)
            return report | {"status": "present"}
        check_version_step(tag_name, mirror_tags, source_tags)
        if not push:
            return report | {"status": "ready"}
        # The source tag is read once more right before the push, so a tag that
        # moved since the checks is refused.
        again = remote_tags(source, source_url).get(tag_name)
        if again != source_tag:
            raise DistributionError(f"{SOURCE} {tag_name} changed while it was being mirrored; refusing to tag")
        status = push_release_tag(directory, remote, tag_name, target, tag_message(tag_name, tag_object, commit, signed))
        return report | {"status": status}


def main():
    parser = argparse.ArgumentParser(description="Export committed source, publish a CI-verified release set, or mirror a release tag onto the CLI repository. Never deploys.")
    parser.add_argument("command", choices=["export", "publish", "verify", "tag"])
    parser.add_argument("--source", type=Path, default=Path(__file__).resolve().parent.parent)
    parser.add_argument("--ref", help="source commit (export, publish, verify)")
    parser.add_argument("--component", choices=COMPONENTS)
    parser.add_argument("--output", type=Path)
    tagging = parser.add_argument_group("tag", "mirror the monorepo's release tag onto the CLI repository")
    tagging.add_argument("--tag", dest="tag_name", help="the vX.Y.Z tag, read from the monorepo with git ls-remote")
    tagging.add_argument("--expect-commit", help="refuse unless the tag points at this commit")
    tagging.add_argument("--wait", type=int, default=0, metavar="SECONDS", help="how long to wait for the export of the tagged commit")
    tagging.add_argument("--push", action="store_true", help="create the tag on the CLI repository")
    tagging.add_argument("--allow-unsigned", action="store_true", help="mirror v0.2.0 or v0.3.0, made before signing was required, without a verified signature (the owner's manual run only)")
    tagging.add_argument("--check", action="store_true", help="only report what would be tagged; never waits or writes")
    args = parser.parse_args()
    tag_options = args.tag_name or args.expect_commit or args.wait or args.push or args.allow_unsigned or args.check
    if args.command == "tag":
        if not args.tag_name:
            parser.error("tag requires --tag")
        if args.ref or args.component or args.output:
            parser.error("tag reads the tag from the monorepo; --ref, --component and --output do not apply")
        if args.wait < 0:
            parser.error("--wait takes a number of seconds of 0 or more")
        if args.check and (args.push or args.wait or args.expect_commit):
            parser.error("--check only reports; it takes no --push, --wait or --expect-commit")
        if args.expect_commit and not re.fullmatch(r"[0-9a-f]{40}", args.expect_commit):
            parser.error("--expect-commit takes a full commit SHA")
        result = tag(args.source, args.tag_name, expect_commit=args.expect_commit, wait=args.wait, push=args.push,
                     allow_unsigned=args.allow_unsigned, check=args.check)
        print(json.dumps(result, indent=2))
        return
    if tag_options:
        parser.error("--tag, --expect-commit, --wait, --push, --allow-unsigned and --check belong to the tag command")
    if not args.ref:
        parser.error(f"{args.command} requires --ref")
    commit = revision(args.source, args.ref)
    if args.command == "export":
        if not args.component or not args.output:
            parser.error("export requires --component and a new --output directory")
        write_export(export_files(args.source, commit, args.component), args.output)
        print(json.dumps({"component": args.component, "source_commit": commit, "output": str(args.output)}))
    else:
        if args.component or args.output:
            parser.error("publish/verify operate on all components and emit the release set to stdout")
        operation = publish if args.command == "publish" else verify
        print(json.dumps(operation(args.source, commit), indent=2))


if __name__ == "__main__":
    try:
        main()
    except (DistributionError, OSError, ValueError, KeyError) as error:
        sys.exit(f"[distribution] {error}")
