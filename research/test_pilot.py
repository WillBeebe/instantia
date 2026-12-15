"""Only temporary synthetic conversations, ciphertext and Git objects."""

from collections import Counter, defaultdict
from hashlib import sha256
import json
import os
from pathlib import Path
import struct
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

from cryptography.exceptions import InvalidTag

from research import pilot, sealed
from research.sources import Turn


class Synthetic(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name)
        self.key = os.urandom(32)


class FrameTest(Synthetic):
    def test_round_trip_and_permissions(self):
        private = self.base / "key"
        key = sealed.keyfile(private, create=True)
        self.assertEqual(sealed.keyfile(private), key)
        self.assertEqual(len(key), 32)
        self.assertFalse(private.stat().st_mode & 0o077)
        with self.assertRaises(FileExistsError):
            sealed.keyfile(private, create=True)
        alias = self.base / "alias"
        alias.symlink_to(private)
        with self.assertRaises(ValueError):
            sealed.keyfile(alias)
        private.chmod(0o644)
        with self.assertRaises(ValueError):
            sealed.keyfile(private)
        private.chmod(0o600)
        private.write_bytes(b"x" * 31)
        with self.assertRaises(ValueError):
            sealed.keyfile(private)
        for i, rows in enumerate([[], [None, False, 0, "", [], {}, {"unicode": "測試"}]]):
            path = self.base / str(i)
            sealed.seal(path, key, "episodes", iter(rows))
            self.assertEqual(sealed.unseal(path, key, "episodes"), rows)
            self.assertFalse(path.stat().st_mode & 0o077)
            with self.assertRaises(FileExistsError):
                sealed.seal(path, key, "episodes", [])

    def test_integrity_order_and_end_marker(self):
        path = self.base / "stream"
        rows = [{"observation": "synthetic-sunrise"}, {"observation": "synthetic-twilight"}]
        sealed.seal(path, self.key, "episodes", rows)
        sealed.seal(self.base / "second", self.key, "episodes", rows)
        raw = path.read_bytes()
        self.assertNotEqual(raw, (self.base / "second").read_bytes())
        self.assertNotIn(b"synthetic-sunrise", raw)
        for key, purpose in [(os.urandom(32), "episodes"), (self.key, "other")]:
            with self.assertRaises((ValueError, InvalidTag)):
                sealed.unseal(path, key, purpose)
        head = raw[:len(sealed.MAGIC) + 32]
        pos = len(head)
        frames = []
        while pos < len(raw):
            n = struct.unpack(">I", raw[pos:pos + 4])[0]
            frames.append(raw[pos:pos + 4 + n])
            pos += 4 + n
        first, second, end = frames
        changed = first[:-1] + bytes([first[-1] ^ 1])
        malformed = {
            "magic": b"X" + raw[1:],
            "header": head[:-1] + bytes([head[-1] ^ 1]) + raw[len(head):],
            "tamper": head + changed + second + end,
            "reorder": head + second + first + end,
            "repeat": head + first + first + second + end,
            "omit": head + first + end,
            "drop terminal": head + first + second,
            "terminal size": raw[:-len(end)] + struct.pack(">I", len(end)) + end[4:],
            "oversize": head + struct.pack(">I", sealed.MAX + 1),
            "trailing": raw + b"x",
            "concatenation": raw + raw,
        }
        for name, invalid in malformed.items():
            with self.subTest(name=name):
                path.write_bytes(invalid)
                with self.assertRaises((ValueError, InvalidTag)):
                    sealed.unseal(path, self.key, "episodes")
        for n in range(len(raw)):
            path.write_bytes(raw[:n])
            with self.assertRaises((ValueError, InvalidTag), msg=f"truncated at {n}"):
                sealed.unseal(path, self.key, "episodes")

    def test_identifiers_bind_domain_and_tuple(self):
        token = sealed.ident(self.key, "body", "x", "y")
        self.assertRegex(token, r"^[0-9a-f]{64}$")
        self.assertEqual(token, sealed.ident(self.key, "body", "x", "y"))
        self.assertNotEqual(token, sealed.ident(self.key, "block", "x", "y"))
        self.assertNotEqual(token, sealed.ident(self.key, "body", "xy"))
        self.assertNotEqual(token, sealed.ident(os.urandom(32), "body", "x", "y"))


class PilotTest(Synthetic):
    def test_time_normalization_and_missing_time(self):
        for raw in ("2023-12-31T16:00:00-08:00", "2024-01-01T01:00:00+01:00",
                    "1704067200", "1704067200000", "2024-01-01T00:00:00Z"):
            self.assertEqual(pilot.stamp(raw), "2024-01-01T00:00:00Z")
        self.assertEqual(pilot.stamp("1704067200125"), "2024-01-01T00:00:00.125000Z")
        for raw in (None, "", "2024-01-01", "2024-01-01T01:15:00", "bad", "9" * 80):
            self.assertIsNone(pilot.stamp(raw))
        sample, = self.extract([("assistant", "I recommend a fixture."), ("user", "Yes.")])
        self.assertIsNone(sample["start"])
        self.assertIsNone(sample["end"])
        now = "2031-01-01T00:00:00Z"
        rows = list(pilot.events([], [dict(sample, links=[])], now))
        self.assertEqual([r["observed_at"] for r in rows], [now, now])

    def test_weak_label_controls(self):
        for text, want in [
                ("Yes.", "assent"), ("No, try again.", "challenge"),
                ("Could you explain it?", "probe"), ("Okay, but change it.", "other"),
                ("Yes, are you sure?", "other"), ("Yes, why now?", "other"),
                ("`yes`", "other"), ("Unknown.", "other"), ("yes " + "x" * 1600, "other")]:
            self.assertEqual(pilot.label(pilot.normalize(text)), want)

    def extract(self, texts, exclude=()):
        turns = [Turn("codex", role, None, text, "fixture-session", str(i))
                 for i, (role, text) in enumerate(texts)]
        return list(pilot.episodes(turns, self.key, defaultdict(Counter), exclude))

    def test_prospective_features_do_not_see_reply_or_future(self):
        # Hold the displayed prefix fixed and vary every outcome and later turn.
        samples = []
        for reply in ("Yes, ZEBRAFJORD.", "No, ZEBRAFJORD 2029.", "What about ZEBRAFJORD?"):
            sample = self.extract([("assistant", "discarded early block"),
                                   ("assistant", "I recommend ZEBRAFJORD."),
                                   ("user", reply),
                                   ("assistant", "I shipped it because it passed."),
                                   ("user", "No, ZEBRAFJORD.")])[0]
            samples.append(sample)
            self.assertEqual(sample["prefix"], [["short", "recommend"]])
            self.assertNotIn(b"zebrafjord", sealed.pack(sample).lower())
            self.assertNotIn(b"fixture-session", sealed.pack(sample))
        self.assertEqual([s["label"] for s in samples], ["assent", "challenge", "probe"])
        self.assertEqual(len({s["fingerprint"] for s in samples}), 1)
        self.assertEqual(len({s["id"] for s in samples}), 3)

    def test_prior_feedback_only(self):
        features = []
        for reply in ("Yes.", "No, this is wrong.", "Can we check that?"):
            _, sample = self.extract([("assistant", "Consider a fixture."),
                                      ("user", "Yes."),
                                      ("assistant", "I tested it."),
                                      ("user", reply)])
            features.append(sample["prefix"])
        self.assertEqual(features[0], [["short"], ["assent", "short"], ["short", "evidence"]])
        self.assertEqual(features[0], features[1])
        self.assertEqual(features[0], features[2])

    def test_cli_writes_sanitized_observations(self):
        path = self.base / "rollout-hidden-session.jsonl"
        turns = [("assistant", "I recommend ZEBRAFJORD."),
                 ("user", "Yes, ZEBRAFJORD."), ("assistant", "Omit CHERRYHILLS."),
                 ("user", "No."), ("assistant", "I tested it."), ("user", "Why?")]
        path.write_text("".join(json.dumps({"type": "response_item", "payload": {
            "type": "message", "role": role, "content": body}}) + "\n"
            for role, body in turns), encoding="utf-8")
        exclusions = self.base / "exclude"
        exclusions.write_text("cherryhills\n")
        key, out = self.base / "key", self.base / "out"
        result = subprocess.run([sys.executable, "-B", "-m", "research.pilot",
                                 "--source", f"codex={path}", "--out", out,
                                 "--key", key, "--exclude-file", exclusions],
                                cwd=Path(__file__).resolve().parents[1], capture_output=True, check=True)
        summary = json.loads(result.stdout)
        self.assertEqual(summary, json.loads((out / "summary.json").read_bytes()))
        self.assertEqual((summary["episodes"], summary["undated"]), (2, 2))
        samples = sealed.unseal(out / "episodes.enc", sealed.keyfile(key), "episodes")
        self.assertEqual([s["label"] for s in samples], ["assent", "probe"])
        rows = [json.loads(row) for row in (out / "observer.ndjson").read_bytes().splitlines()]
        self.assertEqual(rows, list(pilot.events([], samples, summary["imported_at"])))
        self.assertEqual([r["kind"] for r in rows], ["proposal", "decision", "proposal", "objection"])
        outputs = sealed.pack([summary, samples, rows]).lower() + result.stderr.lower()
        for forbidden in ("zebrafjord", "cherryhills", path.name, str(self.base)):
            self.assertNotIn(forbidden.encode(), outputs)
        self.assertFalse(out.stat().st_mode & 0o077)
        for item in out.iterdir():
            self.assertFalse(item.stat().st_mode & 0o077)

    def test_window_bound_and_exclusion(self):
        rows = [("assistant", "I recommend zebra."), ("user", "Yes.")] * 6
        samples = self.extract(rows)
        self.assertLessEqual(max(len(s["prefix"]) for s in samples), 5)
        for sample in samples:
            for features in sample["prefix"]:
                self.assertLessEqual(set(features), set(pilot.VOCAB))
        rows += [("assistant", "leave-this-out"), ("user", "Yes."),
                 ("assistant", "Possibly."), ("user", "No.")]
        filtered = self.extract(rows, ["leave-this-out"])
        self.assertEqual(len(filtered), 7)
        self.assertEqual(filtered[-1]["prefix"][-1], ["short", "uncertain"])
        self.assertNotIn(b"leave-this-out", sealed.pack(filtered))

    def test_duplicate_sessions_and_citation_ambiguity(self):
        shared = "abc1234"
        a, b, c = shared + "1" * 33, shared + "2" * 33, "fe3210c" + "0" * 33
        rows = [({"id": oid}, False) for oid in [a, b, c]]

        def turns(source, path):
            yield Turn(source, "assistant", None, f"Compare {shared} with {c.upper()[:7]}", path, "one")
            yield Turn(source, "user", None, f"No, revisit {a} and {a}.", path, "two")

        with (mock.patch.object(pilot, "git_rows", return_value=rows),
              mock.patch.object(pilot, "iter_turns", side_effect=turns)):
            summary, commits, samples = pilot.build([("codex", "one"), ("codex", "two")],
                                                     [("test", "unused")], "HEAD", self.key)
        self.assertEqual(len(commits), 3)
        self.assertEqual(summary["sources"]["codex"]["duplicate"], 1)
        sample, = samples
        self.assertEqual(sample["links"], sorted([a, c]))
        self.assertNotEqual(sample["group"], sample["also_in"][0])
        self.assertNotIn("mentions", sample)
        self.assertNotIn(b, sample["links"])
        with self.assertRaises(ValueError):
            pilot.build([("antigravity_artifacts", "unused")], [], "HEAD", self.key)

    def test_synthetic_git_merge_and_feedback_evidence(self):
        repo = self.base / "fixture.git"
        env = {"PATH": os.environ.get("PATH", os.defpath), "HOME": str(self.base),
               "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
               "GIT_AUTHOR_NAME": "Example", "GIT_COMMITTER_NAME": "Example",
               "GIT_AUTHOR_EMAIL": "example@instantia.invalid",
               "GIT_COMMITTER_EMAIL": "example@instantia.invalid",
               "GIT_AUTHOR_DATE": "2024-01-01T00:00:00Z", "GIT_COMMITTER_DATE": "2024-01-01T00:00:00Z"}

        def git(*args):
            return subprocess.check_output(["git", "-C", repo, *args], input=b"", env=env)

        repo.mkdir()
        git("init", "--quiet", "--bare", "--template=", "--object-format=sha1")
        tree = git("mktree").strip()

        def commit(name, *parents):
            argv = [s for p in parents for s in ("-p", p)]
            return git("commit-tree", tree, "-m", name, *argv).decode().strip()

        base = commit("synthetic original")
        left, right = commit("left", base), commit("right", base)
        merge = commit("synthetic merge", left, right)
        git("update-ref", "refs/heads/main", merge)
        path = self.base / "rollout-hidden-name.jsonl"
        body = f"I recommend ZEBRAFJORD at {merge[:9]}."
        feedback = "No, check the small case."
        with path.open("w", encoding="utf8") as f:
            for role, text in [("assistant", body), ("user", feedback)]:
                f.write(json.dumps({"type": "response_item", "timestamp": "2024-01-01T09:00:00+09:00",
                                    "payload": {"type": "message", "role": role, "content": text}}) + "\n")
        with mock.patch.dict(os.environ, env, clear=True):
            summary, commits, samples = pilot.build([("codex", path)], [("test", repo), ("copy", repo)],
                                                    "main", self.key)
        self.assertEqual(len(commits), 4)
        self.assertEqual(commits[0]["id"], base)
        self.assertEqual(commits[-1]["parents"], [left, right])
        self.assertEqual(commits[-1]["evidence_sha256"], sha256(git("cat-file", "commit", merge)).hexdigest())
        self.assertEqual(summary["repositories"]["test"]["signature_headers"], 0)
        sample, = samples
        self.assertEqual(sample["links"], [merge])
        rows = list(pilot.events(commits, samples, "2030-01-01T00:00:00Z"))
        seen = set()
        for row in rows:
            self.assertTrue(set(row["parents"]) <= seen)
            self.assertNotIn(row["id"], seen)
            seen.add(row["id"])
            self.assertEqual(row["observed_at"], "2024-01-01T00:00:00Z")
        proposal, outcome = rows[-2:]
        self.assertEqual((proposal["kind"], outcome["kind"]), ("proposal", "objection"))
        self.assertEqual(outcome["parents"], [proposal["id"], merge])
        self.assertEqual(proposal["evidence_sha256"], sample["proposal"])
        self.assertEqual(outcome["evidence_sha256"], sha256(sealed.pack(sample)).hexdigest())
        for excluded in ("zebrafjord", feedback.lower(), path.name, str(self.base), "synthetic merge"):
            self.assertNotIn(excluded.encode(), sealed.pack([summary, rows, sample]).lower())


if __name__ == "__main__":
    unittest.main()
