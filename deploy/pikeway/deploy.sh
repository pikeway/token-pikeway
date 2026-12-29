#!/usr/bin/env bash
# Pikeway: build the checked-out, pushed `main` commit and run it on the production
# host. The frontend is built here, the server binary on the host in a container
# limited to 4 GB and 2 CPUs (the generated `ent` package needs that much memory).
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
cp deploy/docker-entrypoint.sh deploy/pikeway/Dockerfile.runtime deploy/pikeway/docker-compose.yml "$STAGE/"
mkdir "$STAGE/src"
git archive HEAD backend plugin-sdk/go | tar -C "$STAGE/src" -xf -
rm -rf "$STAGE/src/backend/internal/web/dist"
cp -r backend/internal/web/dist "$STAGE/src/backend/internal/web/dist"
VERSION=$(backend/scripts/resolve-version.sh)
GO=$(sed -n 's/^go //p' backend/go.mod)
[ -z "$(git status --porcelain)" ] || { echo "build changed tracked files" >&2; git status --short >&2; exit 1; }

echo "== ship $SHA"
ssh "$TARGET" "mkdir -p '$REMOTE_DIR/build/$SHA'"
tar -C "$STAGE" -czf - . | ssh "$TARGET" "tar -C '$REMOTE_DIR/build/$SHA' -xzf -"

ssh "$TARGET" bash -s -- "$SHA" "$REMOTE_DIR" "$VERSION" "$GO" <<'REMOTE'
set -euo pipefail
SHA=$1; DIR=$2; VERSION=$3; GO=$4
cd "$DIR"
[ -f .env ] || { echo ".env missing in $DIR" >&2; exit 1; }
set_tag() { sed -i '/^TOKEN_PIKEWAY_IMAGE_TAG=/d' .env; echo "TOKEN_PIKEWAY_IMAGE_TAG=$1" >> .env; }
echo "== backend"
docker run --rm --memory 4g --memory-swap 4g --cpus 2 --cpu-shares 128 \
  -v "$DIR/build/$SHA:/out" -v token-pikeway-gomod:/go/pkg/mod -v token-pikeway-gobuild:/root/.cache/go-build \
  -w /out/src/backend -e CGO_ENABLED=0 -e GOMEMLIMIT=3GiB "golang:$GO-alpine" \
  go build -p 2 -buildvcs=false -tags embed -trimpath \
  -ldflags="-s -w -X main.Version=${VERSION}-pikeway -X main.Commit=$SHA -X main.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ) -X main.BuildType=release" \
  -o /out/tokenrouter ./cmd/server </dev/null
rm -rf "build/$SHA/src"
echo "== image"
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
