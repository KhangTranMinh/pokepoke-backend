#!/usr/bin/env bash
# Cài / gỡ / xem trạng thái job launchd kéo backup prod về Mac mỗi ngày. Chạy trên Mac:
#   deploy/scripts/backup/launchd-install.sh              cài (hoặc cài lại) và chạy thử ngay một lần
#   deploy/scripts/backup/launchd-install.sh --status     xem job đã nạp chưa + 10 dòng cuối log
#   deploy/scripts/backup/launchd-install.sh --uninstall  gỡ job
#   deploy/scripts/backup/launchd-install.sh --print      chỉ in plist đã thay đường dẫn (để kiểm / test), không cài
# Log: ~/Library/Logs/pokepoke-pull-backup.log. Chi tiết, cách hoạt động: docs/ops/runbook.md §4.
set -euo pipefail

LABEL=com.pokepoke.pull-backup
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../.." && pwd)
TEMPLATE="$REPO/deploy/config/launchd/$LABEL.plist"
DEST="$HOME/Library/LaunchAgents/$LABEL.plist"
LOG="$HOME/Library/Logs/pokepoke-pull-backup.log"
DOMAIN="gui/$(id -u)"

render() {
  # '|' làm dấu phân cách sed; đường dẫn có '|' hoặc '&' sẽ hỏng (rất hiếm)
  sed -e "s|__REPO__|$REPO|g" -e "s|__HOME__|$HOME|g" "$TEMPLATE"
}

case "${1:-install}" in
  --print) render ;;
  --status)
    if launchctl print "$DOMAIN/$LABEL" > /dev/null 2>&1; then
      echo "job $LABEL: ĐÃ nạp"
      launchctl print "$DOMAIN/$LABEL" | grep -E 'state =|last exit code|runs =' || true
    else
      echo "job $LABEL: CHƯA nạp"
    fi
    echo "--- 10 dòng cuối log ($LOG):"
    tail -n 10 "$LOG" 2> /dev/null || echo "(chưa có log)"
    ;;
  --uninstall)
    launchctl bootout "$DOMAIN/$LABEL" 2> /dev/null || echo "job chưa nạp (bỏ qua bootout)"
    rm -f "$DEST"
    echo "đã gỡ $LABEL (file $DEST). Backup đã kéo về ~/pokepoke-backups/ được giữ nguyên."
    ;;
  install | --install)
    [ -x "$HERE/pull-backup.sh" ] || { echo "không thấy $HERE/pull-backup.sh (chạy được)" >&2; exit 1; }
    mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs"
    render > "$DEST"
    plutil -lint "$DEST"
    # nạp lại sạch: gỡ bản cũ (nếu có) rồi nạp bản mới vào domain GUI của user
    launchctl bootout "$DOMAIN/$LABEL" 2> /dev/null || true
    launchctl bootstrap "$DOMAIN" "$DEST"
    # chạy thử ngay (không đợi 12:00); RunAtLoad cũng đã chạy một lần khi nạp
    launchctl kickstart -k "$DOMAIN/$LABEL"
    echo "đã cài. Xem kết quả sau ~1 phút: deploy/scripts/backup/launchd-install.sh --status"
    ;;
  *)
    echo "usage: $0 [--status | --uninstall | --print]" >&2
    exit 2
    ;;
esac
