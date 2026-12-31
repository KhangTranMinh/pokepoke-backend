#!/usr/bin/env bash
# Deploy tay lên VPS (docs/ops/deploy.md §8.2). Chạy trên Mac.
#
#   deploy/scripts/release/deploy.sh <dev|qa|prod>             build từ commit hiện tại rồi deploy
#   deploy/scripts/release/deploy.sh <dev|qa|prod> <version>   dùng lại bản đã có trên VPS (vd. bản đã thử ở dev)
#   deploy/scripts/release/deploy.sh <dev|qa|prod> --ref vX.Y.Z   build từ tag đó (trong git worktree tạm), tên bản = tag;
#                                              VPS đã có bản này thì dùng lại, không build đè
#   deploy/scripts/release/deploy.sh <dev|qa|prod> --rollback  hoán đổi current <-> previous, restart, smoke
#                                              (chạy lại lần nữa = tiến lên bản vừa rollback)
#
# Bản build ở đây tên <sha>; bản release (vX.Y.Z) do GitHub Actions build (docs/ops/deploy.md §9a).
# Trên VPS cần /usr/local/bin/pokepoke-release (bootstrap.sh).
#
# Biến môi trường:
#   ALLOW_DIRTY=1  cho phép build khi working tree có thay đổi (version = <sha>-dirty-<giờ>)
#   DRY_RUN=1      chỉ build + in các lệnh ssh/scp/smoke, không đụng VPS
#   SSH_HOST       alias SSH (mặc định: pokepoke)
#   POKEPOKE_SUDO_PW_FD  provision.sh đưa mật khẩu sudo qua file descriptor này (lib-sudo.sh); không có = sudo tự hỏi
set -euo pipefail

HOST=${SSH_HOST:-pokepoke}

usage() {
  echo "usage: $0 <dev|qa|prod> [<version> | --rollback | --ref vX.Y.Z]" >&2
  exit 2
}

REF=""
if [ $# -eq 3 ] && [ "$2" = --ref ]; then
  REF=$3
  [[ "$REF" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "--ref cần tag dạng vX.Y.Z (nhận '$REF')" >&2; exit 2; }
  set -- "$1"
fi
[ $# -ge 1 ] && [ $# -le 2 ] && [ "${2:-}" != --ref ] || usage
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
REPO=$(cd "$HERE/../../.." && pwd)
URL=$("$HERE/../lib/env-url.sh" "$ENV_NAME")
# shellcheck source=/dev/null
. "$HERE/../lib/lib-sudo.sh"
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

# Phần chạy trên VPS nằm trong /usr/local/bin/pokepoke-release (bootstrap.sh cài; CI cũng dùng đúng script đó).
RELEASE_BIN=/usr/local/bin/pokepoke-release

require_release_bin() {
  [ "$DRY" = 1 ] && return 0
  ssh -o BatchMode=yes "$HOST" "test -x $RELEASE_BIN" \
    || { echo "không thấy $RELEASE_BIN trên $HOST (hoặc không ssh được): chạy bootstrap trước (deploy/scripts/setup/provision.sh $HOST --to bootstrap)" >&2; exit 1; }
}

# Một phiên ssh -t (sudo hỏi mật khẩu một lần); mỗi tham số là một lệnh con của pokepoke-release, chạy lần lượt.
remote_release() {
  local cmd="" c
  for c in "$@"; do cmd+="${cmd:+ && }sudo $RELEASE_BIN $c"; done
  if [ "$SUDO_PW_GIVEN" = 1 ] && [ "$DRY" != 1 ]; then
    sudo_ssh "$HOST" "sh -c $(printf '%q' "${cmd//sudo /}")" < /dev/null
  else
    run ssh -t "$HOST" "$cmd"
  fi
}

ROLLBACK_CMD="deploy/scripts/release/deploy.sh $ENV_NAME --rollback"

cd "$REPO"

if [ "$ROLLBACK_MODE" = 1 ]; then
  echo "rolling back $ENV_NAME (swap current <-> previous)"
  require_release_bin
  remote_release "rollback $ENV_NAME"
  if [ "$DRY" = 1 ]; then
    echo "[dry-run] would run: deploy/scripts/release/smoke.sh $URL"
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
  [[ "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]] || { echo "invalid version '$VERSION'" >&2; exit 2; }
  if [ "$DRY" = 1 ]; then
    echo "[dry-run] would check release $VERSION exists on $HOST"
  else
    ssh -o BatchMode=yes "$HOST" "test -x /opt/pokepoke/releases/$VERSION/pokepoke-backend" \
      || { echo "release $VERSION not found on VPS (/opt/pokepoke/releases/)" >&2; exit 1; }
  fi
  TMP=""
  require_release_bin
elif [ -n "$REF" ]; then
  git rev-parse -q --verify "refs/tags/$REF" > /dev/null || { echo "không có tag $REF (git fetch --tags)" >&2; exit 1; }
  VERSION=$REF
  require_release_bin
  if [ "$DRY" != 1 ] && ssh -o BatchMode=yes "$HOST" "test -x /opt/pokepoke/releases/$VERSION/pokepoke-backend"; then
    echo "release $VERSION đã có trên VPS, dùng lại (không build đè)"
    TMP=""
  else
    WT=$(mktemp -d)
    trap 'git -C "$REPO" worktree remove --force "$WT/src" > /dev/null 2>&1 || true; rm -rf "$WT"' EXIT
    echo "building $VERSION (git worktree tạm)"
    git worktree add -q --detach "$WT/src" "refs/tags/$REF"
    make -C "$WT/src" build-linux VERSION="$VERSION"
    TMP="/tmp/pokepoke-backend-$VERSION"
    run scp "$WT/src/dist/pokepoke-backend" "$HOST:$TMP"
  fi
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
  require_release_bin
  echo "building $VERSION"
  make build-linux VERSION="$VERSION"
  TMP="/tmp/pokepoke-backend-$VERSION"
  run scp dist/pokepoke-backend "$HOST:$TMP"
fi

echo "deploying $VERSION to $ENV_NAME"
if [ -n "$TMP" ]; then
  remote_release "install $ENV_NAME $VERSION $TMP" "activate $ENV_NAME $VERSION"
else
  remote_release "activate $ENV_NAME $VERSION"
fi

if [ "$DRY" = 1 ]; then
  echo "[dry-run] would run: deploy/scripts/release/smoke.sh $URL"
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
