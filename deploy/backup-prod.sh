#!/usr/bin/env bash
# Backup hằng ngày DB prod (docs/deploy.md §9). Chạy trên VPS bằng root (cron 03:00 UTC):
#   /usr/local/bin/pokepoke-backup
#
# - Dùng `.backup` của SQLite: chép nhất quán trong khi backend vẫn chạy (cp file .db lúc đang ghi có thể hỏng).
# - Chạy sqlite3 bằng user pokepoke (không bằng root) để không tạo file -wal / -shm thuộc root trong thư mục DB.
# - Bản chép phải qua `PRAGMA integrity_check` = ok mới được giữ; xong thì nén, chgrp deploy, 640 (để Mac kéo về bằng user deploy).
# - Giữ 14 ngày.
# - Backup xong thì ghi file trạng thái (JSON, không có bí mật, 0644, ghi tạm rồi mv) cho dashboard /admin: user pokepoke
#   không đọc được BACKUP_DIR. Ghi trạng thái lỗi chỉ cảnh báo, không làm backup thất bại.
#
# Biến môi trường (chỉ để thử local / test; trên VPS dùng mặc định):
#   BACKUP_DB       đường dẫn DB     (mặc định /var/lib/pokepoke/prod/pokepoke.db)
#   BACKUP_DIR      thư mục đích     (mặc định /var/backups/pokepoke)
#   BACKUP_RUN_AS   user chạy sqlite3 (mặc định pokepoke; rỗng = chạy thẳng bằng user hiện tại)
#   BACKUP_GROUP    group của file đích (mặc định deploy; rỗng = bỏ qua chgrp)
#   BACKUP_KEEP_DAYS số ngày giữ     (mặc định 14)
#   BACKUP_STATUS_FILE file trạng thái (mặc định /var/lib/pokepoke/backup-status.json; rỗng = không ghi)
set -euo pipefail

DB=${BACKUP_DB:-/var/lib/pokepoke/prod/pokepoke.db}
DIR=${BACKUP_DIR:-/var/backups/pokepoke}
RUN_AS=${BACKUP_RUN_AS-pokepoke}
GROUP=${BACKUP_GROUP-deploy}
KEEP_DAYS=${BACKUP_KEEP_DAYS:-14}
STATUS=${BACKUP_STATUS_FILE-/var/lib/pokepoke/backup-status.json}

stamp=$(date -u +%F)
final="$DIR/prod-$stamp.db.gz"
tmpdir=$(dirname "$DB")
tmp="$tmpdir/.backup-$stamp.$$.db"

as_runner() {
  if [ -n "$RUN_AS" ]; then runuser -u "$RUN_AS" -- "$@"; else "$@"; fi
}

cleanup() { rm -f "$tmp" ${STATUS:+"$STATUS.tmp.$$"}; }
trap cleanup EXIT

[ -f "$DB" ] || { echo "backup: database $DB not found" >&2; exit 1; }
mkdir -p "$DIR"

as_runner sqlite3 "$DB" ".timeout 10000" ".backup '$tmp'"
check=$(as_runner sqlite3 "$tmp" "PRAGMA integrity_check;")
if [ "$check" != "ok" ]; then
  echo "backup: integrity_check of the copy failed: $check" >&2
  exit 1
fi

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
