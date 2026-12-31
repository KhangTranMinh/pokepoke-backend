#!/usr/bin/env bash
# Backup hằng ngày DB prod (docs/deploy.md §9). Chạy trên VPS bằng root (cron 03:00 UTC):
#   /usr/local/bin/pokepoke-backup
#
# - Dùng `.backup` của SQLite: chép nhất quán trong khi backend vẫn chạy (cp file .db lúc đang ghi có thể hỏng).
# - Chạy sqlite3 bằng user sở hữu thư mục DB (pokepoke-prod, D23; không bằng root) để không tạo file -wal / -shm thuộc root trong thư mục DB.
# - Bản chép phải qua `PRAGMA integrity_check` = ok mới được giữ; xong thì nén, chgrp deploy, 640 (để Mac kéo về bằng user deploy).
# - Giữ 14 ngày.
# - Backup xong thì ghi file trạng thái (JSON, không có bí mật, 0644, ghi tạm rồi mv) cho dashboard /admin: user của backend
#   không đọc được BACKUP_DIR. Ghi trạng thái lỗi chỉ cảnh báo, không làm backup thất bại.
# - (D17) Ping healthchecks.io: /start khi bắt đầu, success khi xong, /fail kèm tên bước khi lỗi. URL ở
#   /etc/pokepoke/monitoring.env (HC_BACKUP_URL); không có thì bỏ qua. Ping lỗi không làm backup thất bại.
#
# Biến môi trường (chỉ để thử local / test; trên VPS dùng mặc định):
#   BACKUP_DB       đường dẫn DB     (mặc định /var/lib/pokepoke/prod/pokepoke.db)
#   BACKUP_DIR      thư mục đích     (mặc định /var/backups/pokepoke)
#   BACKUP_RUN_AS   user chạy sqlite3 (mặc định: chủ thư mục của BACKUP_DB; rỗng = chạy thẳng bằng user hiện tại)
#   BACKUP_GROUP    group của file đích (mặc định deploy; rỗng = bỏ qua chgrp)
#   BACKUP_KEEP_DAYS số ngày giữ     (mặc định 14)
#   BACKUP_STATUS_FILE file trạng thái (mặc định /var/lib/pokepoke/backup-status.json; rỗng = không ghi)
#   MONITORING_ENV  file chứa HC_BACKUP_URL (mặc định /etc/pokepoke/monitoring.env)
set -euo pipefail

DB=${BACKUP_DB:-/var/lib/pokepoke/prod/pokepoke.db}
DIR=${BACKUP_DIR:-/var/backups/pokepoke}
# theo chủ thư mục DB, không ghi cứng: đúng cả trước / sau khi chuyển user (D23) và sau rollback
db_owner() {
  local d o
  d=$(dirname "$DB")
  o=$(stat -c %U "$d" 2> /dev/null || stat -f %Su "$d" 2> /dev/null) || o=""
  case "$o" in "" | root) echo pokepoke-prod ;; *) echo "$o" ;; esac
}
RUN_AS=${BACKUP_RUN_AS-$(db_owner)}
GROUP=${BACKUP_GROUP-deploy}
KEEP_DAYS=${BACKUP_KEEP_DAYS:-14}
STATUS=${BACKUP_STATUS_FILE-/var/lib/pokepoke/backup-status.json}

stamp=$(date -u +%F)
final="$DIR/prod-$stamp.db.gz"
tmpdir=$(dirname "$DB")
tmp="$tmpdir/.backup-$stamp.$$.db"

MONITORING_ENV=${MONITORING_ENV:-/etc/pokepoke/monitoring.env}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
HC=""
for lib in "$HERE/lib-ping.sh" /usr/local/lib/pokepoke/lib-ping.sh; do
  [ -f "$lib" ] || continue
  # shellcheck source=/dev/null
  . "$lib"
  HC=$(hc_url "$MONITORING_ENV" HC_BACKUP_URL) || HC=""
  break
done
[ -n "$HC" ] || echo "backup: không có HC_BACKUP_URL, không ping healthchecks.io"
ping_hc() { [ -z "$HC" ] || hc_ping "$HC" "$@"; }
STEP=start

as_runner() {
  if [ -n "$RUN_AS" ]; then runuser -u "$RUN_AS" -- "$@"; else "$@"; fi
}

cleanup() {
  local rc=$?
  rm -f "$tmp" ${STATUS:+"$STATUS.tmp.$$"}
  [ "$rc" = 0 ] || ping_hc /fail "backup lỗi ở bước: $STEP (mã $rc)"
}
trap cleanup EXIT
ping_hc /start

STEP="kiểm file DB"

[ -f "$DB" ] || { echo "backup: database $DB not found" >&2; exit 1; }
mkdir -p "$DIR"

STEP="sqlite .backup"
as_runner sqlite3 "$DB" ".timeout 10000" ".backup '$tmp'"
STEP="integrity_check"
check=$(as_runner sqlite3 "$tmp" "PRAGMA integrity_check;")
if [ "$check" != "ok" ]; then
  echo "backup: integrity_check of the copy failed: $check" >&2
  exit 1
fi

STEP="nén / đặt quyền / dọn bản cũ"
gzip -c "$tmp" > "$final.partial"
mv -f "$final.partial" "$final"
if [ -n "$GROUP" ]; then chgrp "$GROUP" "$final"; fi
chmod 640 "$final"
find "$DIR" -name 'prod-*.db.gz' -mtime +"$KEEP_DAYS" -delete
echo "backup: wrote $final ($(wc -c < "$final") bytes)"

# Tên file và kích thước / thời điểm: không có gì bí mật. Đọc bởi backend (BACKUP_STATUS_FILE).
write_status() {
  local size
  size=$(wc -c < "$final" | tr -d ' ') &&
    printf '{"file":"%s","sizeBytes":%s,"finishedAt":"%s","finishedAtEpoch":%s,"integrity":"ok"}\n' \
      "${final##*/}" "$size" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$(date -u +%s)" > "$STATUS.tmp.$$" &&
    chmod 644 "$STATUS.tmp.$$" &&
    mv -f "$STATUS.tmp.$$" "$STATUS"
}
if [ -n "$STATUS" ]; then
  write_status || echo "backup: WARNING could not write status file $STATUS" >&2
fi
ping_hc "" "backup OK: ${final##*/}"
