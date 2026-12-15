#!/usr/bin/env bash
# Verify the synthetic dashboard inputs with an operator-supplied dag-ctl.
set -eu -o pipefail
if [ "$#" -ne 2 ]; then
    echo 'usage: ./scripts/check-nectere.sh /path/to/dag-ctl DRILL_DIRECTORY' >&2
    exit 1
fi
"$1" validate examples/nectere/gate.yaml >/dev/null
"$1" aggregate --input "$2/study.json" | python3 -c '
import json, sys
r = json.load(sys.stdin)
if r["status"] != "ok" or r["result"]["aggregate"]["weighted_mean_exact_ratio"] != "1/2":
    sys.exit("expected four mismatches in eight examples")
print("Nectere verified both signed cohorts and the failure ratio of 1/2.")
'
"$1" recheck --graph "$2/vestigium.json" --bindings examples/nectere/preview.json --plan | python3 -c '
import json, sys
r = json.load(sys.stdin)
if r["status"] != "ok" or [(i["claim_id"], i["status"]) for i in r["result"]["items"]] != [("failure-rate","planned"), ("release","planned")]:
    sys.exit("unexpected downstream rechecks")
print("Nectere plans to recheck the failure rate, then the release.")
'
