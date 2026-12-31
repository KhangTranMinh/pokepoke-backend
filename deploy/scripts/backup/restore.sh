#!/usr/bin/env bash
# Restore DB một env từ file backup (docs/ops/runbook.md §3). Chạy trên Mac.
#
#   deploy/scripts/backup/restore.sh <ssh-host> <dev|qa|prod> <file.db.gz>   restore file backup vào env
#   deploy/scripts/backup/restore.sh <ssh-host> <dev|qa|prod> --undo         quay về DB trước lần restore (pokepoke.db.before-restore)
#
# Trình tự trên VPS (một phiên ssh -t, sudo hỏi mật khẩu một lần):
#   1. giải nén + PRAGMA integrity_check ra file tạm: KHÔNG ok thì dừng, chưa đụng gì
#   2. dừng backend của env -> giữ DB hiện tại thành pokepoke.db.before-restore -> xóa -wal / -shm cũ
#   3. đặt DB mới (owner = chủ thư mục DB, tức pokepoke-<env>; 600) -> start backend; lỗi sau bước 2 thì tự đặt lại DB cũ
# Rồi chạy deploy/scripts/release/smoke.sh. `prod` bắt buộc gõ lại tên env để xác nhận.
# Lưu ý: restore lần 2 ghi đè .before-restore của lần 1 (chỉ giữ bản ngay trước lần restore gần nhất).
#
# Biến (chỉ để test): SSH, SCP (lệnh thay ssh / scp), SMOKE_SH, RESTORE_DATA_DIR, RESTORE_OWNER, RESTORE_SYSTEMCTL, RESTORE_SLEEP.
set -euo pipefail

SSH=${SSH:-ssh}
SCP=${SCP:-scp}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
SMOKE_SH=${SMOKE_SH:-$HERE/../release/smoke.sh}
# shellcheck source=/dev/null
. "$HERE/../lib/lib-sudo.sh" # provision.sh đưa mật khẩu sudo qua fd; chạy tay thì sudo tự hỏi (ssh -t)

usage() {
  echo "usage: $0 <ssh-host> <dev|qa|prod> <file.db.gz> | --undo" >&2
  exit 2
}
[ $# -eq 3 ] || usage
HOST=$1
ENV_NAME=$2
ARG=$3
case "$ENV_NAME" in
  dev | qa | prod) ;;
  *) echo "env phải là dev, qa hoặc prod (nhận '$ENV_NAME')" >&2; usage ;;
esac
URL=$("$HERE/../lib/env-url.sh" "$ENV_NAME")

# Script chạy trên VPS bằng root. Tham số: $1=env $2=chế độ (restore|undo) $3=file .db.gz tạm (restore)
read -r -d '' REMOTE <<'REMOTE_EOF' || true
set -Eeuo pipefail # -E: trap ERR cũng chạy khi lỗi nằm trong hàm (start_and_check)
env=$1 mode=$2 gz=${3:-}
data=${RESTORE_DATA_DIR:-/var/lib/pokepoke}/$env
# DB thuộc chủ thư mục dữ liệu (pokepoke-<env>, D23): không ghi cứng tên user
owner=${RESTORE_OWNER-$(stat -c '%U:%G' "$data" 2> /dev/null || stat -f '%Su:%Sg' "$data")}
sc=${RESTORE_SYSTEMCTL:-systemctl}
unit=pokepoke-backend@$env
db=$data/pokepoke.db
bak=$db.before-restore
work=""
cleanup() { rm -f "${work:-}" "$gz"; }
trap cleanup EXIT

start_and_check() {
  "$sc" start "$unit"
  sleep "${RESTORE_SLEEP:-2}"
  [ "$("$sc" is-active "$unit")" = active ] || { echo "$unit không lên được (journalctl -u $unit -n 30)" >&2; return 1; }
}

drop_wal() { rm -f "$db-wal" "$db-shm"; }

if [ "$mode" = restore ]; then
  work=$(mktemp)
  gunzip -c "$gz" > "$work"
  check=$(sqlite3 "$work" 'PRAGMA integrity_check;' 2>&1 || true)
  [ "$check" = ok ] || { echo "integrity_check của file backup: $check (chưa đụng gì tới DB đang chạy)" >&2; exit 10; }
  echo "backup OK: users=$(sqlite3 "$work" 'SELECT count(*) FROM users;' 2> /dev/null || echo ?)"
  "$sc" stop "$unit"
  # từ đây có lỗi thì đặt lại DB cũ
  rollback() {
    echo "LỖI giữa chừng: đặt lại DB cũ" >&2
    drop_wal
    if [ -f "$bak" ]; then mv -f "$bak" "$db"; fi
    "$sc" start "$unit" || true
  }
  trap 'rollback; cleanup' ERR
  if [ -f "$db" ]; then mv -f "$db" "$bak"; fi
  drop_wal
  if [ -n "$owner" ]; then
    install -m 600 -o "${owner%%:*}" -g "${owner##*:}" "$work" "$db"
  else
    install -m 600 "$work" "$db"
  fi
  start_and_check
  trap - ERR
  echo "restored $env. DB cũ giữ ở $bak (quay lại: restore.sh <host> $env --undo)"
else
  [ -f "$bak" ] || { echo "không có $bak để quay lại" >&2; exit 11; }
  "$sc" stop "$unit"
  drop_wal
  mv -f "$bak" "$db"
  [ -z "$owner" ] || chown "$owner" "$db" # bản giữ từ trước khi đổi user vẫn mở được
  start_and_check
  echo "undo $env: đã quay về DB trước lần restore"
fi
REMOTE_EOF

remote_root() {
  local script=$1 args="" a fwd="" v
  shift
  for a in "$@"; do args+=" $(printf '%q' "$a")"; done
  for v in RESTORE_DATA_DIR RESTORE_SYSTEMCTL RESTORE_SLEEP; do
    [ -z "${!v:-}" ] || fwd+=" $v=$(printf '%q' "${!v}")"
  done
  if [ -n "${RESTORE_OWNER+x}" ]; then fwd+=" RESTORE_OWNER=$(printf '%q' "$RESTORE_OWNER")"; fi
  if [ "$SUDO_PW_GIVEN" = 1 ]; then
    sudo_ssh "$HOST" "env$fwd bash -c $(printf '%q' "$script") _$args" < /dev/null
  else
    # shellcheck disable=SC2086
    $SSH -t "$HOST" "sudo env$fwd bash -c $(printf '%q' "$script") _$args"
  fi
}

confirm_prod() {
  [ "$ENV_NAME" = prod ] || return 0
  echo "Bạn sắp thay DB của PROD (dữ liệu user thật). Mọi thứ ghi sau thời điểm backup sẽ mất."
  printf 'Gõ "prod" để xác nhận: '
  local answer=""
  read -r answer || true
  [ "$answer" = prod ] || { echo "không xác nhận, dừng (chưa đụng gì)." >&2; exit 1; }
}

smoke() {
  if ! "$SMOKE_SH" "$URL"; then
    echo >&2
    echo "smoke FAILED sau restore. Quay lại: $0 $HOST $ENV_NAME --undo" >&2
    echo "Log: ssh $HOST journalctl -u pokepoke-backend@$ENV_NAME -n 50 --no-pager" >&2
    exit 1
  fi
}

if [ "$ARG" = "--undo" ]; then
  confirm_prod
  remote_root "$REMOTE" "$ENV_NAME" undo ""
  smoke
  exit 0
fi

FILE=$ARG
[ -f "$FILE" ] || { echo "không thấy file $FILE" >&2; exit 2; }
case "$FILE" in *.db.gz) ;; *) echo "file phải là *.db.gz (bản backup do pokepoke-backup tạo)" >&2; exit 2 ;; esac
gunzip -t "$FILE" || { echo "$FILE không phải gzip hợp lệ" >&2; exit 1; }

confirm_prod
TMP_REMOTE="/tmp/pokepoke-restore-$ENV_NAME.db.gz"
echo "đưa $(basename "$FILE") lên $HOST:$TMP_REMOTE"
$SCP "$FILE" "$HOST:$TMP_REMOTE"
remote_root "$REMOTE" "$ENV_NAME" restore "$TMP_REMOTE"
smoke
echo "restore $ENV_NAME xong."
