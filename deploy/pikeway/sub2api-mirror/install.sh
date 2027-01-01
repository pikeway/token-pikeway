#!/usr/bin/env bash
# Pikeway: install or update the Sub2API mirror from a commit that is on origin/main.
# Usage: TOKEN_PIKEWAY_DEPLOY_SSH=<user@host> deploy/pikeway/sub2api-mirror/install.sh
# Stop it for good: ssh <user@host> systemctl disable --now sub2api-mirror
set -euo pipefail

TARGET=${TOKEN_PIKEWAY_DEPLOY_SSH:?set TOKEN_PIKEWAY_DEPLOY_SSH=<user@host>}
cd "$(git rev-parse --show-toplevel)"
SRC=deploy/pikeway/sub2api-mirror
DIR=/root/token-pikeway/sub2api-mirror

git fetch -q origin main
git merge-base --is-ancestor HEAD origin/main || { echo "HEAD is not on origin/main" >&2; exit 1; }

git archive "HEAD:$SRC" mirror.py sub2api-mirror.service | ssh "$TARGET" "set -e
  mkdir -p $DIR
  tar -C $DIR -xf -
  echo $(git rev-parse --short=10 HEAD) > $DIR/COMMIT
  install -m 644 $DIR/sub2api-mirror.service /etc/systemd/system/sub2api-mirror.service
  systemctl daemon-reload
  systemctl enable -q sub2api-mirror
  systemctl restart sub2api-mirror
  systemctl is-active sub2api-mirror"
