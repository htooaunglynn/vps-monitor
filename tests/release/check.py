"""Check a just-built archive against its trusted staging tree and smoke test that tree."""
import json
import os
from pathlib import Path
import pwd
import re
import shlex
import socket
import subprocess
import sys
import tarfile
import tempfile
import tomllib


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def check_archive(stage, archive, revision):
    units = {"vps-monitor.service"} | {
        f"vps-monitor-{job}.{kind}"
        for job in ("collect", "report", "backup", "prune", "heartbeat@")
        for kind in ("service", "timer")
    }
    units.update({"vps-monitor-users.service","vps-monitor-dashboard.service",
                  "vps-monitor-reconcile.service","vps-monitor-reconcile.timer",
                  "vps-monitor-agent.service","vps-monitor-agent.timer"})
    expected = units | {"install.sh", "agent-metrics.sh","send.sh","memory.jq","agent.example.json"} | {"vps-monitor", "metrics.sh", "config.example.toml", "REVISION"}
    require(re.fullmatch(r"[a-f0-9]{40}(?:[a-f0-9]{24})?", revision), "invalid revision")
    require({p.name for p in stage.iterdir()} == expected, "unexpected stage contents")
    with tarfile.open(archive, "r:gz") as bundle:
        seen = set()
        for member in bundle:
            require(member.uid == 0 and member.gid == 0, "unexpected release ownership")
            if member.name == "." and member.isdir() and "." not in seen:
                seen.add(".")
                continue
            name = member.name.removeprefix("./")
            require(name in expected and name not in seen and member.isfile(), "unexpected archive entry")
            seen.add(name)
            path = stage / name
            require(path.is_file() and not path.is_symlink(), "invalid staged file")
            require(member.mode & 0o7022 == 0 and member.mode == path.stat().st_mode & 0o777,
                    "unsafe or changed archive permissions")
            if name in ("vps-monitor", "metrics.sh", "agent-metrics.sh", "send.sh"):
                require(member.mode & 0o100, "missing executable bit")
            require(member.size == path.stat().st_size and
                    bundle.extractfile(member).read() == path.read_bytes(), "archive mismatch")
        require(seen == expected | {"."}, "incomplete archive")
    require((stage / "REVISION").read_bytes() == (revision + "\n").encode(), "wrong revision")


def smoke(stage, root):
    # Do not start the daemon unless all configured paths are isolated.
    peer = pwd.getpwuid(os.geteuid()).pw_name
    text = (stage / "config.example.toml").read_text()
    for prefix in ("/etc/vps-monitor", "/var/lib/vps-monitor", "/run/vps-monitor"):
        text = text.replace(prefix, str(root))
    text = text.replace('"arch-dev"', '"fixture"').replace('peer_user = "vps-monitor"', f'peer_user = "{peer}"')
    settings = tomllib.loads(text)
    system = settings["ingestion"]["system"]
    db = root / "monitor.sqlite"
    sock = root / "ingest.sock"
    require(settings["slack"]["enabled"] is False and settings["database"] == str(db)
            and system["socket"] == str(sock) and system["token_file"] == str(root / "system.token"),
            "unsafe test settings")
    config = root / "config"
    config.write_text(text)
    (root / "system.token").write_text("a" * 64)
    binary = stage / "vps-monitor"
    env = {"PATH": f'{root}:{os.environ["PATH"]}'}

    def run(*args):
        return subprocess.run([binary, *args], env=env, check=True, timeout=15,
                              stdout=subprocess.PIPE).stdout

    opts = ["--config", config]
    preview = json.loads(run("setup", "inspect", *opts))
    require(preview["host"] == "" and preview["server"] == "fixture" and not preview["slack"],
            "unexpected setup inventory")
    require(run("setup", "template").startswith(b"https://dash.cloudflare.com/"),
            "missing Cloudflare token template")
    run("doctor", *opts)
    require(not db.exists() and not sock.exists(), "doctor created service state")
    (root / "stat").write_text("cpu 100 10 40 500 20 5 10 1 30 1\n")
    (root / "meminfo").write_text("MemTotal: 1024 kB\nMemAvailable: 256 kB\n")
    scripts = {
        "sleep": 'echo "cpu 120 15 50 630 40 9 16 6 42 3" > "$PROC_ROOT/stat"',
        "df": 'echo "Used Avail Mounted on"\necho "87 13 /"',
        "fixture": f'export PROC_ROOT={shlex.quote(str(root))}\nexec {shlex.quote(str(stage / "metrics.sh"))}',
    }
    for name, body in scripts.items():
        (root / name).write_text("#!/bin/sh\n" + body + "\n")
        (root / name).chmod(0o700)

    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as notify:
        address = str(root / "notify")
        notify.bind(address)
        service_env = dict(env, NOTIFY_SOCKET=address)
        # A failed database initialization must never release dependent timers.
        db.mkdir()
        failure = subprocess.run([binary, "serve", *opts], env=service_env, timeout=10,
                                 capture_output=True)
        require(failure.returncode != 0 and not sock.exists(), "failed startup left a listener")
        notify.setblocking(False)
        try:
            notify.recv(128)
        except BlockingIOError:
            pass
        else:
            raise SystemExit("readiness sent on failed startup")
        db.rmdir()
        notify.settimeout(10)
        with subprocess.Popen([binary, "serve", *opts], env=service_env) as server:
            try:
                require(notify.recv(128) == b"READY=1" and db.is_file() and sock.is_socket(),
                        "missing or premature readiness")
                run("doctor", *opts)
                run("collect", *opts, "--collector", root / "fixture")
                status = json.loads(run("status", *opts))
                require(status["server_id"] == "fixture" and status["system_freshness"] == "fresh"
                        and status["cpu_percent"] == 25 and status["disk_percent"] == 87
                        and status["pending_deliveries"] == 1, "sample not committed")
                run("report", *opts)
                require(json.loads(run("slack", "status", *opts))["enabled"] is False, "Slack enabled")
            finally:
                server.terminate()
                try:
                    server.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    server.kill()
                    raise
            require(server.returncode == 0, "unclean shutdown")
        # Reopen the on-disk store in a new process after shutdown.
        persisted = json.loads(run("status", *opts))
        require(persisted["last_observed_at"] == status["last_observed_at"]
                and persisted["disk_percent"] == 87
                and persisted["pending_deliveries"] == 2,
                "reading or queued deliveries lost after shutdown")


if __name__ == "__main__":
    require(os.geteuid() != 0, "run as an ordinary developer")
    os.umask(0o077)
    stage = Path(sys.argv[1]).resolve()
    check_archive(stage, sys.argv[2], sys.argv[3])
    print("PASS release archive contents, permissions and revision", flush=True)
    with tempfile.TemporaryDirectory(dir="/tmp") as directory:
        smoke(stage, Path(directory))
    print("PASS offline doctor, mock readiness, collection, status, report and shutdown")
