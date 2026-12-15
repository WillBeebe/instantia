# Replay protocol v1

A claim says that a particular candidate satisfies a rule on an ordered set of examples. The operator chooses the runner locally. A proof carries data. It cannot supply a command, executable path or permission to start work.

## From claim to regression

1. **Owner.** Inspect the rule, candidate source digest, input and expected-output pairs, and the three public keys. Sign this plan with a fresh random 32-byte nonce. Retain the SHA-256 of the complete canonical signed claim through an independent channel.
2. **Challenger.** Check that digest, owner signature and local plan. Run every case in order and sign the actual outputs. For the exploration adapter the local verifier first regenerates the finite plan from its versioned seed. The planner has looked at the example candidate. This is an adaptive search, not a blind evaluation.
3. **Reviewer.** Check the first signature, select the trusted local runner and sign a second observation linked to the complete first observation. The reviewer can see the first result. An independent operator must control this key to establish operational independence.
4. **Consumer.** Verify all three signatures, ordering, pins and runner plan. Recompute the suite locally. Disagreement anywhere makes the whole comparison inconclusive. Missing or malformed signed records are invalid. A signed unavailable run is inconclusive. An execution error aborts verification.
5. **Maintainer.** Save the canonical evidence bytes and retain the original pin. Retest the original failures with `regress`. Sign a fresh claim for a new candidate. Preserve the original evidence and any dissent separately.

The comparison uses exact UTF-8 string equality. Empty inputs and empty outputs are allowed. A plan needs a nonempty rule and 1–64 unique inputs. Each input, expected output, observed output and rule is limited to 512 bytes. The canonical document limit is 1 MiB. The smallest failure is the shortest tested failing input in bytes, with ties broken by bytewise order. It carries no claim of global minimality.

## Wire format

The normative field order and JSON tags are the exported Go [wire structs](../instantia.go). Encode with compact Go `encoding/json.Marshal`, including its normal string escaping. Keys and signatures use standard base64 inside JSON. Digests and the nonce are 64 lowercase hex digits. Decoding round-trips the canonical document, rejecting duplicate fields, case aliases, alternate representations and trailing documents. Surrounding JSON whitespace is permitted for behavior replay. A handoff binds the exact delivered bytes, including any framing whitespace.

| Signed object | Ed25519 message |
| --- | --- |
| Owner claim | ASCII `instantia/v1/claim`, one zero byte, then the canonical terms |
| First observation | ASCII `instantia/v1/run`, one zero byte, then the canonical run with empty predecessor |
| Review observation | Same run prefix. The predecessor is SHA-256 of the canonical signed first observation. |

Both observations name the signed claim digest. An available run returns exactly one string per input. An unavailable run has `available=false` and `actual=null`. Distinct public keys are mandatory. Offline verification cannot identify a common administrator, detect a newer claim or prove the runner was honest. Independently maintained pins, the local implementation and the rule remain part of the trust boundary.

For the calendar adapter the candidate digest covers the embedded Go source after changing the package declaration to `package main`. The built-in formatter calls the same source function. The digest identifies source, not a particular machine binary. The optional build comparison records its own recipe and artifact hashes.

## Use separate signing keys

The script below is a local walkthrough. For separate operators, perform each key generation and signing step on the corresponding machine. Share only approved public keys and the required records. Confirm the keys and expected claim digest separately. Private key files are unencrypted hexadecimal Ed25519 seeds. Use a private directory outside any checkout.

```sh
set -eu
umask 077
d=$(mktemp -d)
cli=./bin/instantia
public_key() { python3 -c 'import json,sys; print(json.load(sys.stdin)["result"]["public_key"])'; }
"$cli" keygen -key "$d/owner.key"
a=$("$cli" keygen -key "$d/challenger.key" | public_key)
b=$("$cli" keygen -key "$d/reviewer.key" | public_key)
"$cli" open -revision before -key "$d/owner.key" -challenger "$a" -reviewer "$b" \
  -out "$d/claim.json" > "$d/owner-receipt.json"
pin=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["result"]["claim_sha256"])' < "$d/owner-receipt.json")
"$cli" challenge -pin "$pin" -claim "$d/claim.json" -key "$d/challenger.key" -out "$d/challenge.json"
"$cli" replay -pin "$pin" -challenge "$d/challenge.json" -key "$d/reviewer.key" -out "$d/evidence.json"
"$cli" verify -pin "$pin" -proof "$d/evidence.json"
"$cli" regress -pin "$pin" -proof "$d/evidence.json" -revision after
```

Add `-seed '2024-03-01T12:30:00+01:00'` to `open` for generated cases. Use a numeric offset. The explorer varies the local date and offset, probes midnight boundaries, and attempts up to four reductions. The fixed suite remains available without a seed. A new exploration can produce a different set of cases after a fix. Use the retained failure record to ensure every previous failure is explicitly retested.

## Evidence delivery

The [settlement adapter](../settlement/README.md) creates a distinct task to deliver evidence. The result can be accepted even when the original behavior was refuted. The [transport adapter](../transport/README.md) verifies the supplied pins and handoff locally before preparing Comlink MCP parameters.

```sh
bin/instantia prepare -pins "$out/run/pins.json" -delivery "$out/run/delivery.json" \
  -proof "$out/run/evidence.json" -call "$approved_call_id" -out "$out/request.json"
```

This creates a request file only. Use an existing, locally approved call. Never treat a transport acknowledgement as a verified replay. The evidence transfer, operator consent and acceptance of the behavioral claim are separate decisions. The CLI issues synthetic delivery receipts only in the drill. The Go settlement adapter supports other approved records.
