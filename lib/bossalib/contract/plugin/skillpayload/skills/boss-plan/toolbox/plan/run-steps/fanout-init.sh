#!/usr/bin/env bash
set -euo pipefail
scratch=
issue=
children=()
while [ "$#" -gt 0 ]; do
  [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64
  case "$1" in --run-scratch) scratch=$2 ;; --issue) issue=$2 ;; --children) children=(--children "$2") ;; *) exit 64 ;; esac
  shift 2
done
[ -n "$scratch" ] && [ -n "$issue" ] || exit 64
fanout="$BOSS_PLAN_TOOLBOX/plan/plan-child-fanout.mjs"
ledger="$scratch/$issue.fanout-ledger.json"
node "$fanout" init "$scratch/$issue.fanout-route.json" "$ledger" ${children[@]+"${children[@]}"}
for child in $(jq -r '.order[]' "$ledger"); do
  if ! node "$BOSS_PLAN_TOOLBOX/tracker/cli.mjs" read-issue --id "$child" --out-file "$scratch/$child.precheck.json" >&2 ||
    ! jq -j '.description // ""' "$scratch/$child.precheck.json" >"$scratch/$child.snapshot-source.md" ||
    ! bash "$BOSS_PLAN_TOOLBOX/plan/run-steps/snapshot.sh" --run-scratch "$scratch" --issue "$child" --source-ready >&2; then
    node "$fanout" record "$ledger" "$child" failed --reason snapshot >&2
  fi
done
exec bash "$BOSS_PLAN_TOOLBOX/plan/run-steps/sentinel-ctx.sh"
