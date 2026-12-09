#!/usr/bin/env bash
set -euo pipefail
scratch=
issue=
uuid=
source_ready=0
while [ "$#" -gt 0 ]; do
  case "$1" in
    --run-scratch) [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64; scratch=$2; shift 2 ;;
    --issue) [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64; issue=$2; shift 2 ;;
    --uuid) [ "$#" -ge 2 ] && [ -n "$2" ] || exit 64; uuid=$2; shift 2 ;;
    --source-ready) source_ready=1; shift ;;
    *) exit 64 ;;
  esac
done
[ -n "$scratch" ] && [ -n "$issue" ] || exit 64
if [ "$source_ready" = 0 ]; then
  [ -n "$uuid" ] || exit 64
fi
prefix="$scratch/$issue"
source="$prefix.snapshot-source.md"
orig="$prefix.image-guard-orig.md"
receipt="$prefix.snapshot-receipt.json"
if [ "$source_ready" = 0 ]; then
  rc=0
  read_receipt=$(node "$BOSS_PLAN_TOOLBOX/tracker/cli.mjs" read-description --id "$uuid" --out-file "$source") || rc=$?
  [ "$rc" -eq 0 ] || exit "$rc"
  if ! READ_RECEIPT="$read_receipt" node - "$uuid" <<'NODE'
const receipt = JSON.parse(process.env.READ_RECEIPT || '')
if (receipt.id !== process.argv[2]) { console.error('read receipt issue id mismatch'); process.exit(1) }
NODE
  then
    rm -f "$source"
    exit 1
  fi
fi
exec node "$BOSS_PLAN_TOOLBOX/plan/plan-original-notes.mjs" extract --stored "$source" --out-file "$orig" --receipt "$receipt"
