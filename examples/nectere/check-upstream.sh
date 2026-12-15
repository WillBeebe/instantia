#!/usr/bin/env bash
# Exercise the public Nectere parser and profile loader without touching the checkout.
set -euo pipefail
checkout=${1:?usage: check-upstream.sh /path/to/nectere [revision]}
revision=$(git -C "$checkout" rev-parse --verify "${2:-origin/main}^{commit}")
example=$(cd "$(dirname "$0")" && pwd -P)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
scratch=$(cd "$scratch" && pwd -P)
mkdir "$scratch/nectere" "$scratch/workspace"
git -C "$checkout" archive "$revision" go.mod go.sum internal/schema internal/leaseworker |
  tar -xf - -C "$scratch/nectere"
mkdir "$scratch/nectere/contract"
cp "$example/testdata/contract_test.go" "$scratch/nectere/contract/"
export GOWORK=off
export TEST_WORKSPACE="$scratch/workspace"
export TEST_PIPELINE="$example/gate.yaml"
export TEST_PIN=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
export NECTERE_WORKER_PROFILES="$scratch/profiles.json"
cd "$example"
go run -mod=readonly . -workspace "$TEST_WORKSPACE" -pin "$TEST_PIN" -out "$NECTERE_WORKER_PROFILES"
cd "$scratch/nectere"
printf 'Testing against Nectere %s\n' "$revision"
go test -mod=readonly -count=1 ./contract
