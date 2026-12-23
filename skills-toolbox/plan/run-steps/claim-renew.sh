#!/usr/bin/env bash
# Exit 0: the claim's comment and lease both last at least another hour. 5: the comment is due;
# stdout is the one to post. 3: the claim lapsed or a peer holds the lease; stop. 4: no lease
# service. 2: could not evaluate.
set -euo pipefail
[ "$#" -eq 2 ] && [ "$1" = --claim-receipt ] && [ -n "$2" ] || exit 64
prefix=${2%.claim-receipt.json}
node "$BOSS_PLAN_TOOLBOX/tracker/cli.mjs" read-claim-comments --id "${prefix##*/}" --out-file "$prefix.claim-comments.json" --scope plan >&2 || exit 2
exec node "$BOSS_PLAN_TOOLBOX/plan/plan-claim.mjs" renew --receipt "$2" --comments "$prefix.claim-comments.json"
