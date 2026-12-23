#!/bin/bash
# Deploys CI-built images from Google Cloud Artifact Registry to an environment's namespace on the
# shared Kubernetes cluster. infra/kustomize/bosso.md is the guide.
#
#   scripts/release/deploy-cluster.sh <env> <kubeconfig> [tag]    deploy the newest <env> image, or <tag>
#   scripts/release/deploy-cluster.sh <env> <kubeconfig> down     stop every pod and the backups
#
# The next deploy starts what `down` stopped. TAG=<tag> works in place of the third argument. Needs
# what deploy-vultr.sh needs except docker, plus kubectl. OLD_HOST_GONE=1 skips the question to the
# environment's Vultr host, for when that host no longer exists.
set -euo pipefail

REGISTRY="europe-west1-docker.pkg.dev/madverts-operations/services"

env=${1:-}
kubeconfig=${2:-}
tag=${3:-${TAG:-}}
[[ "$env" =~ ^(staging|production)$ ]] && [ -f "$kubeconfig" ] || {
  sed -n '2,11p' "$0" >&2
  exit 2
}

die() {
  echo "deploy-cluster: $*" >&2
  exit 1
}

k() { kubectl --kubeconfig "$kubeconfig" --namespace "bossanova-$env" "$@"; }

if [ "$tag" = down ]; then
  k patch cronjob backup --patch '{"spec":{"suspend":true}}'
  k scale deployment bosso mcp-gateway redis cloudflared --replicas=0
  # The old server may start as soon as this returns.
  k wait pod --for=delete --timeout=2m -l 'app.kubernetes.io/name in (bosso, mcp-gateway, redis, cloudflared)'
  exit 0
fi

repo=$(git rev-parse --show-toplevel)
work=$(mktemp -d)
forward=""
cleanup() {
  if [ -n "$forward" ]; then
    kill "$forward" 2>/dev/null && wait "$forward" 2>/dev/null || true
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
chmod 700 "$work"

# A second bosso on the same database would run every background job twice, and a second cloudflared on
# the tunnel would take half the requests.
if [ -z "${OLD_HOST_GONE:-}" ]; then
  host="deploy@bossanova-$env"
  old=$(ssh -o ConnectTimeout=10 "$host" sudo /opt/bossanova/deploy.sh status) ||
    die "could not ask $host whether it is stopped. Set OLD_HOST_GONE=1 only if it no longer exists"
  grep -q '^stopped' <<<"$old" ||
    die "$host still serves $env. Stop it first: ssh $host sudo /opt/bossanova/deploy.sh stop"
fi

if [ -n "$(git -C "$repo" status --porcelain -- deploy/ infra/kustomize/)" ]; then
  die "commit or stash local changes under deploy/ and infra/kustomize/ first"
fi

k get secret artifact-registry >/dev/null ||
  die "bossanova-$env has no key to pull images with (infra/kustomize/bosso.md)"

"$repo/infra/bin/tf" secret dotenv "bossanova-$env-tf-outputs" |
  jq -Rn '[inputs | capture("^(?<k>[A-Z][A-Z0-9_]*)=(?<v>.*)$")
    | {key: (.k | ascii_downcase), value: {value: .v}}] | from_entries' >"$work/terraform.json"

if [ -z "$tag" ]; then
  echo "Resolving latest $env image tag from $REGISTRY/bosso..."
  tag=$(gcloud artifacts docker images list "$REGISTRY/bosso" \
    --sort-by=~UPDATE_TIME --include-tags --format=json |
    jq -r --arg prefix "${env}-" '
      [ .[]
        | select((.tags // []) | any(startswith($prefix)))
        | .tags
        | (map(select(startswith($prefix) | not)) | .[0]) // (map(select(startswith($prefix))) | .[0])
      ] | .[0] // empty
    ')
  [ -n "$tag" ] || die "no $env image found in $REGISTRY/bosso; pass an explicit tag or run the $env release workflow first"
fi
[[ "$tag" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid image tag: $tag"

node "$repo/scripts/release/vultr/vultr-env.mjs" bundle --env "$env" \
  --terraform-output "$work/terraform.json" --out "$work/bundle"
envs=$work/bundle/env

# bosso's queries go through PgBouncer. Migrations and dumps need one session from start to end, so
# BOSSO_MIGRATIONS_DATABASE_URL keeps naming Postgres itself.
pooler=pgbouncer.database.svc.cluster.local:6432
sed "s#^\(BOSSO_DATABASE_URL=postgres://[^@/]*@\)[^/]*/#\1$pooler/#" "$envs/bosso.env" >"$work/app.env"
grep -q "^BOSSO_DATABASE_URL=postgres://[^@/]*@$pooler/" "$work/app.env" ||
  die "could not point BOSSO_DATABASE_URL at PgBouncer"

# Server-side, because a plain apply would keep a second copy of every value in an annotation.
put_secret() {
  kubectl create secret generic "$1" --from-env-file="$2" --dry-run=client -o yaml |
    k apply --server-side --force-conflicts -f - >/dev/null
  echo "Secret $1 is up to date"
}
put_secret app-env "$work/app.env"
put_secret mcp-gateway-env "$envs/mcp-gateway.env"
put_secret redis-env "$envs/redis.env"
put_secret backup-env "$envs/backup.env"
put_secret cloudflared "$envs/cloudflared.env"

# A pod reads its Secret only when it starts, so the settings' hash is on the pod and a change restarts it.
hash_patch() {
  local sum
  sum=$(shasum -a 256 <"$2")
  printf '  - target:\n      kind: Deployment\n      name: %s\n    patch: |-\n' "$1"
  printf '      - op: add\n        path: /spec/template/metadata/annotations\n'
  printf '        value:\n          bossanova.dev/env-hash: "%s"\n' "${sum%% *}"
}
cp -R "$repo/infra/kustomize" "$work/kustomize"
mkdir "$work/kustomize/deploy"
{
  printf 'apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n'
  printf 'resources:\n  - ../overlays/%s\nimages:\n' "$env"
  for image in bosso mcp-gateway; do
    printf '  - name: %s/%s\n    newTag: "%s"\n' "$REGISTRY" "$image" "$tag"
  done
  printf 'patches:\n'
  hash_patch bosso "$work/app.env"
  hash_patch mcp-gateway "$envs/mcp-gateway.env"
  hash_patch redis "$envs/redis.env"
  hash_patch cloudflared "$envs/cloudflared.env"
} >"$work/kustomize/deploy/kustomization.yml"

before=$(k get deployment bosso --ignore-not-found -o jsonpath='{.spec.template.spec.containers[0].image}')
echo "Deploying $env: $tag (bosso was ${before##*:})"
kubectl kustomize "$work/kustomize/deploy" | k apply --server-side --force-conflicts -f -

for name in redis bosso mcp-gateway cloudflared; do
  k rollout status "deployment/$name" --timeout=10m || {
    k get pods
    die "$name is not healthy (kubectl --namespace bossanova-$env logs deployment/$name). bosso ran ${before:-nothing} before"
  }
done

# kubectl itself, not k: the exit trap must kill kubectl, and a function's background job is a subshell.
kubectl --kubeconfig "$kubeconfig" --namespace "bossanova-$env" port-forward service/bosso :8080 >"$work/forward" &
forward=$!
port=""
for _ in $(seq 1 50); do
  port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\).*/\1/p' "$work/forward")
  [ -z "$port" ] || break
  sleep 0.2
done
[ -n "$port" ] || die "could not reach the bosso Service"
echo "Checking API version support (server must not trail built clients)"
(cd "$repo/services/bossd" && go run ./cmd/apiversioncheck -url "http://127.0.0.1:$port")
echo "Checking the GitHub App credentials"
k exec deployment/bosso --container bosso -- bosso check-github-app
