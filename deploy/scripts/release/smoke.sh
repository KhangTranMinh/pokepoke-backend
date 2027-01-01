#!/usr/bin/env bash
# Smoke test sau deploy (docs/ops/deploy.md §8.2). Dùng: deploy/scripts/release/smoke.sh <base-url>
# Thoát mã != 0 nếu có bước sai. Task sau thêm bước mới bằng cách gọi thêm
# `check ...` / hàm riêng ở phần "CHECKS" cuối file.
set -euo pipefail

if [ $# -ne 1 ]; then
  echo "usage: $0 <base-url>   (vd. https://dev.pokepoke-khang.duckdns.org)" >&2
  exit 2
fi
BASE=${1%/}

# SMOKE_RESOLVE_IP (provision.sh): gọi thẳng VPS đó, không theo cache DNS của Mac (lúc vừa đổi VPS có thể còn IP cũ).
if [ -n "${SMOKE_RESOLVE_IP:-}" ]; then
  smoke_host=${BASE#*://}
  smoke_host=${smoke_host%%[/:]*}
  curl() { command curl --resolve "$smoke_host:443:$SMOKE_RESOLVE_IP" "$@"; }
fi

# Restart mất ~1 s nên thử lại vài lần: SMOKE_TRIES lần, cách nhau SMOKE_SLEEP giây.
TRIES=${SMOKE_TRIES:-15}
SLEEP=${SMOKE_SLEEP:-2}

fail=0

# Lần sync catalog đầu sau deploy mới mất vài giây (PokeAPI): /health/ready và list
# được chờ lâu hơn: SMOKE_SYNC_TRIES lần (mặc định 60 x 2 s = 2 phút).
SYNC_TRIES=${SMOKE_SYNC_TRIES:-60}

# check <tên> <đường dẫn> <status mong đợi> [số lần thử]: GET, thử lại tới khi đúng status.
check() {
  local name=$1 path=$2 want=$3 tries=${4:-$TRIES} got="" i
  for ((i = 1; i <= tries; i++)); do
    got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$BASE$path" 2>/dev/null || true)
    if [ "$got" = "$want" ]; then
      echo "ok   $name: GET $path -> $got"
      return 0
    fi
    sleep "$SLEEP"
  done
  echo "FAIL $name: GET $path -> ${got:-no response} (want $want, $tries tries)" >&2
  fail=1
}

# ---- CHECKS (thêm ở cuối) ----
check "liveness" /health/live 200
check "readiness (catalog synced)" /health/ready 200 "$SYNC_TRIES"
check "pokemon list" "/v1/pokemon?limit=1" 200 "$SYNC_TRIES"

# Danh sách có ít nhất 1 item (body `"items":[{...`). Ảnh (`imageUrl`) kiểm từ B06.
list_body=$(curl -sS --max-time 5 "$BASE/v1/pokemon?limit=1" 2>/dev/null || true)
if [[ "$list_body" == *'"items":[{"id":'* ]]; then
  echo "ok   pokemon list has an item"
else
  echo "FAIL pokemon list has no item: ${list_body:0:200}" >&2
  fail=1
fi

# Ảnh: thumbnailUrl của item đầu (placeholder hoặc ảnh thật) phải là URL của server này và tải được (Caddy phục vụ /images).
thumb_url=$(printf '%s' "$list_body" | sed -n 's/.*"thumbnailUrl":"\([^"]*\)".*/\1/p')
if [[ "$thumb_url" == "$BASE/images/"* ]]; then
  check "image (thumbnailUrl)" "${thumb_url#"$BASE"}" 200
else
  echo "FAIL thumbnailUrl is not under $BASE/images/: '${thumb_url:0:200}'" >&2
  fail=1
fi

# Detail: tải theo yêu cầu nếu warmup chưa tới id 1 (3 lời gọi PokeAPI), nên chờ như sync.
check "pokemon detail" /v1/pokemon/1 200 "$SYNC_TRIES"
detail_body=$(curl -sS --max-time 10 "$BASE/v1/pokemon/1" 2>/dev/null || true)
if [[ "$detail_body" == *'"evolutionChain":'* && "$detail_body" == *'"fetchedAt":"20'* ]]; then
  echo "ok   pokemon detail has evolutionChain and fetchedAt"
else
  echo "FAIL pokemon detail body unexpected: ${detail_body:0:200}" >&2
  fail=1
fi
check "pokemon detail bad id" /v1/pokemon/abc 400

# Search: lỗi gõ vẫn ra pikachu (id 25); q rỗng -> 400.
check "pokemon search" "/v1/pokemon/search?q=pikahcu" 200 "$SYNC_TRIES"
search_body=$(curl -sS --max-time 5 "$BASE/v1/pokemon/search?q=pikahcu" 2>/dev/null || true)
if [[ "$search_body" == *'"name":"pikachu"'* ]]; then
  echo "ok   pokemon search finds pikachu for 'pikahcu'"
else
  echo "FAIL pokemon search: ${search_body:0:200}" >&2
  fail=1
fi
check "pokemon search empty q" "/v1/pokemon/search?q=" 400

# Auth: /v1/me không token -> 401 (rào bảo vệ hoạt động).
check "me without token" /v1/me 401
check "favourites without token" /v1/me/favourites 401
check "credit without token" /v1/me/credit 401
check "credit entries without token" /v1/me/credit/entries 401

# Quiz (B28): không token -> 401 (trước cả cờ tính năng).
check "quizzes without token" "/v1/quizzes/random" 401
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{"optionId":1}' "$BASE/v1/quizzes/1/answer" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   quiz answer without token -> 401"
else
  echo "FAIL quiz answer without token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Chatbot (B31): không token -> 401 (trước cả cờ tính năng).
check "chatbot intro without token" /v1/chatbot/intro 401
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{"messageId":"00000000-0000-4000-8000-000000000001","text":"smoke","context":null}' "$BASE/v1/chatbot" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   chatbot without token -> 401"
else
  echo "FAIL chatbot without token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Kho quà (B32): không token -> 401 (trước cả cờ tính năng).
check "rewards without token" /v1/rewards 401
# Giỏ, checkout, bộ sưu tập (B33): cũng 401.
check "cart without token" /v1/me/cart 401
check "collection without token" /v1/me/rewards 401
for req in "PUT /v1/me/cart/items/1" "DELETE /v1/me/cart/items/1" "POST /v1/me/checkout"; do
  got=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -X "${req% *}" "$BASE${req#* }" 2>/dev/null || true)
  if [ "$got" = "401" ]; then
    echo "ok   $req without token -> 401"
  else
    echo "FAIL $req without token -> ${got:-no response} (want 401)" >&2
    fail=1
  fi
done

# Thanh toán giả lập (B35): API không token -> 401; trang /pay/ với mã sai -> 404 (Caddy chuyển tới backend).
check "products without token" /v1/payments/products 401
check "payment without token" /v1/payments/orders/00000000-0000-4000-8000-000000000001 401
check "transactions without token" /v1/payments/transactions 401
check "payment page with an unknown code" /pay/smoke 404
# Gói (B37): cũng 401.
check "subscription without token" /v1/payments/subscription 401
for path in cancel resume plan-change; do
  got=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 -X POST "$BASE/v1/payments/subscription/$path" 2>/dev/null || true)
  if [ "$got" = "401" ]; then
    echo "ok   subscription $path without token -> 401"
  else
    echo "FAIL subscription $path without token -> ${got:-no response} (want 401)" >&2
    fail=1
  fi
done
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{"requestId":"00000000-0000-4000-8000-000000000001","productId":"credit_100"}' "$BASE/v1/payments/orders" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   create payment without token -> 401"
else
  echo "FAIL create payment without token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Avatar, khung, giao diện, icon (B38): không token -> 401.
check "appearance without token" /v1/me/appearance 401
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X PUT -H 'Content-Type: application/json' \
  -d '{"avatarPokemonId":null,"frameId":null,"themeId":null,"iconId":null}' "$BASE/v1/me/appearance" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   change appearance without token -> 401"
else
  echo "FAIL change appearance without token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Google login: ID token rác -> 401 (không cần mạng ra ngoài; 503 nghĩa là thiếu GOOGLE_CLIENT_IDS).
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{"idToken":"not-a-real-token"}' "$BASE/v1/auth/google" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   google login rejects a garbage idToken -> 401"
else
  echo "FAIL google login with garbage idToken -> ${got:-no response} (want 401; 503 = GOOGLE_CLIENT_IDS missing)" >&2
  fail=1
fi

# Refresh (1e): refresh token rác -> 401.
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{"refreshToken":"not-a-real-token"}' "$BASE/v1/auth/refresh" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   refresh rejects a garbage refresh token -> 401"
else
  echo "FAIL refresh with a garbage token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Heartbeat (1c): một heartbeat mẫu (không token) -> 204; thiếu field -> 400. flavor = env
# suy từ tên miền (env-url.sh), URL khác (local...) thì dev. installationId cố định nên
# lặp lại smoke chỉ ghi đè một hàng.
hb_flavor=dev
for e in qa prod; do
  if [ "$BASE" = "$("$(dirname "${BASH_SOURCE[0]}")/../lib/env-url.sh" "$e")" ]; then hb_flavor=$e; fi
done
hb_body=$(printf '{"installationId":"00000000-0000-4000-8000-000000000001","platform":"android","flavor":"%s","appVersion":"0.0.0","buildNumber":0,"osVersion":"smoke","deviceModel":"smoke","locale":"en","pushEnabled":false}' "$hb_flavor")
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d "$hb_body" "$BASE/v1/heartbeat" 2>/dev/null || true)
if [ "$got" = "204" ]; then
  echo "ok   heartbeat sample -> 204"
else
  echo "FAIL heartbeat sample -> ${got:-no response} (want 204)" >&2
  fail=1
fi
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -d '{}' "$BASE/v1/heartbeat" 2>/dev/null || true)
if [ "$got" = "400" ]; then
  echo "ok   heartbeat with empty body -> 400"
else
  echo "FAIL heartbeat with empty body -> ${got:-no response} (want 400)" >&2
  fail=1
fi

# Features (B25): không cần đăng nhập (api.md §13.1) nên không token -> 200 đủ key; token rác -> 401.
# Không kiểm giá trị bật / tắt: user đổi ở /admin/release/flags.
features_body=$(curl -sS --max-time 5 "$BASE/v1/features" 2>/dev/null || true)
if [[ "$features_body" == '{"features":{'* && "$features_body" == *'"quiz":'* && "$features_body" == *'"credit_balance":'* ]]; then
  echo "ok   features without token lists the flags"
else
  echo "FAIL features without token: ${features_body:0:200}" >&2
  fail=1
fi
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -H 'Authorization: Bearer not-a-real-token' "$BASE/v1/features" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   features rejects a garbage access token -> 401"
else
  echo "FAIL features with a garbage token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Events (B27): không cần đăng nhập (api.md §15.1) nên chỉ kiểm token rác -> 401. Không gửi sự kiện thật:
# cờ đang bật thì nó sẽ nằm trong dữ liệu của môi trường.
got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 -X POST -H 'Content-Type: application/json' \
  -H 'Authorization: Bearer not-a-real-token' -d '{"events":[]}' "$BASE/v1/events" 2>/dev/null || true)
if [ "$got" = "401" ]; then
  echo "ok   events rejects a garbage access token -> 401"
else
  echo "FAIL events with a garbage token -> ${got:-no response} (want 401)" >&2
  fail=1
fi

# Dashboard (1c): không đăng nhập thì /admin* không bao giờ trả 200 (303 về trang đăng nhập khi đã bật,
# 404 khi ADMIN_PASSWORD_HASH rỗng). Không gửi cookie nên không cần mật khẩu.
for admin_path in /admin /admin/operations/devices /admin/monitor/push /admin/monitor/logs /admin/release/flags /admin/money/credit /admin/crm/events /admin/operations/quizzes /admin/operations/chatbot /admin/operations/rewards /admin/money/cards /admin/money/transactions /admin/money/subscriptions /admin/crm/journeys /admin/crm/segments /admin/staff; do
  got=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 5 "$BASE$admin_path" 2>/dev/null || true)
  case "$got" in
    303 | 404) echo "ok   $admin_path without login -> $got (not 200)" ;;
    *)
      echo "FAIL $admin_path without login -> ${got:-no response} (want 303 or 404, never 200)" >&2
      fail=1
      ;;
  esac
done

if [ "$fail" -ne 0 ]; then
  echo "smoke FAILED: $BASE" >&2
  exit 1
fi
echo "smoke OK: $BASE"
