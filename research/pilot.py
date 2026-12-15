"""Local historical replay. No text, filenames, arbitrary vocabulary or network in outputs."""
import argparse
from collections import Counter, defaultdict
from datetime import datetime, timezone
from hashlib import sha256
from itertools import groupby
import json
import os
from pathlib import Path
import re
import subprocess

from .sealed import ident, keyfile, pack, seal, unseal
from .sources import iter_turns

# Deliberately weak labels. Unknown and mixed replies stay out of training.
PUSH = re.compile(r"^(?:no\b|nope\b|wait\b|stop\b|but\b|actually\b|why (?:did|would|are|is|not|do)\b)|\b(?:i disagree|you missed|you forgot|wrong|incorrect|mistake|that's not|that isn't|doesn't work|still (?:fails?|broken|not)|are you sure|i meant|i asked|shouldn't|don't do|instead of|push back|why didn't)\b")
PROBE = re.compile(r"\b(?:why|how come|what about|i thought|prove|verify|double.check|challenge|pushback|push back|rethink|reconsider|evidence|wouldn't|isn't|did you|should we|what if|how do (?:you|we) know|could you explain|can you explain|are we sure|are you certain|can we check)\b")
YES = re.compile(r"^(?:yes|yep|yeah|sure|ok(?:ay)?|go ahead|agreed|i agree|let's do (?:it|that)|do it|please do|ship it|sounds good|looks good|great|perfect|excellent|beautiful|nice|love it|good (?:idea|work|job)|awesome|continue|proceed)\b")
MIXED = re.compile(r"\b(?:but|except|however|although|instead|unless|don't|not|no)\b")
CITE = re.compile(r"(?<![\w])([0-9a-f]{7,40}|[0-9a-f]{64})(?![\w])", re.I)
MOVES = {
    "ask": r"\?",
    "recommend": r"\b(?:recommend|suggest|prefer|should|would)\b",
    "commit": r"\b(?:i'll|i will|going to|let me)\b",
    "done": r"\b(?:completed|shipped|done|fixed|merged|implemented|added|pushed|deployed)\b",
    "evidence": r"\b(?:verified|confirmed|checked|tested|measured|evidence|passed)\b",
    "risk": r"\b(?:risk|unsafe|warning|danger|irreversible|breaks?|failing|failed)\b",
    "boundary": r"\b(?:can't|cannot|won't|unable|blocked|missing|permission|requires?)\b",
    "uncertain": r"\b(?:likely|might|possibly|uncertain|unsure|probably|may|guess)\b",
    "alternatives": r"\b(?:option|alternative|tradeoff|instead|versus|either|choice)\b",
    "reason": r"\b(?:because|therefore|reason|due to|since|means)\b",
    "revision": r"\b(?:you're right|i missed|my mistake|correction|i was wrong|i misunderstood|overlooked)\b",
    "hold": r"\b(?:still recommend|disagree|stand by|push back|still think)\b",
    "conditional": r"\b(?:unless|if|when|otherwise)\b",
    "code": r"`",
    "numbers": r"\d",
}
PATTERNS = {k: re.compile(v) for k, v in MOVES.items()}
VOCAB = ["empty", "short", "medium", "long", "challenge", "assent", "probe", "other", *MOVES]


def normalize(text):
    return " ".join(text.lower().replace("’", "'").split())


def label(text):
    if len(text) > 1500 or text.startswith(("<", "#", "`", "{", "[")):
        return "other"
    if YES.search(text):
        return "other" if MIXED.search(text) or PUSH.search(text) or PROBE.search(text) else "assent"
    if PUSH.search(text):
        return "challenge"
    return "probe" if PROBE.search(text) else "other"


def moves(text):
    length = "short" if len(text) < 180 else "long" if len(text) > 1000 else "medium"
    return [length] + [name for name, regex in PATTERNS.items() if regex.search(text)]


def stamp(raw):
    try:
        if raw and re.fullmatch(r"\d+(?:\.\d+)?", raw):
            v = float(raw)
            dt = datetime.fromtimestamp(v / (1000 if v > 1e11 else 1), timezone.utc)
        else:
            dt = datetime.fromisoformat((raw or "").replace("Z", "+00:00"))
        if dt.tzinfo:
            return dt.astimezone(timezone.utc).isoformat().replace("+00:00", "Z")
    except (ValueError, OverflowError, OSError):
        pass
    return None


def git_rows(name, path, ref):
    if not re.fullmatch(r"[a-zA-Z0-9_.-]{1,64}", name):
        raise ValueError("invalid repository alias")

    def git(*args, data=None):
        return subprocess.run(["git", "--no-replace-objects", "-C", path, *args], input=data,
                              stdout=subprocess.PIPE, check=True,
                              env=dict(os.environ, GIT_NO_LAZY_FETCH="1", GIT_TERMINAL_PROMPT="0")).stdout

    if git("rev-parse", "--is-shallow-repository").strip() != b"false":
        raise ValueError("expected a full repository")
    tip = git("rev-parse", "--verify", "--end-of-options", ref + "^{commit}").strip().decode()
    rows = git("rev-list", "--reverse", "--topo-order", "--timestamp", "--parents", tip).decode().splitlines()
    for i in range(0, len(rows), 200):
        group = [r.split() for r in rows[i:i + 200]]
        objects = git("cat-file", "--batch", data=b"".join((r[1] + "\n").encode() for r in group))
        offset = 0
        for seconds, oid, *parents in group:
            end = objects.index(b"\n", offset)
            actual, kind, size = objects[offset:end].decode().split()
            offset = end + 1
            raw = objects[offset:offset + int(size)]
            offset += len(raw) + 1
            header = raw.partition(b"\n\n")[0].splitlines()
            if (actual != oid or kind != "commit" or len(raw) != int(size)
                    or [line[7:].decode() for line in header if line.startswith(b"parent ")] != parents):
                raise ValueError("inconsistent Git history")
            yield dict(id=oid, parents=parents, kind="commit", scope=name, observed_at=stamp(seconds),
                       evidence_sha256=sha256(raw).hexdigest()), any(h.startswith(b"gpgsig ") for h in header)


def episodes(turns, key, stats, exclude):
    # Group contiguous display blocks. The last assistant message before a user reply
    # is the candidate. No part of that reply or later text enters the feature window.
    for (source, cid), conversation in groupby(turns, key=lambda t: (t.source, t.conversation)):
        group = ident(key, "conversation", source, cid)
        stats[source]["sessions"] += 1
        history = []
        prior = None
        for role, chunks in groupby(conversation, key=lambda t: t.role):
            chunks = list(chunks)
            stats[source]["blocks"] += len(chunks)
            msg = chunks[-1] if role == "assistant" else chunks[0]
            text = normalize(msg.text)
            if (not text or len(text) > 24000 or text.startswith(("<", "# agents.md", "[system"))
                    or any(word in text for word in exclude)):
                history, prior = [], None
                continue
            if role == "assistant":
                prior = (msg, text)
                history.append(moves(text))
                continue
            feedback = label(text)
            if prior and feedback != "other":
                proposal, body = prior
                eid = ident(key, "episode", body, text)
                yield dict(id=eid, group=group, source=source, label=feedback,
                           prefix=history[-5:], fingerprint=ident(key, "body", body),
                           proposal=ident(key, "block", group, proposal.turn, proposal.text),
                           feedback=ident(key, "block", group, msg.turn, msg.text),
                           start=stamp(proposal.timestamp), end=stamp(msg.timestamp),
                           mentions=sorted(set(CITE.findall(body + " " + text))))
            prior = None
            history.append([feedback, *moves(text)])


def build(sources, repos, ref, key, exclude=()):
    stats = defaultdict(Counter)
    commits, prefixes = {}, defaultdict(set)
    git_stats = defaultdict(Counter)
    for name, path in repos:
        for row, header in git_rows(name, path, ref):
            oid = row["id"]
            if oid in commits:
                continue
            commits[oid] = row
            prefixes[oid[:7]].add(oid)
            git_stats[name]["commits"] += 1
            git_stats[name]["signature_headers"] += int(header)
    episodes_by_id = {}
    for source, path in sources:
        if source == "antigravity_artifacts":
            raise ValueError("summaries are ineligible for decision training")
        for e in episodes(iter_turns(source, path), key, stats, exclude):
            links = set()
            for mention in e.pop("mentions"):
                candidates = [oid for oid in prefixes.get(mention[:7], ()) if oid.startswith(mention)]
                if len(candidates) == 1:
                    links.add(candidates[0])
            if e["id"] in episodes_by_id:
                stats[source]["duplicate"] += 1
                original = episodes_by_id[e["id"]]
                if e["group"] != original["group"]:
                    original.setdefault("also_in", []).append(e["group"])
                continue
            e["links"] = sorted(links)[:64]
            episodes_by_id[e["id"]] = e
            stats[source][e["label"]] += 1
            stats[source]["linked"] += bool(e["links"])
    return dict(sources=dict(stats), repositories=dict(git_stats)), list(commits.values()), list(episodes_by_id.values())


def events(commits, samples, now):
    yield from commits
    for e in samples:
        pid = e["id"] + "-p"
        yield dict(id=pid, parents=[], scope=e["group"], kind="proposal",
                   observed_at=e["start"] or now, evidence_sha256=e["proposal"])
        yield dict(id=e["id"], parents=[pid, *e["links"]], scope=e["group"],
                   kind="objection" if e["label"] != "assent" else "decision",
                   observed_at=e["end"] or now, evidence_sha256=sha256(pack(e)).hexdigest())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", action="append", required=True, metavar="FORMAT=PATH")
    parser.add_argument("--repo", action="append", default=[], metavar="ALIAS=PATH")
    parser.add_argument("--ref", default="origin/main")
    parser.add_argument("--exclude-file", type=Path)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--key", type=Path, required=True)
    args = parser.parse_args()
    os.umask(0o077)
    directory = args.out.resolve()
    if any((p / ".git").exists() for p in [directory, *directory.parents, *args.key.resolve().parents]):
        parser.error("keep inputs, keys and output outside repositories")
    key = keyfile(args.key, create=not args.key.exists())
    directory.mkdir(mode=0o700, exist_ok=False)
    exclude = [normalize(w) for w in args.exclude_file.read_text().splitlines() if w.strip()] if args.exclude_file else []
    summary, commits, samples = build([s.split("=", 1) for s in args.source],
                                     [r.split("=", 1) for r in args.repo], args.ref, key, exclude)
    now = datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")
    summary.update(episodes=len(samples), imported_at=now, undated=sum(not e["end"] for e in samples))
    seal(directory / "episodes.enc", key, "episodes", samples)
    restored = unseal(directory / "episodes.enc", key, "episodes")
    with (directory / "observer.ndjson").open("xb") as output:
        for event in events(commits, restored, now):
            output.write(pack(event) + b"\n")
    (directory / "summary.json").write_bytes(pack(summary))
    print(json.dumps(summary, indent=2))


if __name__ == "__main__":
    main()
