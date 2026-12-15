# Instantia

**Find an input that breaks a claim. Let another operator replay it. Keep the failure as a regression test.**

[Implementation plan](docs/PLAN.md) · [Replay protocol](docs/PROTOCOL.md) · [Nectere gate](examples/nectere/README.md) · [Ecosystem roadmap](https://github.com/WillBeebe/nexum/blob/main/docs/ECOSYSTEM_ROADMAP.md#experiments)

Instantia is an experimental Go library and offline CLI. Two builds can match byte for byte and still give the wrong answer. The example asks a formatter to preserve the calendar date in the supplied time zone.

| Input | Expected | First revision | Correction |
| --- | --- | --- | --- |
| `2024-03-01T00:30:00+01:00` | March 1 | February 29 | March 1 |
| `2024-01-01T00:00:00+00:01` | January 1, 2024 | December 31, 2023 | January 1, 2024 |

The [first formatter](calendar/before/date.go) converts to UTC before reading the date. The [correction](calendar/after/date.go) uses the supplied offset. The first example belongs to the fixed suite. The second emerged from a bounded search starting with a **passing** lunchtime input.

## Try it locally

Use Go 1.26 or later on macOS or Linux. The first build downloads the pinned public Go modules. The compiled demo needs no model, server or network connection.

```sh
git clone https://github.com/WillBeebe/instantia.git
cd instantia
go build -o bin/instantia ./cmd/instantia
bin/instantia demo
bin/instantia explore -revision before -seed '2024-03-01T12:30:00+01:00'
```

The fixed suite finds four failures in eight cases, then zero in the corrected revision. The exploratory search tests date boundaries and attempts smaller inputs. Its maximum is 41 unique probes. The seed above produces 38 cases and 16 failures. A counterexample refutes the stated rule. A successful run covers only the cases tried.

Run the [three-role rehearsal](scripts/rehearse.sh) with Python 3.11+ to create disposable keys, sign the generated suite, replay it in separate CLI invocations, block the first revision and retest all 16 failures against the correction.

```sh
./scripts/rehearse.sh
```

## Run the cooperation drill

```sh
out=$(mktemp -d)
bin/instantia drill -build -out "$out/run" > "$out/result.json"
bin/instantia receipt -proof "$out/run/evidence.json" \
  -pins "$out/run/pins.json" -delivery "$out/run/delivery.json"
printf 'Open %s/run/dashboard.html\n' "$out"
```

Open the local **Legatus dashboard**. The red or amber observations are intentional. A successful drill records the failure, verifies delivery of its evidence and demonstrates which conclusions need another check. The dashboard cannot approve a release.

The optional `-build` flag uses Forma to compile the approved source twice with separate caches for Linux/amd64. Testis and Speculum compare the signed artifacts. Without the flag, the fast drill compares two copies of the source. The local verifier runs the installed Go functions from the same source, never a downloaded executable. The [Linux CI check](reproduction/README.md#compare-the-linux-binary-with-the-signed-replay) also executes a local build after checking its digest against the reproduced binary. All signers and both simulated labs in this exercise share one machine and operator.

| Question | Integration you can exercise |
| --- | --- |
| Who could review the claim, under what terms and with what resources? | [Forum, Probatio, Pactum, Posta and Fabrica](admission/README.md) rehearse discovery, qualification, agreement, encrypted invitation and reservation. All are advisory in this exercise. |
| Do the artifacts match and can delivery recover? | [Tessera, Forma, Speculum, Testis, Portus and Casus](reproduction/README.md) check roles, artifact equality, disagreement, interruption, duplicate delivery and replay. |
| Can another reviewer check the evidence receipt? | [Nexum and Fides](settlement/README.md) verify the signed delivery and disclosed history. [Comlink](transport/README.md) carries the handoff format. Portus separately resumes the proof transfer. |
| How many cases failed and what needs another check? | [Concordia and Vestigium](lab/study.go) combine signed counts and identify stale conclusions. [Nectere](examples/nectere/README.md) can check the study, preview the queue or gate a Linux pipeline. [Legatus](lab/drill.go) renders six reports offline. |

## Use a verdict

| Result | Meaning | `gate` exit |
| --- | --- | --- |
| `confirmed_counterexample` | Both signed runs and local recomputation agree on the failure. | 2 |
| `no_counterexample_in_suite` | All three evaluations matched the expected outputs for this suite. | 0 |
| `inconclusive` | A run was unavailable or the observations disagree. | 2 |
| Invalid input or proof | A document, signature, pin, installed plan or execution check failed. | 1 |

`verify` returns zero for a valid signed record, including a confirmed failure. Use `gate` for the stricter exit policy. `regress` retests the failures from a verified record against a selected local revision. The CLI supports two built-in calendar revisions. To test another domain, supply a trusted local [Go runner](instantia.go) and an independently reviewed set of examples.

**Keep evidence local by default.** It contains the tested inputs, expected and actual outputs, public signing identities and their relationships. Anyone who replaces both a proof and its expected pins can substitute a different exercise. Retain the trusted claim digest independently. Authenticate each participant before signing. The demo directory places everything together for teaching.

## Test

```sh
go mod verify
go vet ./...
go test -race -count=1 ./...
```

[CI](.github/workflows/ci.yml) also exercises pinned Nectere and Comlink sources. The [plan](docs/PLAN.md) lists the remaining independent-operator and live transport checks. Apache 2.0, see [LICENSE](LICENSE).
