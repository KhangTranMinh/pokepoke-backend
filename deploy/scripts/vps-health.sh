#!/usr/bin/env bash
# Kiểm sức khỏe VPS rồi báo healthchecks.io (D17, docs/ops/deploy.md §9b, runbook §8). bootstrap.sh cài thành
# /usr/local/bin/pokepoke-vps-health; systemd timer pokepoke-vps-health chạy 15 phút một lần bằng user tạm không đặc
# quyền (DynamicUser). Chạy tay trên VPS:
#   sudo pokepoke-vps-health                   kiểm ngay và ping
#   sudo pokepoke-vps-health --simulate-fail   thêm một lỗi giả để diễn tập cảnh báo
#
# Lỗi khi: đĩa / > 80%, swap dùng > 50%, chứng chỉ TLS của một tên miền còn < 14 ngày (hoặc không lấy được), có
# /var/run/reboot-required, một pokepoke-backend@<env> không active, /health/ready của một env không 200.
# Tất cả ổn -> ping success; có lỗi -> ping /fail kèm danh sách. Nội dung gửi đi không có bí mật. Thoát 0 / 1 / 2.
#
# URL ping: biến HC_VPS_HEALTH_URL (systemd nạp từ /etc/pokepoke/monitoring.env), chạy tay thì đọc thẳng file đó.
# Không có URL thì chỉ kiểm và in ra.
# Biến (chỉ để test): MONITORING_ENV, REBOOT_FLAG, PING_CURL.
set -uo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
LIB=$HERE
[ -f "$LIB/lib-ping.sh" ] || LIB=/usr/local/lib/pokepoke
# shellcheck source=/dev/null
. "$LIB/lib-ping.sh"

MONITORING_ENV=${MONITORING_ENV:-/etc/pokepoke/monitoring.env}
REBOOT_FLAG=${REBOOT_FLAG:-/var/run/reboot-required}
DISK_MAX=80
SWAP_MAX=50
CERT_DAYS=14
# env:cổng, khớp ADDR trong deploy/config/env/<env>.env.example (deploy/test/run.sh kiểm)
ENV_PORTS="dev:8081 qa:8082 prod:8083"

PROBLEMS=""
SUMMARY=""
problem() {
  PROBLEMS="$PROBLEMS$1
"
}

SIMULATE=0
case "${1:-}" in
  "") ;;
  --simulate-fail) SIMULATE=1 ;;
  *)
    echo "usage: $0 [--simulate-fail]" >&2
    exit 2
    ;;
esac

disk=$(df -P / 2> /dev/null | awk 'NR == 2 {sub("%", "", $5); print $5}')
if [[ $disk =~ ^[0-9]+$ ]]; then
  [ "$disk" -le "$DISK_MAX" ] || problem "đĩa / đã dùng $disk% (ngưỡng $DISK_MAX%)"
  SUMMARY="disk $disk%"
else
  problem "không đọc được dung lượng đĩa (df)"
fi

# phần trăm swap đang dùng; máy không có swap thì 0
swap=$(free -b 2> /dev/null | awk '$1 == "Swap:" {print ($2 > 0 ? int($3 * 100 / $2) : 0)}')
if [[ $swap =~ ^[0-9]+$ ]]; then
  [ "$swap" -le "$SWAP_MAX" ] || problem "swap đang dùng $swap% (ngưỡng $SWAP_MAX%)"
  SUMMARY="$SUMMARY, swap $swap%"
else
  problem "không đọc được swap (free)"
fi

with_timeout() { if command -v timeout > /dev/null; then timeout 20 "$@"; else "$@"; fi; }

for pair in $ENV_PORTS; do
  env=${pair%:*}
  port=${pair#*:}

  if ! name=$("$LIB/env-url.sh" "$env" --host); then
    problem "$env: không lấy được tên miền (env-url.sh)"
  else
    pem=$(with_timeout openssl s_client -connect "$name:443" -servername "$name" < /dev/null 2> /dev/null)
    if [[ $pem != *"BEGIN CERTIFICATE"* ]]; then
      problem "$name: không lấy được chứng chỉ TLS"
    elif ! printf '%s\n' "$pem" | openssl x509 -noout -checkend $((CERT_DAYS * 86400)) > /dev/null 2>&1; then
      problem "$name: chứng chỉ TLS còn dưới $CERT_DAYS ngày"
    fi
  fi

  # Dưới DynamicUser của timer, systemctl không hỏi được systemd (in rỗng): khi đó bỏ qua, /health/ready bên dưới đã
  # bắt được backend chết. Chỉ báo lỗi khi systemctl trả về một trạng thái thật khác active.
  state=$(systemctl is-active "pokepoke-backend@$env" 2> /dev/null)
  [ -z "$state" ] || [ "$state" = active ] || problem "pokepoke-backend@$env không active ($state)"

  # thử lại khi từ chối kết nối: deploy đang restart service
  curl -fsS -o /dev/null -m 10 --retry 2 --retry-delay 5 --retry-connrefused "http://127.0.0.1:$port/health/ready" 2> /dev/null ||
    problem "$env: /health/ready không trả 200 (cổng $port)"
done

[ ! -e "$REBOOT_FLAG" ] || problem "cần reboot (/var/run/reboot-required)"
[ "$SIMULATE" = 0 ] || problem "lỗi GIẢ để diễn tập (--simulate-fail)"

URL=${HC_VPS_HEALTH_URL:-}
hc_valid "$URL" || URL=$(hc_url "$MONITORING_ENV" HC_VPS_HEALTH_URL) || URL=""
[ -n "$URL" ] || echo "vps-health: không có HC_VPS_HEALTH_URL, chỉ kiểm, không ping"

if [ -z "$PROBLEMS" ]; then
  body="OK: $SUMMARY; cert, dịch vụ, /health/ready của dev qa prod ổn"
  echo "vps-health: $body"
  hc_ping "$URL" "" "$body"
  exit 0
fi
body="LỖI ($SUMMARY):
$PROBLEMS"
printf 'vps-health: %s' "$body"
hc_ping "$URL" /fail "$body"
exit 1
