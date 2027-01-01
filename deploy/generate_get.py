"""Generate the installer after check.py has verified the staged archive."""
import hashlib
from pathlib import Path
import re
import shlex
import subprocess
import sys

HERE = Path(__file__).parent
ARCHIVE = "vps-monitor-linux-amd64.tar.gz"
TAG = re.compile(r"v([0-9]+)\.([0-9]+)\.([0-9]+)(?:-([0-9A-Za-z.-]+))?")
# The first two supported releases predate automatic installer generation.
LEGACY = {
    "64c0632244027f013374ff4c1d1e5c3a926756cff12ea5f17ff604f27f42362f":
        "db292a2b3542064e0e15925d3285fbd8fec42242d58aa3931d704a21c74d2bdb",
    "0db5f0f3b3b04ca7a93a1187c408e69ae0cbee6804d7b3badc880a2ccc59186f":
        "b05d7c877d0fe8aaacef7fdbeaff83fdf5c998e79e9a8bb0e0867044cb34341f",
}


def version_key(tag):
    match = TAG.fullmatch(tag)
    if not match or len(tag) > 100:
        raise ValueError("Invalid release version")
    major, minor, patch, suffix = match.groups()
    parts = (suffix or "").split(".")
    return (int(major), int(minor), int(patch), suffix is None,
            tuple((0, int(p)) if p.isdigit() else (1, p) for p in parts))


def git(*args):
    return subprocess.check_output(["git", *args])


def sources(version, revision):
    target = version_key(version)
    # Only allow earlier ancestor releases with unchanged storage and host integration.
    boundaries = ["deploy/systemd", "collectors", "internal/history", "internal/auth/store.go",
                  "internal/maintenance/import.go", ":(exclude)*_test.go"]
    for tag in git("tag", "--merged", revision, "--list", "v*").decode().splitlines():
        if not TAG.fullmatch(tag) or not version_key("v1.0.0-rc.2") <= version_key(tag) < target:
            continue
        old = git("rev-parse", f"refs/tags/{tag}^{{commit}}").decode().strip()
        if old == revision or git("diff", "--name-only", old, revision, "--", *boundaries):
            continue
        installer = "absent" if tag == "v1.0.0-rc.2" else hashlib.sha256(
            git("show", f"{old}:deploy/install.sh")).hexdigest()
        yield f"    {old}) previous={tag}; installer={installer}"
        if old in LEGACY:
            yield f'        echo "{LEGACY[old]}  $bin" | sha256sum -c -'
        yield "        ;;"


def generate(version, stage, archive):
    revision = (stage / "REVISION").read_text().strip()
    if not re.fullmatch("[0-9a-f]{40}([0-9a-f]{24})?", revision):
        raise ValueError("Invalid revision")
    upgrade = (HERE / "upgrade.sh.in").read_text().replace("@SOURCES@", "\n".join(sources(version, revision)))
    upgrade = upgrade.replace("@VERSION@", version)
    if len(upgrade.encode()) > 120000:
        raise ValueError("Upgrade script exceeds the shell argument budget")
    subprocess.run(["bash", "-n"], input=upgrade, text=True, check=True)
    script = (HERE / "get.sh.in").read_text().replace("@UPGRADE@", shlex.quote(upgrade))
    for key, value in {"VERSION": version, "REVISION": revision, "ARCHIVE": archive,
                       "BINARY": stage / "vps-monitor", "INSTALLER": stage / "install.sh"}.items():
        if isinstance(value, Path):
            value = hashlib.sha256(value.read_bytes()).hexdigest()
        script = script.replace(f"@{key}@", value)
    subprocess.run(["bash", "-n"], input=script, text=True, check=True)
    return script


if __name__ == "__main__":
    Path("get.sh").write_text(generate(sys.argv[1], Path(sys.argv[2]), Path(ARCHIVE)))
