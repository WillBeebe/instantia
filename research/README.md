# Local source adapters

Start with the [private replay guide](PILOT.md). For a fresh synthetic repository, run [signed genesis](GENESIS.md). The [one-replay study](SELECTION.md) needs no private history.

`research.IterTurns(source, root)` reads only a caller-selected file or directory and returns `Turn` records in memory. Each record has `Source`, `Role`, `Timestamp` (the export value as a string pointer, or `nil`), `Text`, `Conversation` and `Turn`. Uses Go 1.26+ and compiled Fari 4 visibility rules (`research/internal/policy/policy.fari`). Compressed Codex `.jsonl.zst` archives use `zstd` in `PATH`.

| Source | Approved input |
| --- | --- |
| `codex` | Active or archived session directory containing rollout JSONL files, including Zstandard archives. Reads display messages and skips subagent sessions, mirrored events and context wrappers. |
| `cursor` | Projects or agent-transcripts directory containing JSONL transcripts. |
| `cursor_markdown` | Resident Markdown exports with User and Assistant headings. Skips macOS cloud placeholders, fenced headings and recognized tool sections. Role boundaries are heuristic and timestamps are unavailable. |
| `antigravity` | Brain directory containing primary plaintext JSONL transcripts, or a selected readable JSON/JSONL export. Reads completed user requests and displayed model content. Excludes appended context, internal fields, full mirrors and nested logs. |
| `antigravity_artifacts` | Optional Markdown artifact metadata summaries. Keep these separate from direct messages. |
| `chatgpt` | Extracted conversations JSON file or directory. Follows only the selected branch, including archived conversations. |

Each text block retains its original contents after removing export framing. One message may yield multiple blocks. Treat all text and locators as private, untrusted data. HMAC the source, conversation and turn locally before retaining identifiers. The caller handles consent, deduplication and review of any derived output. These adapters make no network requests, open no conversation databases and persist no data. Avoid cloud-backed folders unless offline access is assured.

Run synthetic tests from the repository root with `go test -race -count=1 ./research -run TestSources`.
