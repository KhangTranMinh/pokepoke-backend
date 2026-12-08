#!/usr/bin/env bash
# Deploy tay lên VPS (docs/deploy.md §8.2). Chạy trên Mac.
#
#   deploy/deploy.sh <dev|qa|prod>             build từ commit hiện tại rồi deploy
#   deploy/deploy.sh <dev|qa|prod> <version>   dùng lại bản đã có trên VPS (vd. bản đã thử ở dev)
#
# Biến môi trường:
#   ALLOW_DIRTY=1  cho phép build khi working tree có thay đổi (version = <sha>-dirty-<giờ>)
#   DRY_RUN=1      chỉ build + in các lệnh ssh/scp/smoke, không đụng VPS
#   SSH_HOST       alias SSH (mặc định: pokepoke)
set -euo pipefail

HOST=${SSH_HOST:-pokepoke}
KEEP=5

usage() {
  echo "usage: $0 <dev|qa|prod> [<version>]" >&2
  exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
ENV_NAME=$1
case "$ENV_NAME" in
  dev | qa | prod) ;;
  *) echo "env must be dev, qa or prod (got '$ENV_NAME')" >&2; usage ;;
esac

REPO=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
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

# Chạy $REMOTE bằng root trên VPS trong một phiên ssh -t (sudo hỏi mật khẩu một lần).
remote_root() {
  local args="" a
  for a in "$@"; do args+=" $(printf '%q' "$a")"; done
  run ssh -t "$HOST" "sudo bash -c $(printf '%q' "$REMOTE") _$args"
}

cd "$REPO"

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
remote_root "$ENV_NAME" "$VERSION" "$TMP" "$KEEP"

ROLLBACK="ssh -t $HOST \"sudo bash -c 'cd /opt/pokepoke/$ENV_NAME && ln -sfn \\\$(readlink previous) current && systemctl restart pokepoke-backend@$ENV_NAME'\""
if [ "$DRY" = 1 ]; then
  echo "[dry-run] would run: deploy/smoke.sh $URL"
  echo "[dry-run] rollback command: $ROLLBACK"
  exit 0
fi

if ! deploy/smoke.sh "$URL"; then
  echo >&2
  echo "smoke failed for $ENV_NAME ($VERSION). Rollback (previous version):" >&2
  echo "  $ROLLBACK" >&2
  echo "Logs: ssh $HOST journalctl -u pokepoke-backend@$ENV_NAME -n 50 --no-pager" >&2
  exit 1
fi
