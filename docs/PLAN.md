# Instantia implementation plan

**Status · Experimental.** The first milestone is a working single-operator rehearsal. The next decision is whether a second operator can reproduce a useful objection without accepting the first operator’s trust settings. A new major release of Nexum or Comlink is unnecessary for the rehearsal.

## What should improve

A reviewer who finds a wrong result should be able to give the maintainer a small input that triggers it. A second owner should be able to confirm or dispute that finding, keep local control of their machine, and rerun the check after a fix. A future reviewer should be able to recover why the decision changed.

Use the calendar example as a permanent control. Identical binaries can produce the same wrong date. A build mismatch is a different event from a behavioral mismatch, an unavailable reviewer, an inconclusive replay or invalid evidence. Keep these outcomes visible separately.

## 1. Working baseline

| Responsibility | Available now | Evidence and boundary |
| --- | --- | --- |
| State the rule | [Claim, observations and result](../instantia.go) | The owner signs a fresh claim. Two other keys sign ordered runs. Local recomputation is mandatory for a conclusive verdict. One person can control all keys. |
| Find the failure | [Calendar adapter](../calendar/explore.go) | Search at most 41 unique cases. Preserve passing reductions. Keep the shortest failing input tested and every other failure for regression. |
| Find a reviewer | [Forum and Probatio](../admission/eligibility.go) | The synthetic listing and one-question credential are scoped to this claim. No claim of general competence follows. |
| Agree on a budget | [Pactum, Posta and Fabrica](../admission/README.md) | Two approvals, a single-use encrypted invitation and a simulated one-minute reservation. Authorization remains false. This rehearsal is separate from the actual local run. |
| Establish what was built | [Tessera, Forma, Testis and Speculum](../reproduction/README.md) | Two distinct signing keys. Optional cold builds on the same host. Check missing, different and replayed answers independently. |
| Verify delivery | [Nexum and Fides](../settlement/README.md) | Verify the bytes against a signed handoff and account for one disclosed delivery. The worker can earn credit for finding a defect. |
| Move the evidence | [Comlink](../transport/README.md) and [Portus](../lab/delivery.go) | Verify the handoff across temporary stores. Interrupt and resume the evidence transfer separately. The CLI places no calls. |
| Decide what changed | [Concordia and Vestigium](../lab/study.go) | Verify a sample-weighted failure fraction across disjoint synthetic cohorts. A revision marks the affected aggregate and its release decision stale. |
| Exercise recovery | [Casus and Legatus](../lab/drill.go) | Verify observed faults and render six reports offline. Reports summarize the observations. Keep original proofs for decisions. |
| Use the result | [Nectere](../examples/nectere/README.md) | Validate a Linux worker profile and DAG, check the aggregate and preview dependent rechecks. The CLI and the native pinned approval method both replay the calendar suite. |

The baseline uses [a signed receipt for delivery](../settlement/handoff.go). The claim owner, two reviewers, lab signers and delivery roles in the drill are synthetic participants. The drill connects records through the claim digest. It does not assert that an advisory reviewer, a behavioral signer and the delivery worker are the same principal.

## 2. Sequence of work

### M1 · Reproduce with two independent owners

**Lead** · Instantia maintainer and a second operator. **Depends on** · Working baseline.

1. Choose a public synthetic input and freeze the rule, expected outputs, revision, compiler, resource ceiling, retention window and fields that may leave each host. Have each operator review the recipe independently.
2. Keep the owner and challenger on one side and the reviewer on another, with separate administrators. Independently authenticate and retain the role keys, complete claim digest and candidate source digest. Record which roles share an administrator.
3. Run the fixed and generated suites. Each operator builds locally and checks the approved binary’s actual output against the built-in function on each input. This closes the gap between matched build artifacts and the current in-process evaluation.
4. Rehearse a declined review, an unavailable runner and contradictory signed observations. Switch a role key and verify that neither the old claim nor a prior receipt can authorize the replacement.
5. Retest every prior failure on the correction. Publish only an approved synthetic summary with counts, digests, limitations and reproduction instructions.

**Exit test** · Two separately retained records identify the same failure, both binaries reproduce it, a withdrawal or missing observation cannot pass the gate, and the correction passes every saved failing case. Preserve both outcomes without mutating the original receipt.

### M2 · Make recovery work across a real connection

**Lead** · Comlink and Portus maintainers. **Depends on** · M1 and an explicitly approved test call.

- Check the remote handset’s supported handoff schema. Prepare a signed handoff for the current answered call. Retain a local operation ID and its exact payload before sending. Keep evidence transfer separately approved. Posta can carry an opt-in invitation when the reviewer is offline.
- Interrupt after local commit, after exchange acceptance and after receiver persistence. Recover using the same operation identity. Require a verified receiver record before marking the handoff delivered. An unknown state remains pending until reconciled.
- Interrupt Portus at several offsets, restart the receiver, resume only approved bytes and reject corrupted or mismatched files. Use Casus to record whether a duplicate published a second file.
- **Proposed Comlink V5 work** · Expose negotiated handoff capabilities, a stable receipt lookup and an explicit receiver acknowledgement. Preserve the current adapter for compatible v2 handoff envelopes. Never use call transcripts as evidence.

**Exit test** · One complete file and one verified delivery per request across all interruption points. A revoked peer, expired invitation, absent consent or incompatible schema stops dispatch. A reconnect alone never starts a job.

### M3 · Bind the behavioral method to a Nectere task

**Available in [Nectere v1.11.0](https://github.com/WillBeebe/nectere/blob/v1.11.0/docs/COOPERATION_CLI.md#require-a-behavioral-check).** Single and batch creation, the pinned approval method, protected evidence, signed submission and acceptance checks ship for the installed calendar adapter. The live lease tests, separate defect-finding method and appeal protocol remain open.

**Lead** · Nectere and Nexum maintainers. **Depends on** · M1. Start locally in parallel with M2.

- First run the [lease-backed example](../examples/nectere/README.md) on a provisioned Linux runner. Run both revisions, then a changed pin, an unavailable reviewer, a cancelled lease and a timeout. Require read-only inputs and a bounded worker.
- Keep the opt-in `counterexample_sha256` task field and evidence slot alongside the existing reproduction and aggregation methods. Use a distinct method version for any change to acceptance semantics. Keep the current delivery method intact.
- Before assignment, bind the candidate, rule, suite, accepted signing identities, disclosure policy and intended outcome. A task to **find a defect** can succeed on confirmation. A task to **approve a candidate** must block on that very same result.
- At submission and again at acceptance, recompute the verdict with the locally approved runner. Reject direct writes to the evidence slot. Recheck after worker replacement, coordinator restart, cancellation or a plan revision. Preserve previous behavior for ordinary tasks.
- **Proposed Nexum V4 work** · Standardize a signed challenge reference linking the disputed artifact, replay policy, verdict, counterexample and any replacement result. Let an appeal cite the original record while preserving its dissent and finality.

**Exit test** · The same proof passes a delivery task and blocks a release task. Wrong artifact, changed rule, stale generation, partial run, shared role key and replay against a different task all fail. Offline consumers reach the same decision with the original pins.

### M4 · Admit work under a real capacity limit

**Lead** · Fabrica and Nectere operators. **Depends on** · M2 and M3.

- Use Forum to choose eligible, available peers and Probatio to check a current low-stakes qualification. Inspect Fides coverage, dissent and appeals. Missing history stays unknown. Link identities only with explicit, scoped approvals.
- Have Pactum bind toolchain, test limit, time, location, reviewer separation and zero-cost terms. Require fresh approval after a counteroffer. Reject a previously accepted invitation after the terms change.
- Connect Fabrica’s grant to the actual worker lifetime. Two candidates compete for a single slot. Crash after the grant, after process launch and after result persistence. Release once and preserve the original request ID on recovery.

**Exit test** · At most one worker starts per reservation. No work starts with a stale grant or advisory match. The ledger returns to its starting capacity after every terminal outcome. Count a confirmed, reviewed contribution once in Fides, including dissents and appeals.

### M5 · Reuse results without hiding contradictory evidence

**Lead** · Concordia, Vestigium, Casus and Legatus maintainers. **Depends on** · M3.

- Define one metric per cohort and verify sample denominators, policies, distinct lab identities and disjointness assumptions before combining results. Never count replaying the same example twice as two independent samples. One confirmed counterexample can refute a universal claim regardless of the mean.
- Preserve each signed study revision. Update a single site’s record and recheck only the affected conclusions in dependency order. Repeat with an expired input, a withdrawn study and a missing participant.
- Present original finding, independent replay, corrections, unverified observations and appeal outcomes together. Keep raw inputs and keys out of shared dashboards. Casus must exercise conflicting results and interrupted recovery in each release candidate.

**Exit test** · A change to one study invalidates its dependent result and release decision while an unrelated study stays current. An expired approval cannot become current by refreshing a dashboard. Counts and statistics can disclose information. Sensitive datasets remain outside this pilot.

### M6 · Test generality before promotion

**Lead** · Instantia maintainers. **Depends on** · M1–M5.

Add a second locally implemented adapter for stable ordering of records with equal sort keys. Generate bounded permutations, shrink a failure by removing records and compare against an independently specified ordering. Run both adapters from the same verifier and handoff format. Introduce a new version only when an existing verifier cannot safely interpret the rule or proof.

**Promotion decision** · Keep Instantia experimental until two independent operators can reproduce both domains, show a decision the evidence changed and publish a repeatable failure-and-recovery drill. Record how often a finding reproduced, how often a result remained inconclusive, time to first confirmed failure, probes and CPU time per finding, duplicate dispatches and unrelated rechecks. Require zero false approvals in the negative suite, duplicate dispatches and unrelated invalidations.

## 3. Decision evidence and research

The [observer](../history/README.md) signs an import at observation time. A [fresh repository](../research/GENESIS.md) can also sign every change as it happens. Keep these two claims distinct. The [encrypted pilot](../research/PILOT.md) tests forecasting on weak labels. The [budgeted replay](../research/SELECTION.md) tests a narrower decision with an observable answer. Neither may change an approval rule.

For a prospective study, register a decision before a change, record the offered alternative and measure the outcome with the same replay on both branches. Have a second reviewer label a new batch without seeing predictions. Hold out whole projects and a later time window. Measure wrong approvals, unnecessary interruptions, time to a useful finding and disagreement with the reviewer. Compare with a simple rule under the same cost limit. Expand compute only after a repeatable gain on unseen decisions.

## 4. Release and rollback

Each milestone needs a reviewed change, offline fixtures and an operator guide. Put new dispatch or automatic blocking behind explicit configuration. If an adapter cannot reproduce a pinned result, disable that adapter, retain the original evidence and route the decision to a human reviewer. Never reinterpret a historical receipt under a newer rule. Retain the previous reader for every issued version.

The [local exercise](../README.md#run-the-cooperation-drill) is the first reproducible checkpoint. Public evidence should contain only approved synthetic data. Keep each operator’s actual keys, logs, private cases and workspace paths outside the repository.
