#!/usr/bin/env bash
# Kéo backup DB prod từ VPS về Mac (docs/ops/deploy.md §9). Chạy trên Mac: tay, hoặc mỗi ngày bằng launchd (deploy/scripts/backup/launchd-install.sh).
#   deploy/scripts/backup/pull-backup.sh
# Biến: SSH_HOST (mặc định pokepoke), LOCAL_DIR (mặc định ~/pokepoke-backups)
# Không xóa gì ở Mac (không --delete): bản cũ trên VPS bị dọn sau 14 ngày nhưng bản ở Mac được giữ.
# Cuối script kiểm bản mới nhất: gunzip -t và (nếu có sqlite3) PRAGMA integrity_check.
#
# Kiểm "cũ": nếu bản mới nhất (theo ngày trong tên file, UTC) cũ hơn STALE_DAYS ngày (mặc định 2) thì cron trên VPS
# nhiều khả năng đã hỏng: in thông báo rõ và thoát mã 3 (khác 1 = lỗi kéo / hỏng file).
# (D17) Ping healthchecks.io khi xong / khi lỗi nếu có HC_MAC_BACKUP_URL trong configs/credentials/pokepoke/monitoring.env
# (MONITORING_ENV); không có thì bỏ qua và ghi một dòng vào log.
# Biến khác: POKEPOKE_NOTIFY=1 (launchd đặt) thì khi lỗi hiện thông báo macOS; RSYNC (mặc định rsync) và
# PULL_TODAY (YYYY-MM-DD) chỉ để test.
set -euo pipefail

HOST=${SSH_HOST:-pokepoke}
LOCAL=${LOCAL_DIR:-$HOME/pokepoke-backups}
RSYNC=${RSYNC:-rsync}
STALE_DAYS=${STALE_DAYS:-2}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
MONITORING_ENV=${MONITORING_ENV:-$HERE/../../../configs/credentials/pokepoke/monitoring.env}
# shellcheck source=/dev/null
. "$HERE/../lib/lib-ping.sh"
HC=$(hc_url "$MONITORING_ENV" HC_MAC_BACKUP_URL) || HC=""
[ -n "$HC" ] || echo "pull-backup: không có HC_MAC_BACKUP_URL, không ping healthchecks.io"

notify_on_exit() {
  local rc=$?
  if [ "$rc" -eq 0 ]; then
    hc_ping "$HC" "" "pull-backup OK"
  elif [ "$rc" -eq 3 ]; then
    hc_ping "$HC" /fail "pull-backup: bản mới nhất quá cũ (mã 3): cron backup trên VPS?"
  else
    hc_ping "$HC" /fail "pull-backup lỗi (mã $rc), xem log trên Mac"
  fi
  if [ "$rc" -ne 0 ] && [ "${POKEPOKE_NOTIFY:-0}" = 1 ] && command -v osascript > /dev/null; then
    osascript -e "display notification \"pull-backup lỗi (mã $rc), xem ~/Library/Logs/pokepoke-pull-backup.log\" with title \"Poke Poke backup\"" > /dev/null 2>&1 || true
  fi
  [ -z "${tmp:-}" ] || rm -rf "$tmp"
  return "$rc"
}
tmp=""
trap notify_on_exit EXIT

mkdir -p "$LOCAL"
chmod 700 "$LOCAL"   # chứa dữ liệu user thật

# shellcheck disable=SC2086
$RSYNC -av --include='prod-*.db.gz' --exclude='*' "$HOST:/var/backups/pokepoke/" "$LOCAL/"

# shellcheck disable=SC2012
latest=$(ls -1 "$LOCAL"/prod-*.db.gz 2>/dev/null | sort | tail -n 1 || true)
[ -n "$latest" ] || { echo "pull-backup: no prod-*.db.gz in $LOCAL" >&2; exit 1; }
gunzip -t "$latest"
if command -v sqlite3 > /dev/null; then
  tmp=$(mktemp -d)
  gunzip -c "$latest" > "$tmp/check.db"
  res=$(sqlite3 "$tmp/check.db" "PRAGMA integrity_check;")
  [ "$res" = "ok" ] || { echo "pull-backup: integrity_check of $latest: $res" >&2; exit 1; }
  echo "pull-backup: latest $(basename "$latest") OK (integrity_check ok, users: $(sqlite3 "$tmp/check.db" 'SELECT count(*) FROM users;' 2>/dev/null || echo '?'))"
else
  echo "pull-backup: latest $(basename "$latest") OK (gzip valid; sqlite3 not installed, integrity not checked)"
fi

# Bản mới nhất có quá cũ không? So chuỗi ngày YYYY-MM-DD với mốc "hôm nay - STALE_DAYS" (UTC; GNU date rồi BSD date).
today=${PULL_TODAY:-$(date -u +%F)}
if cutoff=$(date -u -d "$today - $STALE_DAYS days" +%F 2>/dev/null); then :
else cutoff=$(date -u -j -v-"${STALE_DAYS}"d -f %F "$today" +%F); fi
name=$(basename "$latest")
latest_day=${name#prod-}
latest_day=${latest_day%.db.gz}
if [[ "$latest_day" < "$cutoff" ]]; then
  echo "pull-backup: STALE: bản mới nhất là $latest_day, cũ hơn $STALE_DAYS ngày so với hôm nay ($today)." >&2
  echo "  Cron backup trên VPS có thể đã hỏng. Kiểm: ssh $HOST 'tail -n 20 /var/log/pokepoke-backup.log; ls -l /var/backups/pokepoke' (docs/ops/runbook.md, mục Xử lý sự cố)." >&2
  exit 3
fi
