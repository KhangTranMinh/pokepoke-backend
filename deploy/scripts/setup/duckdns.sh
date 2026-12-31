#!/usr/bin/env bash
# Trỏ mọi tên miền DuckDNS (duckdns.env) về một IP rồi chờ DNS công cộng thấy IP mới. Chạy trên Mac.
#
#   deploy/scripts/setup/duckdns.sh <ip> [--no-wait] [--dry-run]
#
# Token đi vào curl qua stdin (`curl -K -`): không nằm trên dòng lệnh, không in ra màn hình.
# Biến (chỉ để test): CURL, DIG, POKEPOKE_SECRETS_DIR, DUCKDNS_TIMEOUT (giây, mặc định 600), DUCKDNS_INTERVAL.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
DIR=${POKEPOKE_SECRETS_DIR:-$HERE/../../../configs/credentials/pokepoke}
CURL=${CURL:-curl}
DIG=${DIG:-dig}
TIMEOUT=${DUCKDNS_TIMEOUT:-600}
INTERVAL=${DUCKDNS_INTERVAL:-10}

usage() {
  echo "usage: $0 <ip> [--no-wait] [--dry-run]" >&2
  exit 2
}
IP=""
WAIT=1
DRY=0
for a in "$@"; do
  case "$a" in
    --no-wait) WAIT=0 ;;
    --dry-run) DRY=1 ;;
    -*) usage ;;
    *) [ -z "$IP" ] || usage; IP=$a ;;
  esac
done
[ -n "$IP" ] || usage
octet='(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])'
[[ $IP =~ ^$octet\.$octet\.$octet\.$octet$ ]] || { echo "LỖI: '$IP' không phải địa chỉ IPv4" >&2; exit 2; }

python3 -I "$HERE/../secrets/secrets-env.py" check "$DIR" "$HERE/../../config/env" duckdns > /dev/null || exit 1
value() { # value <TÊN>: dòng cuối, bỏ nháy và khoảng trắng (check đã kiểm dạng)
  sed -n "s/^[[:space:]]*$1[[:space:]]*=//p" "$DIR/duckdns.env" | tail -n 1 | tr -d " \t\r\"'"
}
domains=$(value DUCKDNS_DOMAINS)
list=$(printf '%s' "$domains" | tr ',' ' ')

if [ "$DRY" = 1 ]; then
  echo "(dry-run) sẽ trỏ $domains (.duckdns.org) về $IP"
  exit 0
fi

echo "DuckDNS: trỏ $domains -> $IP"
body=$(printf 'url = "https://www.duckdns.org/update?domains=%s&token=%s&ip=%s"\n' "$domains" "$(value DUCKDNS_TOKEN)" "$IP" \
  | "$CURL" -sS --max-time 30 -K -) || { echo "LỖI: không gọi được DuckDNS (mạng?)" >&2; exit 1; }
if [ "$body" != OK ]; then
  echo "LỖI: DuckDNS không trả OK (KO = sai token, hoặc tên miền không thuộc tài khoản). Kiểm duckdns.env." >&2
  exit 1
fi
echo "DuckDNS: OK"
[ "$WAIT" = 1 ] || exit 0

printf 'chờ DNS công cộng (8.8.8.8, 1.1.1.1) thấy %s ' "$IP"
start=$SECONDS
while :; do
  pending=""
  for d in $list; do
    for server in 8.8.8.8 1.1.1.1; do
      got=$("$DIG" +short +time=3 +tries=1 "@$server" "$d.duckdns.org" A 2> /dev/null | tail -n 1) || got=""
      [ "$got" = "$IP" ] || pending="$pending $d@$server"
    done
  done
  [ -n "$pending" ] || break
  if [ $((SECONDS - start)) -ge "$TIMEOUT" ]; then
    echo
    echo "LỖI: sau ${TIMEOUT}s vẫn chưa thấy IP mới:$pending. Đợi thêm rồi chạy lại." >&2
    exit 1
  fi
  printf '.'
  sleep "$INTERVAL"
done
echo " xong."
