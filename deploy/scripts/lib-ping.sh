# shellcheck shell=bash
# Ping healthchecks.io (D17, docs/ops/deploy.md §9b). Dùng chung cho backup-prod.sh, vps-health.sh (trên VPS:
# /usr/local/lib/pokepoke/lib-ping.sh, bootstrap.sh cài) và pull-backup.sh (Mac). Source, không chạy trực tiếp.
#
# URL ping là BÍ MẬT: đi vào curl qua stdin (`-K -`, printf là lệnh sẵn của bash), không lên dòng lệnh / danh sách tiến
# trình / log. Ping lỗi chỉ cảnh báo, KHÔNG BAO GIỜ làm job chính thất bại. Biến PING_CURL chỉ để test.

# hc_valid <url>: đúng dạng URL ping (chỉ ký tự an toàn, nên đặt được trong dấu nháy của file cấu hình curl)
hc_valid() {
  local re='^https://hc-ping\.com/[A-Za-z0-9/_-]+$'
  [[ $1 =~ $re && $1 != *CHANGE_ME* ]]
}

# hc_url <file monitoring.env> <TÊN BIẾN>: in URL; không có file / biến / sai dạng thì thoát 1
hc_url() {
  local v
  [ -r "$1" ] || return 1
  v=$(sed -n "s/^$2=//p" "$1" | tail -n 1)
  v=${v#[\"\']}
  v=${v%[\"\']}
  hc_valid "$v" || return 1
  printf '%s' "$v"
}

# hc_ping <url> <"" | /start | /fail> [nội dung không bí mật]: url rỗng thì không làm gì
hc_ping() {
  [ -n "$1" ] || return 0
  printf 'url = "%s%s"\n' "$1" "$2" |
    "${PING_CURL:-curl}" -fsS -m 10 --retry 3 -o /dev/null --data-raw "${3:-}" -K - > /dev/null 2>&1 ||
    echo "ping: WARNING không gửi được tới healthchecks.io (${2:-success})" >&2
  return 0
}
