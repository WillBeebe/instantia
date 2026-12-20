#!/usr/bin/env bash
# Three fresh keys on one host. No network, no Python, and no saved keys.
set -euo pipefail
umask 077
cli=${1:-./bin/instantia}
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT

if [ -x ./bin/instantia-research ]; then
  research_cmd=(./bin/instantia-research)
else
  go build -mod=readonly -o "$d/instantia-research" ./cmd/instantia-research
  research_cmd=("$d/instantia-research")
fi

field() {
  "${research_cmd[@]}" field "result.$1"
}

"$cli" keygen -key "$d/owner.key" >/dev/null
worker=$("$cli" keygen -key "$d/challenger.key" | field public_key)
reviewer=$("$cli" keygen -key "$d/reviewer.key" | field public_key)
pin=$("$cli" open -key "$d/owner.key" -challenger "$worker" -reviewer "$reviewer" \
  -revision before -seed '2024-03-01T12:30:00+01:00' -out "$d/claim" | field claim_sha256)
"$cli" challenge -claim "$d/claim" -pin "$pin" -key "$d/challenger.key" -out "$d/challenge" >/dev/null
"$cli" replay -challenge "$d/challenge" -pin "$pin" -key "$d/reviewer.key" -out "$d/evidence" >/dev/null
"$cli" verify -proof "$d/evidence" -pin "$pin"
status=0
"$cli" gate -proof "$d/evidence" -pin "$pin" >/dev/null || status=$?
test "$status" -eq 2
"$cli" regress -proof "$d/evidence" -pin "$pin" -revision after
