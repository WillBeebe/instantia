# Signed copies and interrupted delivery

`reproduction.Run(claimSHA256, candidate)` exercises two signing roles on one machine. Both roles receive a copy of the same bytes. A `reproduced` verdict means the two signed artifacts match. The drill cannot establish independent builds, independent ownership or correct program behavior. It never executes the candidate.

Run the exercise on Linux or macOS with `go test -race ./reproduction`. Portus needs a temporary filesystem that supports file locks and hard links. The candidate must contain at least two bytes so that a partial delivery can resume.

1. `speculum/tessera` pairs two ephemeral identities. `speculum/witness` binds the candidate SHA-256 as the source and the approved claim SHA-256 as the recipe for this copy. Changing either digest invalidates the request. The exported `Open` adapter accepts separately retained fingerprints for a caller's own request.
2. Speculum (`speculum` and `speculum/witness`) distinguishes a missing reply from a signed one-byte disagreement on a separate request. Replaying a valid reply across requests fails.
3. Portus rejects corrupted bytes, stops halfway through the approved transfer, resumes with a fresh reader and refuses a duplicate. Speculum compares the delivered file with the owner's copy.
4. Casus checks these observations. Its exit fields follow the Portus CLI convention, derived from the library's actual errors. The JSON report contains digests and outcomes. Verifying a real exchange separately requires the original signed evidence, trusted pins and artifacts.

## Compile the candidate twice

`reproduction.Build(ctx, claimSHA256, source)` plans one approved Go source with Forma, then builds it twice with separate temporary directories and cold caches. It pins the source hash and a combined recipe commitment, `nex.Hash([3]string{"instantia/forma/v1", claimSHA256, recipeSHA256})`. The report includes both the source and compiled artifact digests. Both builds use the same host and toolchain. The CLI accepts only the embedded example for this path.

```sh
go run ./cmd/instantia drill -build -out "$(mktemp -d)/drill"
```

Behavioral replay runs the installed formatter. The separate Forma builds target Linux/amd64. A future pilot needs two operators to run their independently approved binaries and compare the observed outputs with the local replay.

## Compare the Linux binary with the signed replay

On Linux/amd64, the opt-in [compiled fixture check](../lab/binary_test.go) repeats the approved build from the embedded source. Before executing that local build it compares its digest with the artifact that Speculum witness compared and Portus delivered in the local drill. It runs the same eight fixed and 38 generated examples against both revisions. On other hosts it checks the build digest and skips execution. The report is a local test input. Authenticating someone else's build requires the original attestations and separate pins.

```sh
out=$(mktemp -d)
go run ./cmd/instantia drill -build -out "$out/run" > "$out/build.json"
INSTANTIA_BUILD_REPORT="$out/build.json" go test -count=1 -v -run '^TestCompiledCalendar$' ./lab
```
