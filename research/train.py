"""Train a local next-reply probe with MLX. It has no permission to approve work."""
import argparse
from collections import defaultdict
import json
import math
import os
from pathlib import Path

import numpy as np

from .pilot import VOCAB
from .sealed import keyfile, pack, seal, unseal


def encode(prefix):
    """One block for the current message, two for recent user and assistant history."""
    x = np.zeros((3, len(VOCAB)), dtype=np.float32)
    for n, block in enumerate(reversed(prefix[-5:])):
        slot = 0 if n == 0 else 1 if n % 2 else 2
        for token in block:
            x[slot, VOCAB.index(token)] += 1 if n <= 2 else 0.5
    return x.flatten()


def split(rows):
    # A copied proposal or conversation must never bridge two splits.
    parent = {}

    def find(q):
        parent.setdefault(q, q)
        while parent[q] != q:
            parent[q] = parent[parent[q]]
            q = parent[q]
        return q

    for r in rows:
        for other in [r["fingerprint"], *r.get("also_in", [])]:
            parent[find(other)] = find(r["group"])
    groups = defaultdict(list)
    for i, r in enumerate(rows):
        groups[find(r["group"])].append(i)
    # Fixed, group-stratified allocation. Balance the three label counts, not scores.
    labels = ["assent", "probe", "challenge"]
    sizes = np.eye(3)[[labels.index(r["label"]) for r in rows]]
    target = np.maximum(1, np.outer([.60, .20, .20], sizes.sum(axis=0)))
    used = np.zeros_like(target)
    bins = [[], [], []]
    for group, indices in sorted(groups.items(), key=lambda item: (-len(item[1]), item[0])):
        counts = sizes[indices].sum(axis=0)
        delta = ((used + counts - target)**2 - (used - target)**2) / target
        k = int(delta.sum(axis=1).argmin())
        bins[k].extend(indices)
        used[k] += counts
    if any(len(b) < 4 or len({rows[i]["label"] == "assent" for i in b}) < 2 for b in bins):
        raise ValueError("insufficient independent groups of each class for a three-way split")
    return [np.array(b) for b in bins], [find(r["group"]) for r in rows]


def scores(y, p):
    # Ties enter together, including the constant prior.
    pos, neg = p[y == 1], p[y == 0]
    wins = sum((neg < q).sum() + .5 * (neg == q).sum() for q in pos)
    tp = fp = 0
    ap = 0.
    for q in sorted(set(p), reverse=True):
        s = y[p == q]
        hit = s.sum()
        tp += hit
        fp += len(s) - hit
        ap += hit * tp / (tp + fp)
    return {"brier": float(np.mean((p - y)**2)),
            "auroc": float(wins / (len(pos) * len(neg))),
            "average_precision": float(ap / len(pos))}


def infer(params, x):
    if len(params) == 2:
        w, b = params
        logits = x @ w + b
    else:
        w, b, v, offset = params
        logits = np.tanh(x @ w + b) @ v + offset
    return 1 / (1 + np.exp(-np.clip(logits, -40, 40)))


def fit(x, y, train, valid, hidden):
    import mlx.core as mx
    mx.random.seed(812)
    xt, yt = mx.array(x[train]), mx.array(y[train])
    p = float(y[train].mean())
    offset = mx.array(math.log(p / (1-p)))
    params = ([mx.random.normal((x.shape[1], hidden)) * .12, mx.zeros((hidden,)),
               mx.random.normal((hidden,)) * .12, offset]
              if hidden else [mx.zeros((x.shape[1],)), offset])

    def loss(a):
        z = mx.tanh(xt @ a[0] + a[1]) @ a[2] + a[3] if hidden else xt @ a[0] + a[1]
        penalty = sum(mx.sum(w*w) for w in a[::2])
        return mx.mean(mx.logaddexp(mx.zeros_like(z), z) - yt * z) + .01 * penalty

    grad = mx.grad(loss)
    best = None
    for epoch in range(1, 161):
        params = [a - .18 * g for a, g in zip(params, grad(params))]
        mx.eval(*params)
        if epoch in (1, 5, 10, 20, 40, 80, 160):
            frozen = [np.array(a) for a in params]
            metric = float(np.mean((infer(frozen, x[valid]) - y[valid])**2))
            if best is None or metric < best[0]:
                best = metric, epoch, frozen
    return best


def compare(y, pred, baseline, group_ids):
    # Paired resampling by connected conversation group. Positive favors the neural model.
    deltas = (baseline - y)**2 - (pred - y)**2
    index = defaultdict(list)
    for i, g in enumerate(group_ids):
        index[g].append(i)
    sums = np.array([deltas[ix].sum() for ix in index.values()])
    counts = np.array([len(ix) for ix in index.values()])
    draw = np.random.default_rng(31).integers(len(index), size=(2000, len(index)))
    samples = sums[draw].sum(axis=1) / counts[draw].sum(axis=1)
    return dict(gain=float(deltas.mean()), interval95=np.quantile(samples, [.025, .975]).tolist())


def run(directory, key):
    rows = unseal(directory / "episodes.enc", key, "episodes")
    x = np.stack([encode(r["prefix"]) for r in rows])
    y = np.array([r["label"] != "assent" for r in rows], dtype=np.float32)
    (train, valid, test), groups = split(rows)
    prior = np.full(len(test), y[train].mean())
    preds = {"prior": prior}
    epochs, saved = {}, {}
    validation = {"prior": float(np.mean((y[valid] - prior[0])**2))}
    for name, hidden in (("linear", 0), ("mlx", 4)):
        validation[name], epochs[name], params = fit(x, y, train, valid, hidden)
        saved[name] = [a.tolist() for a in params]
        preds[name] = infer(params, x[test])
    chosen = min(("linear", "prior"), key=validation.get)
    metrics = {
        "target": "probe or challenge versus assent among labeled replies",
        "train": len(train), "validation": len(valid), "test": len(test),
        "test_groups": len({groups[i] for i in test}),
        "test_challenges": sum(rows[i]["label"] == "challenge" for i in test),
        "test_probes": sum(rows[i]["label"] == "probe" for i in test),
        "parameters": sum(np.size(v) for v in saved["mlx"]),
        "epochs": epochs, "validation_brier": validation,
        "models": {k: scores(y[test], v) for k, v in preds.items()},
        "baseline_selected_on_validation": chosen,
        "brier_improvement": compare(y[test], preds["mlx"], preds[chosen], [groups[i] for i in test]),
    }
    seal(directory / "model.enc", key, "model",
         [dict(vocab=VOCAB, parameters=saved, prior=float(prior[0]), version=1)])
    seal(directory / "heldout.enc", key, "heldout",
         [dict(id=rows[i]["id"], observed=rows[i]["label"],
               predictions={k: float(v[n]) for k, v in preds.items()}) for n, i in enumerate(test)])
    with (directory / "metrics.json").open("xb") as f:
        f.write(pack(metrics))
    return metrics


def predict(directory, key, prefix):
    model, = unseal(directory / "model.enc", key, "model")
    if model["version"] != 1 or model["vocab"] != VOCAB or not 1 <= len(prefix) <= 5:
        raise ValueError("unsupported model or context")
    x = encode(prefix)
    return {"prior": model["prior"], **{
        name: float(infer([np.array(v, dtype=np.float32) for v in params], x))
        for name, params in model["parameters"].items()}}


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run", type=Path, required=True)
    parser.add_argument("--key", type=Path, required=True)
    parser.add_argument("--predict", help="JSON array of one to five decision-token arrays ending with assistant")
    args = parser.parse_args()
    key = keyfile(args.key)
    result = (predict(args.run, key, json.loads(args.predict)) if args.predict else run(args.run, key))
    print(json.dumps(result, indent=2, allow_nan=False))


if __name__ == "__main__":
    main()
