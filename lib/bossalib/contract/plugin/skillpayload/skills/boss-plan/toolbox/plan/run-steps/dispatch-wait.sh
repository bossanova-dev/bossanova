#!/usr/bin/env bash
set -euo pipefail
run_dir=
run_id=
heartbeat=
name=draft
budget=
extension=
leg_deadline=0
claim_receipt=
while [ "$#" -gt 0 ]; do
  if [ "$1" = --leg-deadline ]; then leg_deadline=1; shift; continue; fi
  [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64
  case "$1" in
    --run-dir) run_dir=$2 ;; --run-id) run_id=$2 ;; --heartbeat) heartbeat=$2 ;;
    --name) name=$2 ;; --budget) budget=$2 ;; --extension) extension=$2 ;;
    --claim-receipt) claim_receipt=$2 ;; *) exit 64 ;;
  esac
  shift 2
done
[ -n "$run_dir" ] && [ -n "$run_id" ] && [ -n "$heartbeat" ] || exit 64
[[ "$name" =~ ^[a-z][A-Za-z0-9-]*$ ]] || exit 64
[ -f "$run_dir/$name.dispatched-at" ] || exit 64
stamp=$(cat "$run_dir/$name.dispatched-at")
[[ "$stamp" =~ ^[0-9]+$ ]] || exit 64
args=(wait "$run_dir" "$run_id" "$name" --heartbeat "$heartbeat" --dispatched-at "$stamp" --while-live)
if [ -n "$budget" ]; then
  [[ "$budget" =~ ^[0-9]+$ ]] || exit 64
  args+=(--budget "$budget")
fi
if [ -n "$extension" ]; then
  [[ "$extension" =~ ^[A-Za-z0-9][A-Za-z0-9_-]*$ ]] || exit 64
fi
if [ "$leg_deadline" = 1 ]; then
  [ -n "$extension" ] || exit 64
  leg_timeout=$(node "$BOSS_PLAN_TOOLBOX/plan/plan-extension-leg.mjs" deadline --core boss-plan --role plan-reviewer --name "$extension") || exit 64
  [[ "$leg_timeout" =~ ^[0-9]+$ ]] && [ "$leg_timeout" -gt 0 ] || exit 64
  args+=(--leg-deadline --leg-timeout "$leg_timeout")
fi
if [ -n "$claim_receipt" ]; then
  # Only a due renewal interrupts the wait; epic-child-gate rules on every other outcome.
  rc=0
  bash "$BOSS_PLAN_TOOLBOX/plan/run-steps/claim-renew.sh" --claim-receipt "$claim_receipt" || rc=$?
  [ "$rc" -ne 5 ] || exit 5
fi
exec node "$BOSS_PLAN_TOOLBOX/bs-dispatch-await.mjs" "${args[@]}"
