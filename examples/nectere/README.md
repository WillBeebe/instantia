# Gate a Nectere pipeline with Instantia

For native swarm tasks, follow [Nectere’s signed behavioral check](https://github.com/WillBeebe/nectere/blob/v1.11.0/docs/COOPERATION_CLI.md#require-a-behavioral-check). Pin the approved claim in `counterexample_sha256` and submit only the canonical evidence. Nectere derives the verdict at submission and rechecks it at acceptance. This method covers the built-in calendar suites.

## Use a Linux task lease

The single node in [gate.yaml](gate.yaml) runs the Instantia verifier under a Linux task lease. The operator fixes the claim pin, executable, evidence path and resource limits in a profile outside the workspace. A DAG can select the profile and cannot supply arguments. The coordinator is disabled and the workspace is read-only.

## Check compatibility locally

From the Instantia root, with a public [Nectere](https://github.com/WillBeebe/nectere) checkout beside it, run

```sh
go test ./examples/nectere
./examples/nectere/check-upstream.sh ../nectere
```

The second command extracts the DAG parser and worker profile loader from the local `origin/main` revision into a temporary module and calls both on the example. It checks that a different workspace is rejected. It leaves the checkout untouched. To repeat the check against a specific commit, supply its hash as the second argument. These checks work without a Linux runner. They do not start the sandbox.

## Run on Linux

Use a non-root runner on a [host provisioned for lease workers](https://github.com/WillBeebe/nectere#security--network-boundary). Install a trusted build of the Instantia CLI at `/usr/bin/instantia` on the runner host. Nectere mounts `/usr/bin` into its sandbox. Anyone with permission to submit DAGs to this runner can invoke the profile.

Retain the approved claim SHA-256 independently before receiving the evidence. Use that value for `pin`. Never copy it from the proof under review. Set `proof` to the path of the received canonical evidence JSON. The following commands create a fresh dedicated workspace and a separate operator profile on the same host. Run them from the Instantia root as the runner user.

```sh
: "${pin:?set the approved claim pin}" "${proof:?set the evidence file path}"
base=$(mktemp -d "$HOME/instantia-gate.XXXXXXXX")
workspace="$base/workspace"
profiles="$base/profiles.json"
mkdir "$workspace"
go run ./examples/nectere -workspace "$workspace" -pin "$pin" -out "$profiles"
install -m 0600 "$proof" "$workspace/evidence.json"
export NECTERE_WORKER_PROFILES="$profiles"
```

Start a dedicated `dag-runner` with that environment. Setting the variable in the `dag-ctl` shell alone has no effect on a running sidecar. Leave the files unchanged during the run. The generator refuses to overwrite a profile, so each new approved claim needs a fresh profile path.

```sh
dag-ctl validate ./examples/nectere/gate.yaml
dag-ctl run ./examples/nectere/gate.yaml --workspace "$workspace" --wait --json
```

The worker executes `/usr/bin/instantia gate -proof /workspace/evidence.json -pin <approved-claim-sha256>` directly. It has one CPU, 256 MiB and 30 seconds.

| Instantia exit | Meaning | Nectere node |
| --- | --- | --- |
| 0 | No counterexample in the pinned suite | Succeeds |
| 2 | Confirmed counterexample or inconclusive evidence | Fails |
| 1 | Invalid evidence, pin mismatch or command error | Fails |

`dag-ctl run --wait` returns 1 for failed or cancelled runs. To inspect the original verdict and exit code, run the trusted CLI directly against the same files.

```sh
/usr/bin/instantia gate -proof "$workspace/evidence.json" -pin "$pin"
```

## Verify measurements and preview rechecks

With a built `dag-ctl` and the unmodified output of an Instantia drill, run the following from the Instantia repository root.

```sh
./scripts/check-nectere.sh /path/to/dag-ctl "$out/run"
```

The script uses `validate`, `aggregate` and `recheck --plan`. The two signed cohorts cover three and five cases. Nectere verifies the exact fraction of failures is 1/2. The stale claims must be `failure-rate` and then `release`. The unrelated study stays fresh. Plan before the graph's 24-hour expiry. The [preview bindings](preview.json) contain example pipeline IDs for offline planning only. To run actual checks, supply your own trusted pipelines, nodes and execution permissions.

The fixture includes the lab keyring with the data for a local exercise. For independent studies, approve the study definition, thresholds and lab keys before accepting any measurements.
