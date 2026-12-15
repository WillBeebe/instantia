"""All features, users and responses are synthetic."""
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

import numpy as np

from .audit import replay
from .sealed import seal
from .train import compare, predict, run, scores, split


def examples():
    return [dict(id=f"sample-{i}", group=f"thread-{i // 2}",
                 fingerprint=f"text-{i}", label=("probe", "assent", "challenge", "assent")[i % 4],
                 prefix=[["short", "risk" if i % 2 == 0 else "done"]]) for i in range(100)]


class ReplyTest(unittest.TestCase):
    def test_thread_and_duplicate_isolation(self):
        rows = examples()
        rows[0]["also_in"] = [rows[7]["group"]]
        rows[7]["fingerprint"] = rows[13]["fingerprint"]
        subsets, groups = split(rows)
        self.assertEqual(groups[0], groups[12])
        self.assertEqual(sorted(np.concatenate(subsets)), list(range(len(rows))))
        for a, b in ((0, 1), (0, 2), (1, 2)):
            self.assertFalse({groups[i] for i in subsets[a]} & {groups[i] for i in subsets[b]})
        with self.assertRaises(ValueError):
            split(rows[:4])

    def test_ties_and_bootstrap(self):
        y = np.array([0, 1, 0, 1])
        constant = np.full(y.shape, .5)
        self.assertEqual(scores(y, constant), dict(brier=.25, auroc=.5, average_precision=.5))
        self.assertEqual(scores(y, y), dict(brier=0., auroc=1., average_precision=1.))
        self.assertEqual(compare(y, y, constant, ["a", "a", "b", "c"])["interval95"], [.25, .25])

    def test_encrypted_mlx_training_and_independent_replay(self):
        with TemporaryDirectory() as tmp:
            d, key = Path(tmp), b"k" * 32
            seal(d / "episodes.enc", key, "episodes", examples())
            metrics = run(d, key)
            self.assertLess(metrics["models"]["mlx"]["brier"], metrics["models"]["prior"]["brier"])
            self.assertEqual(len(replay(d, key)[1]), metrics["test"])
            self.assertGreater(predict(d, key, [["short", "risk"]])["mlx"],
                               predict(d, key, [["short", "done"]])["mlx"])
            metrics["models"]["mlx"]["brier"] = .999
            (d / "metrics.json").write_text(json.dumps(metrics))
            with self.assertRaises(ValueError):
                replay(d, key)


if __name__ == "__main__":
    unittest.main()
