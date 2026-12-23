#!/usr/bin/env bash
# Exit 0: write this child. 3: the epic claim is lost, stop the run. 4: the child moved and is
# recorded failed, go on. 5: post stdout to renew the claim. 2: could not evaluate, write nothing.
set -euo pipefail
scratch=
issue=
child=
unclaimed=0
while [ "$#" -gt 0 ]; do
  if [ "$1" = --unclaimed ]; then unclaimed=1; shift; continue; fi
  [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64
  case "$1" in --run-scratch) scratch=$2 ;; --issue) issue=$2 ;; --child) child=$2 ;; *) exit 64 ;; esac
  shift 2
done
[ -n "$scratch" ] && [ -n "$issue" ] && [ -n "$child" ] || exit 64
prefix="$scratch/$issue"
claim=()
if [ "$unclaimed" = 0 ]; then
  receipt="$prefix.claim-receipt.json"
  comments="$prefix.claim-comments.json"
  liveness="$prefix.claim-liveness.json"
  rc=0
  bash "$BOSS_PLAN_TOOLBOX/plan/run-steps/claim-renew.sh" --claim-receipt "$receipt" || rc=$?
  # 4 is an unavailable lease service; the comment claim checked below still decides.
  case "$rc" in 0|4) ;; 3) echo 'epic claim lapsed or its lease is held by a peer' >&2; exit 3 ;; 5) exit 5 ;; *) exit 2 ;; esac
  node "$BOSS_PLAN_TOOLBOX/session/claim-owner-status.mjs" --comments "$comments" --claim-receipt "$receipt" --out "$liveness" >&2 || exit 2
  claim=(--claim-receipt "$receipt" --comments "$comments" --liveness "$liveness")
fi
node "$BOSS_PLAN_TOOLBOX/tracker/cli.mjs" read-issue --id "$child" --out-file "$scratch/$child.recheck.json" >&2 || exit 2
rc=0
verdict=$(node "$BOSS_PLAN_TOOLBOX/plan/plan-run-guards.mjs" recheck "$scratch/$child.precheck.json" "$scratch/$child.recheck.json" \
  --selected-id "$child" --refuse-needs-human ${claim[@]+"${claim[@]}"}) || rc=$?
printf '%s\n' "$verdict"
case "$rc" in 0) exit 0 ;; 3) ;; *) exit 2 ;; esac
if jq -e '.reasons | any(. == "claim-lost" or . == "claim-missing")' <<<"$verdict" >/dev/null; then exit 3; fi
node "$BOSS_PLAN_TOOLBOX/plan/plan-child-fanout.mjs" record "$prefix.fanout-ledger.json" "$child" failed \
  --reason "$(jq -r '.reasons | join(",")' <<<"$verdict")" >&2
exit 4
