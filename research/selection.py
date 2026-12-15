"""Select one synthetic calendar replay per slate. Never used for acceptance."""

import argparse
from datetime import datetime
from hashlib import sha256
import json
import math
import os
from pathlib import Path
import re
import stat
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
SEED = 117
STEPS = 256
WIDTH = 16
LEARNING_RATE = 0.04


def generator(mode, choices=None):
    """Use the compiled local formatters. The only scorer input is indices."""
    if (ROOT / "go.mod").is_file():
        command = ["go", "run", "-mod=readonly", "./cmd/instantia-samples", mode]
    else:
        # Release archives have no Go sources. Use only the bundled executable.
        binary = ROOT / "bin" / "instantia-samples"
        if not binary.is_file() or binary.resolve() != binary:
            raise FileNotFoundError("Expected a bundled bin/instantia-samples executable")
        command = [str(binary), mode]
    data = b"" if choices is None else json.dumps(choices).encode()
    result = subprocess.run(
        command, cwd=ROOT, input=data, capture_output=True, check=True,
        env=dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local"),
        timeout=120,
    )
    return json.loads(result.stdout)


def features(stamp):
    """Only wall-clock time and signed numeric offset, scaled by fixed constants."""
    t = datetime.fromisoformat(stamp)
    second = 3600 * t.hour + 60 * t.minute + t.second
    return second / 43200 - 1, t.utcoffset().total_seconds() / 43200


SCHEMA = "instantia/selection-weights/v1"
LIMIT = 16384
LAYERS = (
    ("layers.0.weight", (WIDTH, 2)), ("layers.0.bias", (WIDTH,)),
    ("layers.2.weight", (1, WIDTH)), ("layers.2.bias", (1,)),
)
STAMP = re.compile(
    r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}"
    r"(?:[.][0-9]{1,9})?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])"
)


def network():
    import mlx.nn as nn
    return nn.Sequential(nn.Linear(2, WIDTH), nn.Tanh(), nn.Linear(WIDTH, 1))


def save_model(path, model):
    from mlx.utils import tree_flatten

    params = dict(tree_flatten(model.parameters()))
    weights = [v for name, _ in LAYERS for v in params[name].reshape(-1).tolist()]
    data = json.dumps({"schema": SCHEMA, "weights": weights}, allow_nan=False)
    fd = os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as output:
        output.write(data + "\n")


def parse_json(stream):
    data = stream.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("input too large")

    def unique(pairs):
        if len(pairs) != len(dict(pairs)):
            raise ValueError("duplicate JSON field")
        return dict(pairs)

    return json.loads(data.decode("utf-8"), object_pairs_hook=unique)


def load_model(path):
    import mlx.core as mx

    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "rb") as stream:
        if not stat.S_ISREG(os.fstat(fd).st_mode):
            raise ValueError("expected a regular weights file")
        doc = parse_json(stream)
    if (type(doc) is not dict or set(doc) != {"schema", "weights"}
            or doc["schema"] != SCHEMA):
        raise ValueError("unsupported model schema")
    values = doc["weights"]
    if (type(values) is not list or len(values) != sum(math.prod(shape) for _, shape in LAYERS)
            or any(type(v) not in (int, float) or not abs(v) <= 3.4e38 for v in values)):
        raise ValueError("expected 65 finite float32 weights")
    weights, start = [], 0
    for name, shape in LAYERS:
        stop = start + math.prod(shape)
        weights.append((name, mx.array(values[start:stop], dtype=mx.float32).reshape(shape)))
        start = stop
    model = network()
    model.load_weights(weights, strict=True)
    return model


def rank(path, stream):
    stamps = parse_json(stream)
    if (type(stamps) is not list or not 1 <= len(stamps) <= 64
            or not all(isinstance(s, str) and STAMP.fullmatch(s) for s in stamps)):
        raise ValueError("expected 1 to 64 timestamps with numeric offsets or Z")
    return {"index": picks(load_model(path), [stamps])[0]}


def select(train, slates, save=None):
    import mlx.core as mx
    import mlx.nn as nn
    import mlx.optimizers as optim

    mx.random.seed(SEED)
    model = network()
    opt = optim.Adam(learning_rate=LEARNING_RATE)
    x = mx.array([features(row["input"]) for row in train], dtype=mx.float32)
    y = mx.array([row["label"] for row in train], dtype=mx.float32)

    def loss(net):
        logits = net(x).squeeze(-1)
        return nn.losses.binary_cross_entropy(logits, y, with_logits=True, reduction="mean")

    step = nn.value_and_grad(model, loss)
    for _ in range(STEPS):
        value, grads = step(model)
        opt.update(model, grads)
        mx.eval(value, model.parameters(), opt.state)

    if save is not None:
        save_model(save, model)
    return picks(model, slates)


def picks(model, slates):
    import mlx.core as mx

    # No optimization or feature scaling on the evaluation split.
    held = mx.array([[features(stamp) for stamp in row] for row in slates], dtype=mx.float32)
    logits = model(held).squeeze(-1)
    if not mx.all(mx.isfinite(logits)).item():
        raise ValueError("nonfinite model score")
    return mx.argmax(logits, axis=1).tolist()


def experiment(save=None):
    import mlx.core as mx

    dataset = generator("samples")
    choices = select(dataset["train"], dataset["test"], save)
    report = generator("score", choices)
    n = report["slates"]
    for row in report["scores"].values():
        row["before_top1"] = row["before_hits"] / n
        row["after_top1"] = row["after_hits"] / n
    candidates = n * report["width"]
    report["uniform_expected_top1"] = {
        "before": report["before_failures"] / candidates,
        "after": report["after_failures"] / candidates,
    }
    report["training"] = {
        "examples": len(dataset["train"]),
        "failures": sum(row["label"] for row in dataset["train"]),
        "seed": SEED, "steps": STEPS, "hidden": WIDTH, "learning_rate": LEARNING_RATE,
        "mlx": mx.__version__, "device": str(mx.default_device()),
    }
    report["pick_sha256"] = sha256(bytes(choices)).hexdigest()
    return report


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--save", metavar="FILE", help="train and save new synthetic weights")
    mode.add_argument("--rank", metavar="MODEL", help="recommend a zero-based index for stdin JSON")
    args = parser.parse_args()
    try:
        result = rank(args.rank, sys.stdin.buffer) if args.rank is not None else experiment(args.save)
    except FileExistsError:
        parser.error("output already exists")
    except (OSError, ValueError, RuntimeError, RecursionError, OverflowError):
        parser.error("invalid or inaccessible input, model or output")
    print(json.dumps(result, indent=2, sort_keys=True))
