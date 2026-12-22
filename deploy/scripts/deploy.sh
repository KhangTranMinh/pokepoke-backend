#!/usr/bin/env bash
# Deploy tay lên VPS (docs/ops/deploy.md §8.2). Chạy trên Mac.
#
#   deploy/scripts/deploy.sh <dev|qa|prod>             build từ commit hiện tại rồi deploy
#   deploy/scripts/deploy.sh <dev|qa|prod> <version>   dùng lại bản đã có trên VPS (vd. bản đã thử ở dev)
#   deploy/scripts/deploy.sh <dev|qa|prod> --rollback  hoán đổi current <-> previous, restart, smoke
#                                              (chạy lại lần nữa = tiến lên bản vừa rollback)
#
# Biến môi trường:
#   ALLOW_DIRTY=1  cho phép build khi working tree có thay đổi (version = <sha>-dirty-<giờ>)
#   DRY_RUN=1      chỉ build + in các lệnh ssh/scp/smoke, không đụng VPS
#   SSH_HOST       alias SSH (mặc định: pokepoke)
set -euo pipefail

HOST=${SSH_HOST:-pokepoke}
KEEP=5

usage() {
  echo "usage: $0 <dev|qa|prod> [<version> | --rollback]" >&2
  exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
ENV_NAME=$1
ROLLBACK_MODE=0
if [ "${2:-}" = "--rollback" ]; then
  ROLLBACK_MODE=1
fi
case "$ENV_NAME" in
  dev | qa | prod) ;;
  *) echo "env must be dev, qa or prod (got '$ENV_NAME')" >&2; usage ;;
esac

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
URL="https://pokepoke-$ENV_NAME.duckdns.org"
DRY=${DRY_RUN:-0}

# run <cmd...>: chạy thật, hoặc chỉ in khi DRY_RUN=1.
run() {
  if [ "$DRY" = 1 ]; then
    printf '[dry-run]'
    printf ' %q' "$@"
    printf '\n'
  else
    "$@"
  fi
}

# Script chạy trên VPS bằng root, MỘT phiên ssh -t => chỉ nhập mật khẩu sudo một lần.
# Tham số: $1=env $2=version $3=file tạm đã scp (rỗng nếu dùng lại bản có sẵn) $4=số bản giữ lại
read -r -d '' REMOTE <<'REMOTE_EOF' || true
set -euo pipefail
env=$1 version=$2 tmp=$3 keep=$4
root=/opt/pokepoke
if [ -n "$tmp" ]; then
  install -D -m 755 "$tmp" "$root/releases/$version/pokepoke-backend"
  rm -f "$tmp"
fi
[ -x "$root/releases/$version/pokepoke-backend" ] || { echo "release $version not found" >&2; exit 1; }
cd "$root/$env"
target="../releases/$version"
if [ -L current ] && [ "$(readlink current)" != "$target" ]; then
  ln -sfn "$(readlink current)" previous
fi
ln -sfn "$target" current
systemctl restart "pokepoke-backend@$env"
# cleanup: keep newest $keep releases + any release referenced by any env's current/previous
referenced=$(for l in "$root"/*/current "$root"/*/previous; do
  [ -L "$l" ] && basename "$(readlink "$l")"
done || true)
ls -1t "$root/releases" | tail -n +"$((keep + 1))" | while read -r r; do
  if ! printf '%s\n' "$referenced" | grep -qxF -- "$r"; then
    echo "removing old release $r"
    rm -rf -- "${root:?}/releases/$r"
  fi
done
echo "deployed $version to $env: current -> $(readlink current), previous -> $(readlink previous 2>/dev/null || echo none)"
REMOTE_EOF

# Script rollback chạy trên VPS bằng root: hoán đổi current <-> previous rồi restart.
# Tham số: $1=env
read -r -d '' REMOTE_ROLLBACK <<'REMOTE_EOF' || true
set -euo pipefail
env=$1
root=${POKEPOKE_ROOT:-/opt/pokepoke}
cd "$root/$env"
[ -L current ] && [ -L previous ] || { echo "no previous release to roll back to ($env)" >&2; exit 1; }
cur=$(readlink current)
prev=$(readlink previous)
[ "$cur" != "$prev" ] || { echo "current == previous ($cur): nothing to roll back to" >&2; exit 1; }
[ -x "$prev/pokepoke-backend" ] || { echo "previous release $prev is missing" >&2; exit 1; }
# swap: neither release becomes unreferenced, so cleanup never removes it and the swap can be undone
ln -sfn "$prev" current
ln -sfn "$cur" previous
systemctl restart "pokepoke-backend@$env"
echo "rolled back $env: current -> $(readlink current), previous -> $(readlink previous)"
REMOTE_EOF

# Chạy script $1 bằng root trên VPS trong một phiên ssh -t (sudo hỏi mật khẩu một lần); tham số còn lại là $1, $2... của script.
remote_root() {
  local script=$1 args="" a
  shift
  for a in "$@"; do args+=" $(printf '%q' "$a")"; done
  run ssh -t "$HOST" "sudo bash -c $(printf '%q' "$script") _$args"
}

ROLLBACK_CMD="deploy/scripts/deploy.sh $ENV_NAME --rollback"

cd "$REPO"

if [ "$ROLLBACK_MODE" = 1 ]; then
  echo "rolling back $ENV_NAME (swap current <-> previous)"
  remote_root "$REMOTE_ROLLBACK" "$ENV_NAME"
  if [ "$DRY" = 1 ]; then
    echo "[dry-run] would run: deploy/scripts/smoke.sh $URL"
    exit 0
  fi
  if ! "$HERE/smoke.sh" "$URL"; then
    echo >&2
    echo "smoke failed for $ENV_NAME after rollback. Logs: ssh $HOST journalctl -u pokepoke-backend@$ENV_NAME -n 50 --no-pager" >&2
    exit 1
  fi
  exit 0
fi

if [ $# -eq 2 ]; then
  VERSION=$2
  [[ "$VERSION" =~ ^[A-Za-z0-9._-]+$ ]] || { echo "invalid version '$VERSION'" >&2; exit 2; }
  if [ "$DRY" = 1 ]; then
    echo "[dry-run] would check release $VERSION exists on $HOST"
  else
    ssh -o BatchMode=yes "$HOST" "test -x /opt/pokepoke/releases/$VERSION/pokepoke-backend" \
      || { echo "release $VERSION not found on VPS (/opt/pokepoke/releases/)" >&2; exit 1; }
  fi
  TMP=""
else
  VERSION=$(git rev-parse --short HEAD)
  if [ -n "$(git status --porcelain)" ]; then
    if [ "${ALLOW_DIRTY:-0}" = 1 ]; then
      VERSION="$VERSION-dirty-$(date -u +%Y%m%d%H%M%S)"
      echo "warning: working tree is dirty, version = $VERSION" >&2
    else
      echo "working tree is dirty; commit first, or run with ALLOW_DIRTY=1" >&2
      exit 1
    fi
  fi
  echo "building $VERSION"
  make build-linux VERSION="$VERSION"
  TMP="/tmp/pokepoke-backend-$VERSION"
  run scp dist/pokepoke-backend "$HOST:$TMP"
fi

echo "deploying $VERSION to $ENV_NAME"
remote_root "$REMOTE" "$ENV_NAME" "$VERSION" "$TMP" "$KEEP"

if [ "$DRY" = 1 ]; then
  echo "[dry-run] would run: deploy/scripts/smoke.sh $URL"
  echo "[dry-run] rollback command: $ROLLBACK_CMD"
  exit 0
fi

if ! "$HERE/smoke.sh" "$URL"; then
  echo >&2
  echo "smoke failed for $ENV_NAME ($VERSION). Rollback (swap current <-> previous, restart, smoke):" >&2
  echo "  $ROLLBACK_CMD" >&2
  echo "Logs: ssh $HOST journalctl -u pokepoke-backend@$ENV_NAME -n 50 --no-pager" >&2
  exit 1
fi
