"""Offline contract checks for the synthetic one-replay experiment."""

from datetime import datetime, timezone
import importlib.util
from io import BytesIO
import json
from pathlib import Path
import stat
import subprocess
from tempfile import TemporaryDirectory
import unittest

if __package__:
    from . import selection
else:
    import selection


def utc_changes_date(stamp):
    t = datetime.fromisoformat(stamp)
    return t.astimezone(timezone.utc).date() != t.date()


class SelectionTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        data = selection.generator("samples")
        cls.train = data["train"]
        cls.slates = data["test"]

    def test_disjoint_cases_dates_and_offset_magnitudes(self):
        self.assertEqual(len(self.train), 16384)
        self.assertEqual(len(self.slates), 2048)
        self.assertTrue(all(len(row) == 8 for row in self.slates))
        train = [row["input"] for row in self.train]
        test = [stamp for row in self.slates for stamp in row]
        self.assertTrue(all(isinstance(stamp, str) for stamp in test))
        self.assertEqual(len(set(train + test)), len(train) + len(test))
        self.assertFalse({s[:10] for s in train} & {s[:10] for s in test})
        self.assertFalse({s[-5:] for s in train} & {s[-5:] for s in test})
        self.assertTrue(all(row["label"] == utc_changes_date(row["input"]) for row in self.train))

    def test_features_exclude_date_and_answers(self):
        self.assertEqual(selection.features("2030-01-01T06:00:00-06:00"), (-0.5, -0.5))
        self.assertEqual(selection.features("2000-02-29T06:00:00-06:00"), (-0.5, -0.5))
        self.assertEqual(selection.features("2030-01-01T00:00:00+00:30"), (-1.0, 1/24))

    def test_independent_counterfactuals(self):
        # A fixed policy makes the chosen positions independently checkable.
        picks = [i % 8 for i in range(len(self.slates))]
        result = selection.generator("score", picks)
        counts = dict.fromkeys(("mlx", "midnight", "direction", "oracle"), 0)
        failures = 0
        for model, row in zip(picks, self.slates, strict=True):
            stamps = [datetime.fromisoformat(s) for s in row]
            sec = [t.hour * 3600 + t.minute * 60 + t.second for t in stamps]
            mid = [min(s, 86400 - s) for s in sec]
            direction = [
                s if t.utcoffset().total_seconds() > 0 else 86400 - s
                for s, t in zip(sec, stamps, strict=True)
            ]
            y = [utc_changes_date(stamp) for stamp in row]
            failures += sum(y)
            counts["mlx"] += y[model]
            counts["midnight"] += y[mid.index(min(mid))]
            counts["direction"] += y[direction.index(min(direction))]
            counts["oracle"] += any(y)
        self.assertEqual(result["before_failures"], failures)
        self.assertEqual(result["after_failures"], 0)
        self.assertEqual(result["findable"], counts["oracle"])
        for policy, expected in counts.items():
            score = result["scores"][policy]
            self.assertEqual(score["before_hits"], expected)
            self.assertEqual(score["after_hits"], 0)
            self.assertEqual(score["model_only"] - score["policy_only"], counts["mlx"] - expected)

    def test_budget_is_one_valid_index_per_slate(self):
        n = len(self.slates)
        for bad in ([0] * (n - 1), [0] * (n + 1), *([x] + [0] * (n - 1) for x in (None, -1, 8))):
            with self.assertRaises(subprocess.CalledProcessError):
                selection.generator("score", bad)

    @unittest.skipUnless(importlib.util.find_spec("mlx"), "MLX runtime unavailable")
    def test_real_mlx_selection(self):
        with TemporaryDirectory() as root:
            path = Path(root) / "synthetic.json"
            result = selection.experiment(path)
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
            doc = json.loads(path.read_bytes())
            self.assertEqual(set(doc), {"schema", "weights"})
            self.assertEqual(len(doc["weights"]), 65)
            net = selection.load_model(path)
            with self.assertRaises(FileExistsError):
                selection.save_model(path, net)
            picks = selection.picks(net, self.slates)
            self.assertEqual(selection.sha256(bytes(picks)).hexdigest(), result["pick_sha256"])
            row = ["2030-01-01T12:00:00Z", "2030-01-01T00:01:00+08:00"]
            self.assertEqual(selection.rank(path, BytesIO(json.dumps(row).encode())), {"index": 1})
            for bad in (b"[]", b"{}", b"[null]", b'["2030-02-31T12:00:00Z"]',
                        b'["2030-01-01T00:00:00"]', b'["2030-01-01T00:00:00+08:99"]',
                        json.dumps(row * 33).encode(), b" " * selection.LIMIT + b"[]"):
                with self.assertRaises(ValueError):
                    selection.rank(path, BytesIO(bad))
            for bad in ({"schema": "unknown"}, {"weights": [0]}, {"weights": [False] * 65},
                        {"weights": [float("inf")] * 65}, {"extra": "field"}):
                path.write_text(json.dumps(doc | bad), encoding="utf-8")
                with self.assertRaises(ValueError):
                    selection.load_model(path)
        scores = result["scores"]
        self.assertGreater(scores["mlx"]["before_hits"], scores["midnight"]["before_hits"])
        self.assertLessEqual(scores["mlx"]["before_hits"], result["findable"])
        self.assertEqual(scores["mlx"]["after_hits"], 0)
        self.assertEqual(result["uniform_expected_top1"]["before"],
                         result["before_failures"] / (result["slates"] * result["width"]))


if __name__ == "__main__":
    unittest.main()
