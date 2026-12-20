#!/usr/bin/env bash
# Verify the synthetic dashboard inputs with an operator-supplied dag-ctl (zero Python).
set -eu -o pipefail
if [ "$#" -ne 2 ]; then
    echo 'usage: ./scripts/check-nectere.sh /path/to/dag-ctl DRILL_DIRECTORY' >&2
    exit 1
fi
if [ -x ./bin/instantia-research ]; then
    research_cmd=(./bin/instantia-research)
else
    research_cmd=(go run -mod=readonly ./cmd/instantia-research)
fi
"$1" validate examples/nectere/gate.yaml >/dev/null
"$1" aggregate --input "$2/study.json" | "${research_cmd[@]}" check-nectere aggregate
"$1" recheck --graph "$2/vestigium.json" --bindings examples/nectere/preview.json --plan | "${research_cmd[@]}" check-nectere recheck
