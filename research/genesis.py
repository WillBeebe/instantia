#!/usr/bin/env python3
"""A prospective, single-operator signing exercise for a fresh synthetic repo."""

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


EMAIL = "example@instantia.invalid"
NAME = "Instantia Example"
MARKER = b"instantia/genesis/v1\n"
SETTING = "example.json"
GENESIS = {"proposal": "Start with a batch size of eight.", "decision": "Adopt eight.", "value": 8}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def canonical(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False).encode()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def command(args, cwd, data=b""):
    # Ignore ambient Git invocation, signing agent, author and config settings.
    env = {"PATH": os.environ.get("PATH", os.defpath), "LC_ALL": "C", "TZ": "UTC",
           "HOME": str(cwd), "GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull,
           "GIT_NO_REPLACE_OBJECTS": "1", "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": ""}
    p = subprocess.run(args, cwd=cwd, input=data, env=env, stdout=subprocess.PIPE,
                       stderr=subprocess.PIPE, timeout=60)
    label = next(arg for arg in args[1:] if arg != "-c" and "=" not in str(arg))
    require(p.returncode == 0, f"{Path(args[0]).name} {label} failed")
    return p.stdout


def git(repo, *args):
    return command(["git", "-c", "core.hooksPath=" + os.devnull, "-c", "core.fsmonitor=false",
                    "-c", "gpg.format=ssh", "-c", "gpg.ssh.program=ssh-keygen",
                    "-c", "gc.auto=0", *args], repo)


def initialize(home, observer):
    command(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", EMAIL,
             "-f", "signer"], home)
    (home / "allowed_signers").write_bytes(EMAIL.encode() + b" " + (home / "signer.pub").read_bytes())
    command([observer, "keygen", "-key", "observer.key"], home)
    (home / "format").write_bytes(MARKER)
    (home / "versions").mkdir(mode=0o700)


def initialize_repo(repo, home):
    repo.mkdir(mode=0o700)
    git(repo, "init", "--quiet", "--template=", "--initial-branch=main", "--object-format=sha1")
    for name, value in {
        "user.name": NAME, "user.email": EMAIL, "user.signingkey": str(home / "signer"),
        "commit.gpgsign": "true", "gpg.format": "ssh",
        "gpg.ssh.allowedSignersFile": str(home / "allowed_signers"),
    }.items():
        git(repo, "config", "--local", name, value)


def validate(change):
    keys = {"proposal", "decision", "value"}
    require(type(change) is dict and set(change) in (keys, keys | {"objection"}), "invalid change")
    require(type(change["value"]) is int and 1 <= change["value"] <= 1000, "value must be 1 through 1000")
    for name in set(change) - {"value"}:
        text = change[name]
        require(type(text) is str and 0 < len(text) <= 256 and text.strip() == text
                and text.isprintable(), "expected a short synthetic explanation")


def subject(change):
    return "Record example decision " + digest(canonical(change))


def replay(home, repo):
    """Rebuild every observer input from the exact signed Git objects."""
    require((repo / ".git").is_dir() and not (repo / ".git").is_symlink(), "missing local Git directory")
    require(git(repo, "symbolic-ref", "HEAD") == b"refs/heads/main\n", "unexpected branch")
    require(not git(repo, "remote"), "unexpected Git remote")
    require(not git(repo, "status", "--porcelain", "--untracked-files=all"), "dirty example checkout")
    pub = (home / "signer.pub").read_bytes()
    allowed = (home / "allowed_signers").read_bytes()
    require(re.fullmatch(rb"ssh-ed25519 [A-Za-z0-9+/=]+ example@instantia\.invalid\n", pub)
            and allowed == EMAIL.encode() + b" " + pub, "unexpected signing identity")
    rows = []
    commits = git(repo, "rev-list", "--reverse", "HEAD").decode().splitlines()
    previous, value, objections = None, None, 0
    for oid in commits:
        git(repo, "-c", "gpg.ssh.allowedSignersFile=" + str(home / "allowed_signers"),
            "verify-commit", oid)
        raw = git(repo, "cat-file", "commit", oid)
        header, message = raw.split(b"\n\n", 1)
        require(b"gpgsig -----BEGIN SSH SIGNATURE-----" in header.splitlines(), "missing SSH signature")
        parents = [line[7:].decode() for line in header.splitlines() if line.startswith(b"parent ")]
        require(parents == ([previous] if previous else []), "expected an unbroken single-parent history")
        who = git(repo, "show", "-s", "--format=%an <%ae>%n%cn <%ce>%n%cI", oid).decode().splitlines()
        require(who[:2] == [f"{NAME} <{EMAIL}>"] * 2 and len(who) == 3, "unexpected Git identity")
        tree = git(repo, "ls-tree", oid)
        require(re.fullmatch(rb"100644 blob [0-9a-f]{40}\texample\.json\n", tree), "unexpected Git tree")
        body = git(repo, "cat-file", "blob", f"{oid}:{SETTING}")
        change = json.loads(body)
        validate(change)
        require(body == canonical(change) + b"\n" and message == subject(change).encode() + b"\n",
                "signed decision differs from expected format")
        require(previous or change == GENESIS, "unexpected genesis")
        require(value != change["value"], "no value change")

        def row(kind, evidence, links):
            record_id = oid if kind == "commit" else f"{kind}-{oid}"
            rows.append({"kind": kind, "scope": "sample" if kind == "commit" else "review",
                         "id": record_id, "parents": links, "observed_at": who[2],
                         "evidence_sha256": digest(evidence)})
            return record_id

        proposal = row("proposal", canonical({"proposal": change["proposal"], "value": change["value"],
                                               "signer": digest(pub)}), parents)
        links = [proposal]
        if "objection" in change:
            links.append(row("objection", canonical(change["objection"]), [proposal]))
            objections += 1
        decision = row("decision", canonical(change), links)
        row("commit", raw, parents + [decision])
        previous, value = oid, change["value"]

    return rows, {"head": previous, "commits": len(commits), "objections": objections, "value": value}


def observe(observer, home, version, action, rows, root=None, export=None):
    args = [observer, action, "-state", version / "state"]
    if action == "append":
        args.extend(["-key", home / "observer.key"])
    if root:
        args.extend(["-root", root])
    if export:
        args.extend(["-out", export])
    if rows:
        args.extend(["-in", "-"])
    return json.loads(command(args, home, b"".join(canonical(row) + b"\n" for row in rows)))


def verify(observer, home, version, root):
    rows, summary = replay(home, version / "repo")
    checked = observe(observer, home, version, "verify", rows, root)
    require(checked["root"] == root and len(rows) == checked["nodes"], "history mismatch")
    with tempfile.TemporaryDirectory(dir=home) as tmp:
        export = Path(tmp) / "verified"
        observe(observer, home, version, "export", [], root, export)
        for name in ("nodes.json", "pins.json"):
            require((export / name).read_bytes() == (version / "export" / name).read_bytes(),
                    "export differs from verified history")
    return dict(summary, root=root, nodes=len(rows))


def publish(observer, home, change, root=None):
    """Prepare the next self-contained local snapshot, then advance the pointer."""
    validate(change)
    versions = home / "versions"
    with tempfile.TemporaryDirectory(dir=home) as tmp:
        work = Path(tmp)
        candidate = work / "candidate"
        repo = candidate / "repo"
        if root:
            prior = versions / root
            checked = verify(observer, home, prior, root)
            require(change["value"] != checked["value"], "choose a new value")
            shutil.copytree(prior, candidate, ignore=shutil.ignore_patterns("export"))
        else:
            candidate.mkdir(mode=0o700)
            initialize_repo(repo, home)
        (repo / SETTING).write_bytes(canonical(change) + b"\n")
        git(repo, "add", "--", SETTING)
        git(repo, "commit", "--quiet", "-S" + str(home / "signer"), "-m", subject(change))
        rows, _ = replay(home, repo)
        new = observe(observer, home, candidate, "append", rows, root, candidate / "export")
        require(new["added"] == 3 + int("objection" in change), "unexpected event count")
        report = verify(observer, home, candidate, new["root"])
        candidate.rename(versions / report["root"])
        pointer = work / "current"
        pointer.write_text(report["root"] + "\n")
        pointer.replace(home / "current")
        return report


def run(args):
    observer = args.observer.resolve(strict=True)
    home = args.dir.absolute()
    require(not home.is_symlink(), "use a real exercise directory")
    home = home.resolve()
    require(all(not (p / ".git").exists() for p in (home, *home.parents)), "use a location outside Git")
    if args.action == "start":
        home.mkdir(mode=0o700, exist_ok=False)
        initialize(home, observer)
    require(home.is_dir() and home.stat().st_mode & 0o077 == 0 and (home / "format").read_bytes() == MARKER,
            "use a private exercise created with start")
    with (home / "format").open("rb") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if args.action == "start":
            return publish(observer, home, GENESIS)
        require(re.fullmatch("[0-9a-f]{64}", args.root)
                and (home / "current").read_text() == args.root + "\n", "expected the current retained root")
        if args.action == "verify":
            return verify(observer, home, home / "versions" / args.root, args.root)
        change = dict(value=args.value, proposal=args.proposal, decision=args.decision)
        if args.objection is not None:
            change["objection"] = args.objection
        return publish(observer, home, change, args.root)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    for action in ("start", "record", "verify"):
        p = actions.add_parser(action)
        p.add_argument("--dir", type=Path, required=True)
        p.add_argument("--observer", type=Path, required=True)
        if action != "start":
            p.add_argument("--root", required=True)
        if action == "record":
            p.add_argument("--value", type=int, required=True)
            p.add_argument("--proposal", required=True)
            p.add_argument("--decision", required=True)
            p.add_argument("--objection")
    args = parser.parse_args()
    os.umask(0o077)
    try:
        print(json.dumps(run(args), sort_keys=True))
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        message = str(exc) if type(exc) is ValueError else "local operation failed"
        parser.exit(1, f"genesis: {message}\n")


if __name__ == "__main__":
    main()
