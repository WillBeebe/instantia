# Which input should get the first replay?

With eight timestamps and one attempt, can a learned policy pick an input that exposes a formatter’s date error? On 2,048 synthetic held-out groups, **MLX found a failure in 1,832 first attempts (89.45%)**. The known date-arithmetic rule reached exactly the same count. A simple rule using the sign of the offset found 1,609. There were 216 groups without any failing input.

This experiment measures prioritization. The official Instantia suite still runs in full. No model output supplies a claim, observation, verdict or acceptance decision.

## Measured results

Each group contributes one attempt, including groups with no possible hit. A hit means the selected output differs from the calendar date written in the input.

| Policy | First-attempt hits on original | Hit rate | Hits on correction |
| --- | ---: | ---: | ---: |
| Uniform choice, exact expectation | 502.125 | 24.52% | 0 |
| Closest to either local midnight | 901 | 43.99% | 0 |
| Closest to midnight in the offset direction | 1,609 | 78.56% | 0 |
| MLX, highest predicted failure score | 1,832 | 89.45% | 0 |
| Known UTC date arithmetic | 1,832 | 89.45% | 0 |

The compiled [original](../calendar/before/date.go) failed 4,017 of 16,384 held-out cases. Uniform random choice therefore has expected success probability 4,017 / 16,384, with no Monte Carlo sampling. The [correction](../calendar/after/date.go) passed every held-out case. Relative to the directional rule, MLX found 223 additional failures and missed none of that rule’s hits. This gain of 10.89 percentage points applies to this generator and this specific bug.

Where the defect is already understood, the arithmetic rule is simpler and matched the best possible result. The experiment shows that a small model could learn a useful ordering from outcomes on other dates and offsets. It supplies no evidence about unfamiliar defects, natural timestamp frequencies or production workloads.

## Protocol

1. The [Go generator](../cmd/instantia-samples/main.go) draws eight unique timestamps per local date. It samples the local second and offset sign uniformly and independently, with 12 equally likely offset magnitudes per split. It never filters by outcome.
2. Training uses 2,048 successive dates starting January 1, 2000, with absolute offsets of 1 to 12 hours in one-hour steps. Evaluation starts January 1, 2030, with absolute offsets of 30 minutes to 11 hours 30 minutes in one-hour steps. Dates, offset magnitudes and exact cases are disjoint. The PCG seeds are (43, 119) and (97, 119).
3. Training labels come directly from the compiled original formatter and the expected local date prefix. There are 4,410 failures among 16,384 training examples. The generator also checks the correction. It returns only timestamp strings for the held-out groups.
4. The [pure-Go selector](selection.go) (with Fari 4 bounds policies) sees two numeric features per timestamp, the local second divided by 43,200 minus one, and signed offset seconds divided by 43,200. It sees no date, expected output, formatter output, date-boundary calculation or held-out label. A 65-parameter classifier uses one 16-unit tanh layer and a single logit. Training uses seed 117, binary cross-entropy and 256 full-batch Adam steps at learning rate 0.04. The highest logit gets the replay.
5. A separate Go scoring process accepts exactly one index per group, regenerates the held-out inputs and fixes each baseline choice before observing the answers. It then runs both compiled formatters on every input for retrospective scoring. These extra evaluations measure what other policies could have found. No policy gets a second pick or sees this feedback during training.

For local second `s` and signed offset `o` in seconds, the first heuristic minimizes `min(s, 86400 - s)`. The directional heuristic minimizes `s` for positive offsets and `86400 - s` for negative offsets, ignoring magnitude. The oracle knows the original implementation converts to UTC. It chooses the first input with `s - o` outside the interval [0, 86400), defaulting to the first input. Ties go to the first index.

## Reproduce

Run from the repository or extracted release root with Go 1.26+ (zero Python or external ML frameworks). Release archives use the bundled `bin/instantia-samples` and `bin/instantia-research` executables directly. The experiment uses synthetic data only, disables Go dependency downloads and writes no dataset or model.

```sh
go run -mod=readonly ./cmd/instantia-research selection
go test -race -count=1 -v ./research -run TestSelection
```

The Go tests independently compute expected date changes with UTC conversion, check the handwritten policies, verify split separation, run the full pure-Go neural experiment unconditionally, and reject invalid selection counts, weights, or indices.

## Save and reuse the synthetic selector

```sh
go run -mod=readonly ./cmd/instantia-research selection --save calendar-weights.json
printf '%s\n' '["2030-01-01T12:00:00Z","2030-01-01T00:01:00+08:00"]' |
  go run -mod=readonly ./cmd/instantia-research selection --rank calendar-weights.json
```

`--save` trains on the same synthetic examples and prints the usual experimental report. It exclusively creates a new owner-only file (mode `0600`) with a versioned JSON schema and 65 numeric weights. The loader uses a fixed network architecture. It rejects symlinks, extra fields, duplicate fields, invalid weights and files over 16 KiB.

`--rank` reads one UTF-8 JSON array on standard input, limited to 16 KiB and 1–64 timestamps (checked via Fari 4 policy). Use an RFC 3339 date and time with seconds, an optional fraction of up to nine digits, and either `Z` or a numeric offset. Scores use whole seconds. The example returns `{"index": 1}`, recommending the second input. Indexing starts at zero. Ranking runs locally in pure Go, requires no generator and prints only the selected index. It neither runs the formatter nor records the supplied inputs. Always run the full approved suite for acceptance.
