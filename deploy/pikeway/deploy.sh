#!/usr/bin/env bash
# Pikeway: build the checked-out, pushed `main` commit on this machine and run it
# on the production host.
# Usage: TOKEN_PIKEWAY_DEPLOY_SSH=<user@host> deploy/pikeway/deploy.sh
#
# Refuses a dirty tree or a HEAD that is not on origin/main. The host builds a thin
# image from the binary, tagged with the short sha. An unhealthy start goes back to
# the previous tag; by hand: set TOKEN_PIKEWAY_IMAGE_TAG in .env, docker compose up -d.
# Database migrations are not undone by a rollback.
set -euo pipefail

TARGET=${TOKEN_PIKEWAY_DEPLOY_SSH:?set TOKEN_PIKEWAY_DEPLOY_SSH=<user@host>}
REMOTE_DIR=${TOKEN_PIKEWAY_DEPLOY_DIR:-/root/token-pikeway}
cd "$(git rev-parse --show-toplevel)"

[ -z "$(git status --porcelain)" ] || { echo "dirty tree; commit and push first" >&2; exit 1; }
git fetch -q origin main
SHA=$(git rev-parse --short=10 HEAD)
git merge-base --is-ancestor HEAD origin/main || { echo "HEAD $SHA is not on origin/main" >&2; exit 1; }

STAGE=$(mktemp -d "${TMPDIR:-/tmp}/token-pikeway-$SHA.XXXX")
trap 'rm -rf "$STAGE"' EXIT

echo "== frontend"
NODE=$(cat .node-version)
PNPM=$(sed -n 's/.*"packageManager": "\([^"]*\)".*/\1/p' frontend/package.json)
(cd frontend && nice -n 10 npx -y -p "node@$NODE" -p "$PNPM" -c 'pnpm install --frozen-lockfile && pnpm run build') >"$STAGE.log" 2>&1 \
  || { tail -40 "$STAGE.log" >&2; exit 1; }
rm -f "$STAGE.log"
echo "== backend"
VERSION=$(backend/scripts/resolve-version.sh)
(cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 nice -n 10 go build -tags embed -trimpath \
  -ldflags="-s -w -X main.Version=${VERSION}-pikeway -X main.Commit=$SHA -X main.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X main.BuildType=release" \
  -o "$STAGE/tokenrouter" ./cmd/server)
cp deploy/docker-entrypoint.sh deploy/pikeway/Dockerfile.runtime deploy/pikeway/docker-compose.yml "$STAGE/"
[ -z "$(git status --porcelain)" ] || { echo "build changed tracked files" >&2; git status --short >&2; exit 1; }

echo "== ship $SHA"
ssh "$TARGET" "mkdir -p '$REMOTE_DIR/build/$SHA'"
tar -C "$STAGE" -czf - . | ssh "$TARGET" "tar -C '$REMOTE_DIR/build/$SHA' -xzf -"

ssh "$TARGET" bash -s -- "$SHA" "$REMOTE_DIR" <<'REMOTE'
set -euo pipefail
SHA=$1; DIR=$2
cd "$DIR"
[ -f .env ] || { echo ".env missing in $DIR" >&2; exit 1; }
set_tag() { sed -i '/^TOKEN_PIKEWAY_IMAGE_TAG=/d' .env; echo "TOKEN_PIKEWAY_IMAGE_TAG=$1" >> .env; }
nice -n 10 docker build -q --build-arg COMMIT="$SHA" -f "build/$SHA/Dockerfile.runtime" -t "token-pikeway:$SHA" "build/$SHA" >/dev/null
PREV=$(sed -n 's/^TOKEN_PIKEWAY_IMAGE_TAG=//p' .env)
cp "build/$SHA/docker-compose.yml" docker-compose.yml
set_tag "$SHA"
docker compose up -d --remove-orphans || true
for _ in $(seq 1 60); do
  if docker exec token-pikeway wget -q -T 3 -O /dev/null http://localhost:8080/health 2>/dev/null; then
    echo "healthy: $SHA (previous: ${PREV:-none})"
    # keep the previous build for rollback, drop older ones
    ls -1t build | tail -n +3 | xargs -r -I{} rm -rf "build/{}"
    exit 0
  fi
  sleep 5
done
echo "not healthy after 5 min; rolling back to ${PREV:-<none>}" >&2
docker logs --tail 50 token-pikeway >&2 || true
if [ -n "$PREV" ]; then
  if [ -f "build/$PREV/docker-compose.yml" ]; then cp "build/$PREV/docker-compose.yml" docker-compose.yml; fi
  set_tag "$PREV"
  docker compose up -d
fi
exit 1
REMOTE
