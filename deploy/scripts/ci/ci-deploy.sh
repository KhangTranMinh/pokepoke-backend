#!/usr/bin/env bash
# Deploy từ GitHub Actions qua pokepoke-ci-gate (docs/ops/deploy.md §9a.2). Chạy trên runner
# (composite action .github/actions/deploy), không dành cho Mac.
#
#   ci-deploy.sh <env> deploy <version> <binary>   upload -> activate -> smoke
#   ci-deploy.sh <env> activate <version>          bản đã có trên VPS -> smoke
#   ci-deploy.sh <env> rollback                    hoán đổi current <-> previous -> smoke
#
# Smoke đỏ sau activate -> tự rollback rồi smoke lại; lần chạy vẫn đỏ.
# Biến: SSH_HOST, SSH_KEY_FILE, SSH_KNOWN_HOSTS_FILE (bắt buộc);
#       SIMULATE_SMOKE_FAILURE=true (chỉ dev): coi smoke đầu tiên là đỏ để diễn tập rollback;
#       SSH, SMOKE_SH (chỉ để test).
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SSH=${SSH:-ssh}
SMOKE_SH=${SMOKE_SH:-$HERE/../release/smoke.sh}
SIMULATE=${SIMULATE_SMOKE_FAILURE:-false}

usage() {
  echo "usage: $0 <dev|qa|prod> deploy <version> <binary> | activate <version> | rollback" >&2
  exit 2
}

[ $# -ge 2 ] || usage
ENV_NAME=$1
ACTION=$2
VERSION=${3:-}
BINARY=${4:-}
case "$ENV_NAME" in dev | qa | prod) ;; *) usage ;; esac
case "$ACTION" in
  deploy) [ $# -eq 4 ] && [ -f "$BINARY" ] || usage ;;
  activate) [ $# -eq 3 ] || usage ;;
  rollback) [ $# -eq 2 ] || { [ $# -eq 3 ] && [ -z "$VERSION" ]; } || usage ;;
  *) usage ;;
esac
if [ "$ACTION" != rollback ]; then
  [[ "$VERSION" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]] || { echo "version không hợp lệ: '$VERSION'" >&2; exit 2; }
fi
if [ "$SIMULATE" = true ] && [ "$ENV_NAME" != dev ]; then
  echo "SIMULATE_SMOKE_FAILURE chỉ dùng cho dev" >&2
  exit 2
fi
: "${SSH_HOST:?thiếu SSH_HOST (biến repo)}"
: "${SSH_KEY_FILE:?thiếu SSH_KEY_FILE}"
: "${SSH_KNOWN_HOSTS_FILE:?thiếu SSH_KNOWN_HOSTS_FILE}"
URL=$("$HERE/../lib/env-url.sh" "$ENV_NAME")

gate() {
  "$SSH" -i "$SSH_KEY_FILE" -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=yes \
    -o "UserKnownHostsFile=$SSH_KNOWN_HOSTS_FILE" -o ConnectTimeout=20 -o ServerAliveInterval=15 \
    "ci-deploy@$SSH_HOST" "$@"
}
current() { # tên release đang chạy
  local out
  out=$(gate status) || return 1
  printf '%s\n' "$out" | sed -n 's/^current=//p'
}

smoke() { "$SMOKE_SH" "$URL"; }

rollback_and_smoke() {
  echo "::warning::$ENV_NAME: rollback (current <-> previous)"
  if ! gate rollback; then
    echo "::error::$ENV_NAME: rollback THẤT BẠI, kiểm VPS ngay (runbook)" >&2
    return 1
  fi
  if ! smoke; then
    echo "::error::$ENV_NAME: smoke vẫn đỏ sau rollback, kiểm VPS ngay (runbook)" >&2
    return 1
  fi
  echo "::notice::$ENV_NAME: đã rollback, smoke xanh; đang chạy $(current || echo '?')"
}

if [ "$ACTION" = rollback ]; then
  gate rollback
  smoke
  exit 0
fi

before=$(current) || { echo "::error::$ENV_NAME: không đọc được status qua gate" >&2; exit 1; }
echo "$ENV_NAME đang chạy: $before"
if [ "$ACTION" = deploy ]; then
  gate "upload $VERSION" < "$BINARY" || { echo "::error::$ENV_NAME: upload lỗi, chưa đổi gì" >&2; exit 1; }
fi

if ! gate "activate $VERSION"; then
  echo "::error::$ENV_NAME: activate $VERSION lỗi" >&2
  after=$(current || echo unknown)
  if [ "$after" != "$before" ]; then rollback_and_smoke || true; fi
  exit 1
fi

ok=1
smoke || ok=0
if [ "$SIMULATE" = true ]; then
  echo "FAIL (giả lập) SIMULATE_SMOKE_FAILURE=true" >&2
  ok=0
fi
if [ "$ok" = 0 ]; then
  echo "::error::$ENV_NAME: smoke đỏ sau khi activate $VERSION" >&2
  rollback_and_smoke || true
  exit 1
fi
echo "::notice::$ENV_NAME: đã deploy $VERSION, smoke xanh"
