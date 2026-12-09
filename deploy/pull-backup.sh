#!/usr/bin/env bash
# Kéo backup DB prod từ VPS về Mac (docs/deploy.md §9). Chạy trên Mac, mỗi tuần hoặc sau khi cần.
#   deploy/pull-backup.sh
# Biến: SSH_HOST (mặc định pokepoke), LOCAL_DIR (mặc định ~/pokepoke-backups)
# Không xóa gì ở Mac (không --delete): bản cũ trên VPS bị dọn sau 14 ngày nhưng bản ở Mac được giữ.
# Cuối script kiểm bản mới nhất: gunzip -t và (nếu có sqlite3) PRAGMA integrity_check.
set -euo pipefail

HOST=${SSH_HOST:-pokepoke}
LOCAL=${LOCAL_DIR:-$HOME/pokepoke-backups}

mkdir -p "$LOCAL"
chmod 700 "$LOCAL"   # chứa dữ liệu user thật

rsync -av --include='prod-*.db.gz' --exclude='*' "$HOST:/var/backups/pokepoke/" "$LOCAL/"

# shellcheck disable=SC2012
latest=$(ls -1 "$LOCAL"/prod-*.db.gz 2>/dev/null | sort | tail -n 1 || true)
[ -n "$latest" ] || { echo "pull-backup: no prod-*.db.gz in $LOCAL" >&2; exit 1; }
gunzip -t "$latest"
if command -v sqlite3 > /dev/null; then
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  gunzip -c "$latest" > "$tmp/check.db"
  res=$(sqlite3 "$tmp/check.db" "PRAGMA integrity_check;")
  [ "$res" = "ok" ] || { echo "pull-backup: integrity_check of $latest: $res" >&2; exit 1; }
  echo "pull-backup: latest $(basename "$latest") OK (integrity_check ok, users: $(sqlite3 "$tmp/check.db" 'SELECT count(*) FROM users;' 2>/dev/null || echo '?'))"
else
  echo "pull-backup: latest $(basename "$latest") OK (gzip valid; sqlite3 not installed, integrity not checked)"
fi
