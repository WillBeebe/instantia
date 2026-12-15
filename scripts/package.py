#!/usr/bin/env python3
"""Build the exact tagged source, excluding local files and run data."""
import argparse
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile


def build(tag: str, destination: Path) -> None:
    if not re.fullmatch(r"v\d+\.\d+\.\d+", tag):
        raise ValueError("expected a release tag")
    repo = Path(__file__).resolve().parents[1]

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repo)

    revision = git("rev-parse", "--verify", "refs/tags/" + tag + "^{commit}").decode().strip()
    stamp = int(git("show", "-s", "--format=%ct", revision))
    destination.mkdir(mode=0o700, parents=True, exist_ok=False)
    manifest = []
    with tempfile.TemporaryDirectory() as tmp:
        src = Path(tmp)
        with tarfile.open(fileobj=io.BytesIO(git("archive", revision))) as tf:
            tf.extractall(src, filter="data")
        tools = ["instantia"]
        if (src / "cmd/instantia-history").is_dir():
            tools.append("instantia-history")
        if (src / "cmd/instantia-samples").is_dir():
            tools.append("instantia-samples")
        for platform in ["darwin-arm64", "darwin-amd64", "linux-amd64", "linux-arm64"]:
            system, arch = platform.split("-")
            env = dict(os.environ, GOOS=system, GOARCH=arch, GOAMD64="v1",
                       CGO_ENABLED="0", GOWORK="off", GOFLAGS="", GOENV="off", GOPROXY="off")
            for tool in tools:
                subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                                "-ldflags=-s -w -buildid=", "-o", "bin/" + tool, "./cmd/" + tool],
                               cwd=src, env=env, check=True)
            (src / "VERSION").write_text(tag + "\n" + revision + "\n")
            name = f"instantia-{tag}-{platform}"
            archive = destination / (name + ".tar.gz")
            entries = ["README.md", "LICENSE", "VERSION", "docs", "bin", "examples/nectere",
                       "scripts/rehearse.sh", "scripts/check-nectere.sh"]
            if (src / "research").is_dir():
                entries.extend(["research", "history/README.md"])
            with archive.open("xb") as output, gzip.GzipFile(filename="", mode="wb", fileobj=output,
                                                              mtime=0) as gz, tarfile.open(mode="w", fileobj=gz) as tf:
                for item in entries:
                    path = src / item
                    files = sorted(path.rglob("*")) if path.is_dir() else [path]
                    for file in files:
                        if not file.is_file():
                            continue
                        if file.is_symlink():
                            raise ValueError("refusing symlink in release")
                        info = tf.gettarinfo(str(file), name + "/" + file.relative_to(src).as_posix())
                        info.uid = info.gid = 0
                        info.uname = info.gname = ""
                        info.mtime = stamp
                        info.mode = 0o755 if os.access(file, os.X_OK) else 0o644
                        with file.open("rb") as inp:
                            tf.addfile(info, inp)
            digest = hashlib.sha256(archive.read_bytes()).hexdigest()
            manifest.append(f"{digest}  {archive.name}\n")
            print(archive.name, digest, flush=True)
    (destination / "SHA256SUMS").write_text("".join(manifest))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("tag")
    parser.add_argument("directory", type=Path)
    options = parser.parse_args()
    build(options.tag, options.directory.resolve())
