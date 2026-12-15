# Which decisions deserve a second look?

The historical pilot tests a narrow question. Given the conversation **before** someone replies, can a small model anticipate an explicit challenge or request for evidence, among replies that look like those or an approval? A reviewer can disagree for good reasons. Agreement alone cannot establish that a change worked.

If you want to try the graph without importing personal data, start with [two signed Git changes](GENESIS.md). The [calendar experiment](SELECTION.md) trains a separate model on synthetic data with an executable correctness test.

## Private workspace

Use a private, local, unsynced directory outside Git. Choose exports you have permission to process. Keep the keys separate from the run when archiving it. Run the following from the repository or extracted release. The example uses a fresh directory and Python 3.13 on Apple silicon or x86-64 Linux. Installing dependencies may contact package registries. Once installed, the pilot, training, verification and viewer run offline. The [observer](../history/README.md) is included in binary releases.

```sh
set -eu
umask 077
base=$(mktemp -d)
echo "$base"
python3.13 -m venv "$base/venv"
py="$base/venv/bin/python"
"$py" -m pip install -r research/requirements.txt
observer="$PWD/bin/instantia-history"
if [ -f go.mod ]; then
  go build -mod=readonly -o bin/instantia-history ./cmd/instantia-history
fi
run="$base/ledger"
key="$base/stream.key"
```

Choose what to import. Replace each example path with a local export or checkout. Omit unused arguments. The pilot reads no implicit home directories. Keep encrypted archives, HTML and key files out of Git, build contexts and shared folders.

```sh
"$py" -B -m research.pilot --out "$run" --key "$key" \
  --source chatgpt=/path/to/conversations.json \
  --source codex=/path/to/rollouts \
  --source cursor_markdown=/path/to/resident/exports \
  --source antigravity=/path/to/brain \
  --repo Nectere=/path/to/nectere --repo Nexum=/path/to/nexum
```

See [source formats](README.md). Repeat an option for a second export, including backups. `--exclude-file` accepts one literal per line, matched case-insensitively in selected blocks. A match clears the context window. This filter cannot provide a guarantee of complete redaction. Do not process material that must be excluded. The matrix accepts the aliases Nectere, Nexum, Comlink and Instantia. The importer can separately index other repositories. The default ref is the locally cached `origin/main`. Use `--ref HEAD` for a local-only repository. Dirty files are excluded. Use complete clones without replacement objects.

## Sign and inspect

```sh
"$observer" keygen -key "$base/observer.key"
"$observer" append -key "$base/observer.key" -state "$run/state" \
  -in "$run/observer.ndjson" -out "$run/export" > "$run/receipt.json"
root=$("$py" -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$run/receipt.json")
"$observer" verify -state "$run/state" -root "$root" -in "$run/observer.ndjson"
"$py" -B -m research.matrix --run "$run" --key "$key"
```

Retain the root and observer identity independently. Open `matrix.html` locally. The viewer checks the episode commitments against the local rows. For a second verifier, compare the root returned by `nectere-decisions -pins "$run/export/pins.json" < "$run/export/nodes.json"` against your retained copy. Changing a local receipt together with its report cannot replace an independent pin.

- Commits preserve parent order, committer time and a digest of the raw commit object. A signature header count is only a count. Import does not verify those historical signatures.
- A proposal represents the last displayed assistant block before a reply. A matching reply creates a second record. A probe and a challenge both use the graph's objection type. The encrypted episode retains the finer category. Approval records use the decision type. These are hypotheses requiring human review.
- A commit link means a unique object-ID prefix of seven or more hex digits occurred in either block. It does not establish a causal relationship. Other links reflect Git ancestry, adjacent turns or import order. Missing dates use import time in the observer records and remain undated in the viewer.
- A fresh observer signs what was imported now. The historical graph can be incomplete. Nothing here re-signs an old commit or attributes a motive to its author.

## Train and replay the decision

Use enough distinct groups for both classes in all three partitions. If there are too few, keep the graph and skip training. Training refuses to overwrite an existing model.

```sh
"$py" -B -m research.train --run "$run" --key "$key"
"$py" -B -m research.train --run "$run" --key "$key" \
  --predict '[["short","ask","risk"]]'
"$py" -B -m research.matrix --run "$run" --key "$key"
"$py" -B -m research.audit --run "$run" --key "$key" --observer "$observer" \
  --root "$root" --out "$base/decision"
```

The classifier reads a fixed vocabulary of structural tokens such as `ask`, `risk`, `evidence` and `revision`. At most five turns contribute. The current assistant block, earlier user replies and earlier assistant blocks have separate feature groups. Past reply categories are visible. The reply being predicted, later code, author, source, time, IDs and commit mentions are excluded from features. Exact duplicate pairs collapse, and linked conversations or repeated proposals stay together across the approximately 60/20/20 stratified split. This does not eliminate semantic near-duplicates.

The target is conditional on a reply matching an English heuristic. Unlabeled replies never become automatic approvals. The small MLX network has four hidden units. Both that network and a linear model choose training duration on validation Brier loss. The third predictor always reports the training prevalence. Lower Brier scores mean smaller probability errors. The report includes ranking metrics and a paired, group-resampled 95% interval against the baseline selected on validation. Small group counts make the interval unstable. Predictions do not diagnose correctness or authorize work.

The audit checks the pinned history, recomputes held-out scores with NumPy and emits a proposal, evaluation and research-only decision. A failure to improve on the constant baseline becomes an explicit objection. This checks predictions and metrics, without attesting that training data was complete or honestly selected. To sign the result while preserving the original snapshot, advance one copy of the state and retain the new root for every subsequent write.

```sh
v="$base/decision"
cp -R "$run/state" "$v/state"
"$observer" append -key "$base/observer.key" -state "$v/state" \
  -root "$root" -in "$v/append.ndjson" -out "$v/export" > "$v/receipt.json"
next=$("$py" -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$v/receipt.json")
"$observer" verify -state "$v/state" -root "$next" -in "$v/all.ndjson"
```

## What stays on disk

The importer retains no transcript text, paths or free-form word features. It converts identifiers and source blocks to keyed HMAC commitments. `episodes.enc`, `model.enc` and `heldout.enc` use separate AES-256-GCM streams. Each file derives a purpose-specific key from a random header and the private key, with one counter per frame and an authenticated end marker. The reader checks the complete stream before releasing any records. Frame lengths remain visible. The signed decision records include digests of the model and input files.

**Metadata is sensitive and unencrypted.** The graph, local observation rows, evaluation report, HTML, keys and counts use private filesystem permissions. Timing, graph structure and Git identifiers can reveal relationships. Keep the entire directory private. Do not share it as a reproducibility bundle. Tests use synthetic data only.

The next useful comparison is prospective. Before a proposed change, record the alternative, a measurable outcome and the cost of an unnecessary interruption. Later, check both alternatives under the same conditions and ask a reviewer who has not seen the prediction to adjudicate. Keep the most recent projects separate for a final test. Scale only if the expected improvement survives that comparison.
