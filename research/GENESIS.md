# Sign changes from the first commit

This local exercise creates a new Git repository that records a synthetic batch size. Every change includes an explicit proposal, an optional objection and a decision. Git signs the commit with a fresh SSH key. A separate observer key signs the corresponding [Nexum history](../history/README.md). One operator controls both keys.

Use Python 3.11 or later, Git with SSH commit signing, OpenSSH with `ssh-keygen -Y` support and the `instantia-history` binary on macOS or Linux. Run the commands from the release or source root. For a source checkout, first build the observer with `go build -o bin/instantia-history ./cmd/instantia-history`.

## Create the first signed snapshot

```sh
set -eu
umask 077
base=$(mktemp -d)
exercise="$base/session"
observer="$PWD/bin/instantia-history"
python3 research/genesis.py start --dir "$exercise" --observer "$observer" > "$base/start.json"
cat "$base/start.json"
first=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$base/start.json")
```

The exercise starts at eight. One signed Git commit corresponds to three signed observer records. Retain the root independently before continuing. The temporary files beside this session illustrate the handoff on a single machine.

## Record and check a change

```sh
python3 research/genesis.py record --dir "$exercise" --observer "$observer" \
  --root "$first" --value 12 \
  --proposal "Increase the batch size to twelve." \
  --objection "Larger batches could exceed the sample memory budget." \
  --decision "Try twelve in this local exercise." > "$base/next.json"
cat "$base/next.json"
next=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$base/next.json")
python3 research/genesis.py verify --dir "$exercise" --observer "$observer" --root "$next"
```

Expect two signed commits, seven observer nodes and one objection. The next `record` takes the latest retained root and a different integer between 1 and 1,000. Omit `--objection` when there is none. Supply only synthetic text. Git retains these explanations and command arguments can appear in shell history.

## What the checks cover

The proposal cites the previous Git commit when one exists. An objection cites its proposal. The decision cites both. The commit cites the decision and its Git parent. The observer also maintains a separate signed import sequence. Its signing time follows the source observation, subject to the local clock.

The verifier checks the entire Git chain from the first commit, the allowed SSH signer, the example tree and the decision digest in each message. It regenerates every observer input from those signed commits and checks the complete history against the supplied root. It compares both exported files with a fresh verified export. A stale root, dirty checkout, unsigned commit or changed graph stops the operation.

The exercise uses a fresh directory outside Git. It installs no hooks, configures only its own repository and has no remote. Each version lives at `$exercise/versions/<root>`. The `repo`, `state` and `export` subdirectories contain the signed checkout, observer history and the two Nectere input files. A successful record advances `current` after verifying a new snapshot. Previous snapshots remain in place, so storage grows with each copy. Use small exercises on a trusted local filesystem.

The observer key and SSH key are unencrypted private files outside the example checkout. Keep the entire exercise private. An independently retained root protects against accepting a substituted history. These signatures establish no independent reviewers, real-world approval or trustworthy wall-clock time.

Run the tests from a source checkout with Go dependencies cached.

```sh
python3 -B -m unittest -v research/test_genesis.py
```
