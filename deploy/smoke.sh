#!/usr/bin/env bash
# Smoke test sau deploy (docs/deploy.md §8.2). Dùng: deploy/smoke.sh <base-url>
# Thoát mã != 0 nếu có bước sai. Task sau thêm bước mới bằng cách gọi thêm
# `check ...` / hàm riêng ở phần "CHECKS" cuối file.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <base-url>   (vd. https://pokepoke-dev.duckdns.org)" >&2
  exit 2
fi
BASE=${1%/}

# Restart mất ~1 s nên thử lại vài lần: SMOKE_TRIES lần, cách nhau SMOKE_SLEEP giây.
TRIES=${SMOKE_TRIES:-15}
SLEEP=${SMOKE_SLEEP:-2}

fail=0

# check <tên> <đường dẫn> <status mong đợi>: GET, thử lại tới khi đúng status.
check() {
  local name=$1 path=$2 want=$3 got="" i
  for ((i = 1; i <= TRIES; i++)); do
    got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$BASE$path" 2>/dev/null || true)
    if [ "$got" = "$want" ]; then
      echo "ok   $name: GET $path -> $got"
      return 0
    fi
    sleep "$SLEEP"
  done
  echo "FAIL $name: GET $path -> ${got:-no response} (want $want, $TRIES tries)" >&2
  fail=1
}

# ---- CHECKS (thêm ở cuối) ----
check "liveness" /health/live 200

if [ "$fail" -ne 0 ]; then
  echo "smoke FAILED: $BASE" >&2
  exit 1
fi
echo "smoke OK: $BASE"
