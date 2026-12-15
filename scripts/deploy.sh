#!/bin/bash
set -euo pipefail

HOST="sex"
REMOTE_DIR="/home/ubuntu/eqm"
SSH_OPTS=(-o ConnectTimeout=15 -o BatchMode=yes)

cd "$(dirname "$0")/.."

echo "==> 1/3 빌드 (Svelte + Go embed linux/amd64)"
pnpm exec vite build
rm -rf backend/cmd/server/dist backend/cmd/server/data
cp -r dist backend/cmd/server/dist
mkdir -p backend/cmd/server/data
cp data/tjma2020a.-00000 backend/cmd/server/data/
(cd backend && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/server-linux ./cmd/server)

echo "==> 2/3 업로드 ($REMOTE_DIR/eqm)"
ssh "${SSH_OPTS[@]}" "$HOST" "mkdir -p $REMOTE_DIR"
scp "${SSH_OPTS[@]}" backend/bin/server-linux "$HOST:$REMOTE_DIR/eqm.new" >/dev/null
ssh "${SSH_OPTS[@]}" "$HOST" "chmod +x $REMOTE_DIR/eqm.new && mv $REMOTE_DIR/eqm.new $REMOTE_DIR/eqm"

echo "==> 3/3 서비스 재시작"
ssh "${SSH_OPTS[@]}" "$HOST" "systemctl --user restart eqm && sleep 1 && systemctl --user is-active eqm"

echo "✅ 배포 완료"
