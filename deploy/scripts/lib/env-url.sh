#!/usr/bin/env bash
# URL công khai của từng môi trường: NƠI DUY NHẤT trong script / workflow khai báo tên miền (docs/ops/deploy.md §2).
#
#   deploy/scripts/lib/env-url.sh <dev|qa|prod>          -> https://<tên miền>
#   deploy/scripts/lib/env-url.sh <dev|qa|prod> --host   -> <tên miền>
#
# Đổi tên miền: sửa file này rồi sửa theo caddy/sites/pokepoke.caddy + config/env/*.env.example (deploy/test/run.sh
# kiểm chúng khớp nhau), trên Mac chạy `secrets.sh set-urls`.
# DuckDNS trả IP của tên cha cho mọi tên con, nên chỉ cần đăng ký DOMAIN; dev. / qa. không cần mục riêng.
set -euo pipefail

DOMAIN=pokepoke-khang.duckdns.org

case "${1:-}" in
  dev | qa) host=$1.$DOMAIN ;;
  prod) host=$DOMAIN ;;
  *) echo "usage: $0 <dev|qa|prod> [--host]" >&2; exit 2 ;;
esac
case "${2:-}" in
  "") echo "https://$host" ;;
  --host) echo "$host" ;;
  *) echo "usage: $0 <dev|qa|prod> [--host]" >&2; exit 2 ;;
esac
