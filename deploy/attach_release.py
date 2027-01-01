"""Attach the reviewed build for this release. Never execute downloaded code."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import time
from tempfile import TemporaryDirectory

from generate_get import ARCHIVE, version_key

REPO = "htooaunglynn/vps-monitor"


def gh(*args):
    return subprocess.check_output(["gh", *args], text=True, timeout=120).strip()


def api(path):
    return json.loads(gh("api", f"repos/{REPO}/{path}"))


def digest(path):
    return "sha256:" + hashlib.sha256(path.read_bytes()).hexdigest()


def assets(tag, revision, release_id):
    release = api(f"releases/tags/{tag}")
    if (release["draft"] or release["tag_name"] != tag or str(release["id"]) != release_id
            or api(f"commits/{tag}")["sha"] != revision):
        raise ValueError("Release or tag changed")
    return {a["name"]: a["digest"] if a["state"] == "uploaded" else None for a in release["assets"]}


def reviewed_pair(tag, revision, root, existing):
    # Completed builds can take a moment to appear in the filtered runs API.
    for delay in (0, 5, 15, 30, 60):
        if delay:
            time.sleep(delay)
        runs = api(f"actions/workflows/build.yml/runs?branch=main&event=workflow_dispatch"
                   f"&status=success&head_sha={revision}&per_page=100")["workflow_runs"]
        if runs:
            break
    for run in runs:
        if run["head_sha"] != revision or run["conclusion"] != "success":
            continue
        folder = root / str(int(run["id"]))
        gh("run", "download", str(run["id"]), "-R", REPO, "--dir", str(folder),
           "--name", f"vps-monitor-linux-amd64-{revision}")
        archive, script = folder / ARCHIVE, folder / "get.sh"
        if not script.is_file():
            continue
        for path in archive, script:
            if path.is_symlink() or not path.is_file():
                raise ValueError("Unexpected build artifact")
            gh("attestation", "verify", str(path), "-R", REPO, "--deny-self-hosted-runners",
               "--signer-workflow", f"{REPO}/.github/workflows/build.yml",
               "--source-ref", "refs/heads/main", "--source-digest", revision)
        if script.read_text().splitlines()[2:5] != [
                f"version={tag}", f"revision={revision}", "archive_sha256=" + digest(archive)[7:]]:
            continue
        pair = {p.name: p for p in (archive, script)}
        if all(name not in existing or existing[name] == digest(p) for name, p in pair.items()):
            return pair
    raise ValueError("No matching verified build. Check the version, revision and existing assets.")


def attach(tag, release_id):
    version_key(tag)
    revision = api(f"commits/{tag}")["sha"]
    if not release_id:
        release_id = str(api(f"releases/tags/{tag}")["id"])
    current = assets(tag, revision, release_id)
    with TemporaryDirectory() as directory:
        pair = reviewed_pair(tag, revision, Path(directory), current)
        # Upload get.sh last so a partial upload cannot advertise a usable installer.
        for name, path in pair.items():
            current = assets(tag, revision, release_id)
            if name not in current:
                gh("release", "upload", tag, str(path), "-R", REPO)
                current = assets(tag, revision, release_id)
            if current.get(name) != digest(path):
                raise ValueError(f"Unexpected release digest for {name}")
            print(f"Verified {name} on {tag}")


if __name__ == "__main__":
    if os.environ["GITHUB_REPOSITORY"] != REPO:
        raise SystemExit("Unexpected repository")
    attach(os.environ["RELEASE_TAG"], os.environ["RELEASE_ID"])
