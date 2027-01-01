import sys
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2] / "deploy"))
import attach_release as release
import generate_get as gen


class InstallerTest(unittest.TestCase):
    tag = "v1.0.0-rc.10"
    revision = "a" * 64

    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.stage = Path(temp.name)
        for name in ("install.sh", "vps-monitor", gen.ARCHIVE):
            (self.stage / name).write_text(name)
        (self.stage / "REVISION").write_text(self.revision + "\n")
        self.assets = []
        self.calls = []
        with patch.object(gen, "sources", return_value=[]):
            self.script = gen.generate(self.tag, self.stage, self.stage / gen.ARCHIVE)

    def api(self, path):
        if path == f"commits/{self.tag}":
            return {"sha": self.revision}
        if path == f"releases/tags/{self.tag}":
            return {"id": 42, "tag_name": self.tag, "draft": False, "assets": self.assets}
        self.assertIn(f"head_sha={self.revision}", path)
        return {"workflow_runs": [{"id": 10, "head_sha": self.revision, "conclusion": "success"}]}

    def gh(self, *args):
        self.calls.append(args[:2])
        if args[:2] == ("run", "download"):
            folder = Path(args[args.index("--dir") + 1])
            folder.mkdir()
            (folder / gen.ARCHIVE).write_text(gen.ARCHIVE)
            (folder / "get.sh").write_text(self.script)
        elif args[:2] == ("release", "upload"):
            self.assertNotIn("--clobber", args)
            path = Path(args[3])
            self.assets.append({"name": path.name, "digest": release.digest(path), "state": "uploaded"})
        else:
            self.assertEqual(args[:2], ("attestation", "verify"))
            self.assertIn("--deny-self-hosted-runners", args)
            self.assertEqual(args[args.index("--source-digest") + 1], self.revision)

    def attach(self):
        with patch.object(release, "api", self.api), patch.object(release, "gh", self.gh):
            release.attach(self.tag, "42")

    def test_publish_and_retry(self):
        self.attach()
        self.assertEqual([a["name"] for a in self.assets], [gen.ARCHIVE, "get.sh"])
        self.assertEqual(self.calls[1:3], [("attestation", "verify")] * 2)
        self.attach()
        self.assertEqual(self.calls.count(("release", "upload")), 2)
        self.assets.pop()
        self.attach()
        self.assertEqual(self.calls.count(("release", "upload")), 3)

    def test_delayed_build_index(self):
        runs = [{"workflow_runs": []}, self.api(f"head_sha={self.revision}")]
        with patch.object(release, "api", side_effect=runs), patch.object(release, "gh", self.gh), \
                patch.object(release.time, "sleep") as sleep:
            pair = release.reviewed_pair(self.tag, self.revision, self.stage, {})
        sleep.assert_called_once_with(5)
        self.assertIn("get.sh", pair)

    def test_conflict(self):
        self.assets.append({"name": gen.ARCHIVE, "digest": "wrong", "state": "uploaded"})
        with self.assertRaises(ValueError):
            self.attach()
        self.assertNotIn(("release", "upload"), self.calls)

    def test_wrong_build(self):
        for field in (self.tag, self.revision, "archive_sha256="):
            original = self.script
            self.script = original.replace(field, "wrong")
            with self.assertRaises(ValueError):
                self.attach()
            self.script = original
        self.assertFalse(self.assets)

    def test_versions(self):
        self.assertLess(gen.version_key("v1.0.0-rc.9"), gen.version_key(self.tag))
        self.assertLess(gen.version_key(self.tag), gen.version_key("v1.0.0"))
        for bad in ("latest", "v1.2.3\n", "v1.0.0-$(id)", "v1.0.0 --help"):
            with self.assertRaises(ValueError):
                gen.version_key(bad)

    def test_upgrade_sources(self):
        old = list(gen.LEGACY)
        with patch.object(gen, "git", side_effect=[
                b"v1.0.0-rc.2\nv1.0.0-rc.3\nv1.0.0-rc.4\nv1.0.0\n",
                old[0].encode(), b"", old[1].encode(), b"", b"installer",
                b"b" * 64, b"internal/history/store.go"]):
            script = gen.generate(self.tag, self.stage, self.stage / gen.ARCHIVE)
        self.assertIn("previous=v1.0.0-rc.2; installer=absent", script)
        self.assertIn("previous=v1.0.0-rc.3; installer=", script)
        self.assertNotIn("previous=v1.0.0-rc.4", script)
        self.assertIn('cp -a "$save/lib/install.sh"', script)
        self.assertNotRegex(script, r"@[A-Z]+@")
