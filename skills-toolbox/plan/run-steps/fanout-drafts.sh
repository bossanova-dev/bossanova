#!/usr/bin/env bash
set -euo pipefail
scratch=
issue=
run_dir=
run_id=
while [ "$#" -gt 0 ]; do
  [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64
  case "$1" in
    --run-scratch) scratch=$2 ;; --issue) issue=$2 ;; --run-dir) run_dir=$2 ;; --run-id) run_id=$2 ;; *) exit 64 ;;
  esac
  shift 2
done
[ -n "$scratch" ] && [ -n "$issue" ] && [ -d "$run_dir" ] && [ -n "$run_id" ] || exit 64
fanout="$BOSS_PLAN_TOOLBOX/plan/plan-child-fanout.mjs"
sentinel="$BOSS_PLAN_TOOLBOX/bs-run-sentinel.mjs"
ledger="$scratch/$issue.fanout-ledger.json"

# Prints the reason a draft is unusable, or nothing.
draft_fault() {
  local child=$1 plan prefix read returned estimate
  prefix="$scratch/$child"
  plan=$(jq -r --arg id "$child" '.children[$id].planPath' "$ledger")
  read=$(node "$sentinel" read "$run_dir" "$run_id" "draft-$child") || { echo no-draft; return; }
  [ "$(jq -r '.kind // empty' <<<"$read")" = ok ] || { echo no-draft; return; }
  node "$BOSS_PLAN_TOOLBOX/plan/plan-draft-manifest.mjs" verify --payload "$(jq -c '.payload // {}' <<<"$read")" \
    --plan-path "$plan" --run-scratch "$scratch" --label "$child" >&2 || { echo draft-manifest; return; }
  if ! returned=$(cat -- "$prefix.draft-returned.json") ||
    ! node "$BOSS_PLAN_TOOLBOX/plan/plan-run-guards.mjs" adopt-metadata "$prefix.draft-metadata.json" "$returned" >&2 ||
    ! estimate=$(jq -r '.estimate' "$prefix.draft-metadata.json") ||
    ! node "$BOSS_PLAN_TOOLBOX/plan/plan-draft-tier.mjs" check --run-scratch "$scratch" --issue "$child" --plan "$plan" --estimate "$estimate" >&2; then
    echo draft-metadata
    return
  fi
  jq -c '.payload.premises // []' <<<"$read" >"$prefix.premises.json"
}

for child in $(jq -r '.order[] as $id | select(.children[$id].status == "queued") | $id' "$ledger"); do
  fault=$(draft_fault "$child")
  if [ -n "$fault" ]; then
    node "$fanout" record "$ledger" "$child" failed --reason "$fault" >/dev/null
  elif [ -f "$scratch/$issue.open-prs.json" ]; then
    cp -- "$scratch/$issue.open-prs.json" "$scratch/$child.open-prs.json"
  fi
done
node "$sentinel" cleanup "$run_dir"
exec node "$fanout" summary "$ledger"
