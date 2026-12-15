# A signed observer history

`instantia-history` turns sanitized records into an offline [Nexum decision graph](https://github.com/WillBeebe/nexum/tree/26c1217aab15edd142831c87903b5ed222e65636/decision). One observer signs an ordered import. Each record can also cite Git parents, a proposal, objections and prior decisions. The command reads NDJSON and never edits Git history.

## Try two batches

Run from the Instantia root on macOS or Linux with Go 1.26 or later and Python 3. Keep the unencrypted observer key in a private directory outside every Git checkout. These examples use SHA-256 over the exact UTF-8 strings `proposal example` and `decision example`, with no trailing newline.

```sh
set -eu
umask 077
d=$(mktemp -d)
go build -o "$d/observer" ./cmd/instantia-history
"$d/observer" keygen -key "$d/observer.key"

cat > "$d/first.ndjson" <<'JSON'
{"kind":"proposal","id":"p1","scope":"review","observed_at":"2025-01-01T09:00:00Z","evidence_sha256":"02d9fc843144fd015d39839b4da960b032c64131819e0f7de4aea7e013ac73a1"}
JSON
"$d/observer" append -key "$d/observer.key" -state "$d/state" \
  -in "$d/first.ndjson" -out "$d/v1" > "$d/first.json"
first=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$d/first.json")

cat > "$d/next.ndjson" <<'JSON'
{"kind":"decision","id":"d1","parents":["p1"],"scope":"release","observed_at":"2025-01-02T09:00:00Z","evidence_sha256":"174c48fac902e4af94b262e006bfaa57d9bf26f6a7258582aff1a78f1abcd899"}
JSON
"$d/observer" append -key "$d/observer.key" -state "$d/state" \
  -root "$first" -in "$d/next.ndjson" -out "$d/v2" > "$d/next.json"
next=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["root"])' < "$d/next.json")
cat "$d/first.ndjson" "$d/next.ndjson" | \
  "$d/observer" verify -state "$d/state" -root "$next" -in -
```

Each append prints the root, total nodes and newly added nodes. Retain the latest root independently. Every later write verifies the entire prior graph against that root. A repeat of the same event keeps the original signature. Reusing an ID with changed content fails. Record corrections as new decisions citing the prior IDs.

## Prepare real records

Use one JSON object per line in dependency order. Include only the fields below.

| Field | Meaning |
| --- | --- |
| `kind` | `commit`, `proposal`, `objection` or `decision` |
| `id` | Full lowercase 40- or 64-hex Git object ID for a commit. Give each other record a unique opaque ID across the ledger. |
| `scope` | A local group identifier. Use an opaque code for each related workflow. |
| `observed_at` | RFC3339 source timestamp. For a Git import use the committer timestamp consistently. |
| `evidence_sha256` | Lowercase SHA-256 of the retained evidence bytes. For a Git commit use the raw output of `git cat-file commit <oid>`. |
| `parents` | Optional array of distinct earlier IDs. Preserve Git parent order, including the first parent of merges. Separate histories may have their own roots. |

For a repository, `git rev-list --topo-order --reverse --parents HEAD` lists parents before children. Append newly reachable commits, supplying earlier parent IDs even when those records are already stored. Assign a fresh ID to each new proposal, objection or decision. Keep messages, paths and source evidence outside the import. The observer signs the supplied digests and cannot establish that the evidence exists or that history is complete.

## Verification and limits

Local state records both `observed_at` and the observer’s UTC `signed_at`. The signature attests to the observer’s record at import. It provides no original author signature, trusted time or decision authority. Nexum’s `previous` chain tracks import order. Additional edges represent explicit parents, omitting a duplicate edge to the immediate predecessor. The content commitment preserves the ordered parent list, type, timestamps and evidence digest. IDs and scopes are hashed in the context of the ledger.

`verify` checks the chain from genesis. Add `-in` with the complete deduplicated source in original order to check every binding. The command locks the private state directory and uses an atomic rename. Use a local filesystem with working advisory locks. On export failure, retain the root printed after saving and retry with `export -state DIR -root HEX -out NEW_DIR`.

The two export files contain commitments, signatures and public verification pins. Keep both private. Graph structure and repeated scopes remain visible and predictable values may be guessed. Check the author and root against independently retained values before running [Nectere’s verifier](https://github.com/WillBeebe/nectere/blob/main/docs/decisions.md).

```sh
nectere-decisions -pins "$d/v2/pins.json" < "$d/v2/nodes.json"
```

Each input batch is limited to 64 MiB with lines under 1 MiB. Nexum permits up to 65,536 nodes, 256 additional parents per node and 262,144 edges. State is limited to 128 MiB. The CLI supports one observer per ledger.
