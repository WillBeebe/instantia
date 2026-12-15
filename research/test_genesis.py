"""Exercise real SSH signatures and the observer on synthetic temporary repos."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).resolve().with_name("genesis.py")


class GenesisTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.observer = Path(tmp.name) / "observer"
        subprocess.run(["go", "build", "-mod=readonly", "-o", cls.observer, "./cmd/instantia-history"],
                       cwd=SCRIPT.parents[1], check=True,
                       env=dict(os.environ, GOWORK="off", GOPROXY="off", GOSUMDB="off", GOTOOLCHAIN="local"))

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.home = self.base / "example session"
        self.config = self.base / "user.config"
        self.config.write_text("[user]\n    name = Ambient User\n")
        self.env = dict(os.environ, GIT_CONFIG_GLOBAL=str(self.config),
                        GIT_DIR=str(self.base / "unused"), GIT_AUTHOR_NAME="Ambient Author")

    def invoke(self, action, *args, ok=True):
        p = subprocess.run([sys.executable, "-B", SCRIPT, action, "--dir", self.home,
                            "--observer", self.observer, *args],
                           capture_output=True, env=self.env, timeout=60)
        if ok:
            self.assertEqual(p.returncode, 0, p.stderr)
            return json.loads(p.stdout)
        self.assertNotEqual(p.returncode, 0)
        self.assertFalse(p.stdout)

    def record(self, root, value, *args, ok=True):
        return self.invoke("record", "--root", root, "--value", str(value),
                           "--proposal", "Consider a larger batch.", "--decision", "Try this limit.",
                           *args, ok=ok)

    def version(self, root):
        return self.home / "versions" / root

    def test_signed_sequence_and_explicit_edges(self):
        first = self.invoke("start")
        self.assertEqual((first["commits"], first["nodes"], first["value"]), (1, 3, 8))
        root = first["root"]
        self.assertEqual(first, self.invoke("verify", "--root", root))
        second = self.record(root, 12, "--objection", "Check the memory limit.")
        self.assertEqual((second["commits"], second["nodes"], second["objections"]), (2, 7, 1))
        self.assertEqual(second, self.invoke("verify", "--root", second["root"]))
        version = self.version(second["root"])
        history = json.loads((version / "state/history.json").read_bytes())
        rows = [r["binding"] for r in history["entries"]]
        self.assertEqual([r["kind"] for r in rows[3:]], ["proposal", "objection", "decision", "commit"])
        self.assertEqual(rows[3]["parent_digests"], [rows[2]["id_digest"]])
        self.assertEqual(rows[4]["parent_digests"], [rows[3]["id_digest"]])
        self.assertEqual(rows[5]["parent_digests"], [rows[3]["id_digest"], rows[4]["id_digest"]])
        self.assertEqual(rows[6]["parent_digests"], [rows[2]["id_digest"], rows[5]["id_digest"]])
        for path in (version / "export").iterdir():
            self.assertNotIn(b"Check the memory limit.", path.read_bytes())
            self.assertNotIn(b"example.json", path.read_bytes())
        self.assertEqual(self.config.read_text(), "[user]\n    name = Ambient User\n")
        self.assertFalse((self.base / "unused").exists())
        for name in ("signer", "observer.key"):
            self.assertEqual((self.home / name).stat().st_mode & 0o077, 0)
        self.invoke("verify", "--root", root, ok=False)
        self.record(root, 20, ok=False)
        self.record(second["root"], 12, ok=False)
        third = self.record(second["root"], 20)
        self.assertEqual((third["commits"], third["nodes"], third["objections"]), (3, 10, 1))
        self.assertEqual(third, self.invoke("verify", "--root", third["root"]))

    def test_existing_path_and_dirty_repo(self):
        self.home.mkdir()
        self.invoke("start", ok=False)
        self.assertFalse(list(self.home.iterdir()))
        self.home = self.base / "fresh"
        root = self.invoke("start")["root"]
        (self.version(root) / "repo/example.json").write_text("uncommitted")
        self.invoke("verify", "--root", root, ok=False)
        self.record(root, 9, ok=False)
        self.assertEqual((self.home / "current").read_text(), root + "\n")

    def test_unsigned_git_tip(self):
        root = self.invoke("start")["root"]
        repo = self.version(root) / "repo"
        subprocess.run(["git", "-c", "core.hooksPath=" + os.devnull, "commit", "--quiet",
                        "--no-gpg-sign", "--allow-empty", "-m", "Unsigned change"], cwd=repo, check=True,
                       env={"PATH": os.environ.get("PATH", os.defpath), "GIT_CONFIG_GLOBAL": os.devnull,
                            "GIT_CONFIG_NOSYSTEM": "1", "HOME": str(self.base)})
        self.invoke("verify", "--root", root, ok=False)
        self.record(root, 9, ok=False)

    def test_reject_modified_graph_and_signer(self):
        root = self.invoke("start")["root"]
        version = self.version(root)
        for path in (version / "state/history.json", version / "export/nodes.json",
                     version / "export/pins.json", self.home / "allowed_signers"):
            with self.subTest(file=path.name):
                original = path.read_bytes()
                path.write_bytes(b"{}")
                self.invoke("verify", "--root", root, ok=False)
                path.write_bytes(original)
        self.invoke("verify", "--root", root)


if __name__ == "__main__":
    unittest.main()
