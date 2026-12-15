"""Recompute held-out predictions and create an append-only decision about the model."""
import argparse
from datetime import datetime, timezone
from hashlib import sha256
import json
import math
import os
from pathlib import Path
import subprocess

import numpy as np

from .pilot import VOCAB
from .sealed import keyfile, pack, unseal
from .train import compare, encode, infer, scores, split


def check(ok):
    if not ok:
        raise ValueError("evaluation does not replay")


def close(actual, expected):
    if isinstance(expected, dict):
        check(set(actual) == set(expected))
        for k, v in expected.items():
            close(actual[k], v)
    elif isinstance(expected, list):
        check(len(actual) == len(expected))
        for a, b in zip(actual, expected):
            close(a, b)
    elif isinstance(expected, (float, int)):
        check(math.isclose(actual, expected, rel_tol=1e-5, abs_tol=1e-6))
    else:
        check(actual == expected)


def replay(directory, key):
    rows = unseal(directory / "episodes.enc", key, "episodes")
    model, = unseal(directory / "model.enc", key, "model")
    held = unseal(directory / "heldout.enc", key, "heldout")
    check(model["version"] == 1 and model["vocab"] == VOCAB)
    (train, valid, test), groups = split(rows)
    check(len(held) == len(test))
    x = np.stack([encode(r["prefix"]) for r in rows])
    y = np.array([r["label"] != "assent" for r in rows], dtype=np.float32)
    close(model["prior"], float(y[train].mean()))
    predictions = {"prior": np.full(len(y), y[train].mean())}
    for name in ("linear", "mlx"):
        params = [np.array(v, dtype=np.float32) for v in model["parameters"][name]]
        predictions[name] = infer(params, x)
    for i, r in zip(test, held):
        close(r, dict(id=rows[i]["id"], observed=rows[i]["label"],
                      predictions={k: float(v[i]) for k, v in predictions.items()}))
    validation = {k: float(np.mean((y[valid] - v[valid])**2)) for k, v in predictions.items()}
    baseline = min(("linear", "prior"), key=validation.get)
    models = {k: scores(y[test], v[test]) for k, v in predictions.items()}
    comparison = compare(y[test], predictions["mlx"][test], predictions[baseline][test],
                         [groups[i] for i in test])
    report = json.loads((directory / "metrics.json").read_bytes())
    expected = dict(train=len(train), validation=len(valid), test=len(test),
                    test_groups=len({groups[i] for i in test}),
                    test_challenges=sum(rows[i]["label"] == "challenge" for i in test),
                    test_probes=sum(rows[i]["label"] == "probe" for i in test),
                    baseline_selected_on_validation=baseline, validation_brier=validation,
                    brier_improvement=comparison, models=models)
    close({k: report[k] for k in expected}, expected)
    return expected, [r["id"] for r in held]


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run", type=Path, required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--root", required=True)
    parser.add_argument("--observer", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    a = parser.parse_args()
    d = a.run
    commits = subprocess.check_output([a.observer, "verify", "-state", d / "state",
                                       "-root", a.root, "-in", d / "observer.ndjson"])
    check(json.loads(commits)["root"] == a.root)
    key = keyfile(a.key)
    rows = unseal(d / "episodes.enc", key, "episodes")
    signed = [json.loads(line) for line in (d / "observer.ndjson").read_bytes().splitlines()]
    check([sha256(pack(e)).hexdigest() for e in rows] ==
          [r["evidence_sha256"] for r in signed if r["kind"] in ("objection", "decision")])
    result, ids = replay(d, key)
    filenames = ["episodes.enc", "model.enc", "heldout.enc", "metrics.json"]
    artifacts = {name: sha256((d / name).read_bytes()).hexdigest() for name in filenames}
    now = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
    batch = []

    def add(kind, item, parents):
        evidence = pack(item)
        digest = sha256(evidence).hexdigest()
        batch.append(dict(id=digest, kind=kind, scope="instantia/reply-model/v1",
                          observed_at=now, parents=parents, evidence_sha256=digest))
        (a.out / (digest + ".json")).write_bytes(evidence)
        return digest

    a.out.mkdir(mode=0o700, exist_ok=False)
    candidate = add("proposal", dict(dataset_root=a.root, artifacts=artifacts,
                                    hypothesis="Lower held-out Brier loss than the training prior"), [])
    # Commit to every test example, including its order. Large batches use a
    # digest over all test IDs in place of a parent list above the protocol cap.
    gain = result["models"]["prior"]["brier"] - result["models"]["mlx"]["brier"]
    evidence = add("objection" if gain <= 0 else "decision",
                   dict(prior_gain=gain, replay=result, heldout=ids), [candidate] + (ids if len(ids) < 256 else []))
    add("decision", dict(action="research_only", reason="Reply labels cannot establish decision quality",
                         supervisor="offline evaluation", verified_gain_over_prior=gain), [candidate, evidence])
    delta = b"".join(pack(item) + b"\n" for item in batch)
    (a.out / "append.ndjson").write_bytes(delta)
    (a.out / "all.ndjson").write_bytes((d / "observer.ndjson").read_bytes() + delta)
    print(json.dumps(dict(verified=len(ids), prior_gain=gain, action="research_only")))


if __name__ == "__main__":
    main()
