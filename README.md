<p align="center">
  <img src="assets/logo.svg" width="72" height="72" alt="Instantia" />
</p>

<h1 align="center">Instantia</h1>

<p align="center">
  <em>in·stan·ti·a</em> (Lat. “objection”) — <strong>“It always preserves the local date.” — Objection.</strong><br />
  Counterexample discovery, independent replay, and regression gates.
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/stack-dark.svg" />
    <source media="(prefers-color-scheme: light)" srcset="assets/stack-light.svg" />
    <img src="assets/stack-light.svg" width="840" height="176" alt="Instantia light header plate: The red correction — cream calendar proof sheet slashed by vivid red FEB 29 correction" />
  </picture>
</p>

<p align="center">
  <a href="site/agents.md">Agent Brief</a> ·
  <a href="docs/PLAN.md">Implementation Plan</a> ·
  <a href="docs/PROTOCOL.md">Replay Protocol</a> ·
  <a href="examples/nectere/README.md">Nectere Gate</a> ·
  <a href="https://github.com/WillBeebe/catena/blob/main/ROADMAP.md">Ecosystem Roadmap</a> ·
  <a href="https://catena.fyi/instantia/">Experiment · Catena collection</a>
</p>

<p align="center">
  <a href="https://catena.fyi/">Catena 1.0</a> ·
  <a href="https://comlink.fyi/">Comlink</a> ·
  <a href="https://nexum.fyi/">Nexum</a> ·
  <a href="https://fari.fyi/">Fari</a> ·
  <a href="https://nectere.fyi/">Nectere</a> ·
  <a href="https://catena.fyi/cogitamus/">Cogitamus</a> ·
  <a href="https://catena.fyi/atlas.html">Atlas</a> ·
  <a href="https://catena.fyi/engineering.html">Engineering</a>
</p>

> Even at 00:30 on March 1, 2024, one hour ahead of UTC? February 29, says the program.
>
> Instantia looks for the input that breaks a claim. A second operator replays the failure. Keep that input as a regression test, and the next version has to answer the same question.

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

Run the [three-role rehearsal](scripts/rehearse.sh) (pure Go + Fari, zero Python) to create disposable keys, sign the generated suite, replay it in separate CLI invocations, block the first revision and retest all 16 failures against the correction.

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

The optional `-build` flag uses the local `forma` package to compile the approved source twice with separate caches for Linux/amd64. Speculum (`speculum/witness`) compares the signed artifacts. Without the flag, the fast drill compares two copies of the source. The local verifier runs the installed Go functions from the same source, never a downloaded executable. The [Linux CI check](reproduction/README.md#compare-the-linux-binary-with-the-signed-replay) also executes a local build after checking its digest against the reproduced binary. All signers and both simulated labs in this exercise share one machine and operator.

| Question | Integration you can exercise |
| --- | --- |
| Who could review the claim, under what terms and with what resources? | [Forum, Pactum and Fabrica](admission/README.md) rehearse discovery, agreement and reservation. All are advisory in this exercise. |
| Do the artifacts match and can delivery recover? | [Speculum (`tessera` + `witness`), local Forma, Portus and Casus](reproduction/README.md) check roles, artifact equality, disagreement, interruption, duplicate delivery and replay. |
| Can another reviewer check the evidence receipt? | [Nexum and Fides](settlement/README.md) verify the signed delivery and disclosed history. [Comlink](transport/README.md) carries the handoff format. Portus separately resumes the proof transfer. |
| How many cases failed and what needs another check? | [Concordia and Vestigium](lab/study.go) combine signed counts and identify stale conclusions. [Nectere](examples/nectere/README.md) can check the study, preview the queue or gate a Linux pipeline. [Legatus](lab/drill.go) renders six reports offline. |

## Require replay in Nectere

[Nectere v1.11.0](https://github.com/WillBeebe/nectere/blob/v1.11.0/docs/COOPERATION_CLI.md#require-a-behavioral-check) accepts `counterexample_sha256` on a task or batch entry. Pin the approved claim before assignment. Nectere checks the signed evidence and reruns the built-in calendar cases at submission and acceptance. A finding can earn credit for delivery while blocking the candidate. Only `no_counterexample_in_suite` satisfies this approval method. A separate [lease example](examples/nectere/README.md) runs the CLI on Linux.

## Trace a decision

[Download a release](https://github.com/WillBeebe/instantia/releases) or build the observer with `go build -o bin/instantia-history ./cmd/instantia-history`.

- **What was observed?** [Sign a historical import](history/README.md) and verify its root with Nectere. Preserve Git parents and explicit proposal, objection and decision links. A new observer signature cannot establish an earlier author’s intent.
- **What changed?** [Start from an empty repository](research/GENESIS.md). Make two SSH-signed commits and replay the objections, decisions and changes from genesis. The example creates its own keys and stays local.
- **When would a second look help?** [Run an offline pilot](research/PILOT.md) over selected exports with encrypted decision tokens, an interactive local matrix and a tiny pure-Go reply model backed by Fari 4 policies. Its predictions have no authority over tasks. The [one-replay study](research/SELECTION.md) separately scores test selection against actual formatter failures.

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

## Website

The static site for Instantia lives in [site/](site/) and has no dependencies. Check it with `go run ./cmd/instantia-site --check`, or run `go run ./cmd/instantia-site` and serve `site/dist`. For a standalone Vercel build, set the root directory to `site`. The Catena route opens the collection entry instead.
