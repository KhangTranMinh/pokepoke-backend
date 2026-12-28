# Poke Poke Backend — REST API v1

> Hợp đồng giữa backend và mọi client (Android: repo `pokepoke-android`; iOS: repo `pokepoke-ios`, chỉ chạy simulator; web). Quy ước chung: [plan.md §9](plan.md#9-quy-ước-api-chung). Base URL: dev `https://dev.pokepoke-khang.duckdns.org/`, qa `https://qa.pokepoke-khang.duckdns.org/`, prod `https://pokepoke-khang.duckdns.org/` (README.md §Môi trường); test local: `httptest`. Cột **Phase** cho biết endpoint có từ phase nào; client Phase 1 chỉ dùng endpoint Phase 1.
>
> Header client gửi kèm mọi request: `Accept-Language: en|vi` (ngôn ngữ email OTP), `X-Device-Name: Pixel 9` (hiển thị ở danh sách phiên), `Authorization: Bearer <accessToken>` (khi đã đăng nhập), `X-App-Platform: android|ios` và `X-App-Version: 1.6.0` (§12: server từ chối bản quá cũ bằng `426 update_required`).
>
> Thêm từ Phase 3 (thiếu hoặc sai định dạng: server coi như không có, không báo lỗi):
> - `X-Installation-Id`: UUID, **dùng lại** `installationId` của heartbeat (§11). Gửi mọi request.
> - `X-Session-Id`: UUID của phiên sử dụng (§15.2). Gửi mọi request, trừ khi user tắt theo dõi hành vi.
>
> **Phase 3** (§13–§22) chia đợt 0–5, kế hoạch ở [plan.md §13](plan.md#13-phase-3-quiz-credit-chatbot-kho-quà-thanh-toán-crm). Hợp đồng viết trước để client làm với mock là chính các JSON ở đây. Cần đổi thì **sửa file này trước**, rồi backend và client sửa theo.

## 1. Tổng hợp endpoint

| Method | Path | Auth | Phase | Mô tả |
|---|---|---|---|---|
| GET | `/health/live` · `/health/ready` | – | 1 | Sống · sẵn sàng (DB OK + catalog đã sync) |
| GET | `/v1/app-config?platform` | – | 1 | Phiên bản app tối thiểu / mới nhất (§12) |
| GET | `/v1/pokemon?offset&limit` | – | 1 | Danh sách có ảnh |
| POST | `/v1/heartbeat` | – (Bearer nếu có) | 1c | Client báo đang hoạt động (§11) |
| GET | `/v1/pokemon/{id}` | – | 1 | Detail gộp |
| GET | `/v1/pokemon/search?q&limit` | – | 1 | Tìm gần đúng |
| GET | `/images/artwork/{id}.png`, `/images/thumb/{id}.png`, `/images/placeholder.png` | – | 1 | Ảnh tĩnh (Caddy) |
| POST | `/v1/auth/google` | – | 1 | Đăng nhập Google (ID token) |
| POST | `/v1/auth/refresh` | – (refresh token trong body) | 1e | Đổi refresh token lấy cặp token mới |
| POST | `/v1/auth/logout` | – (refresh token trong body) | 1 (1e: đổi body) | Xóa phiên |
| GET · PATCH · DELETE | `/v1/me` | Bearer | 1 | Xem · sửa `displayName` · xóa tài khoản |
| GET · DELETE | `/v1/me/sessions`, `/v1/me/sessions/{id}` | Bearer | 1 | Phiên đăng nhập |
| GET | `/v1/me/favourites` | Bearer | 1 | Danh sách favourite |
| PUT · DELETE | `/v1/me/favourites/{pokemonId}` | Bearer | 1 | Thêm · xóa (idempotent) |
| POST | `/v1/auth/register` | – | 2 | Đăng ký email + mật khẩu (gửi OTP xác thực) |
| POST | `/v1/auth/email/verify` | – | 2 | Xác thực email bằng OTP → đăng nhập |
| POST | `/v1/auth/login` | – | 2 | Email + mật khẩu |
| POST | `/v1/auth/otp/request` | – | 2 | Gửi OTP (`verify_email` / `login` / `reset_password`) |
| POST | `/v1/auth/otp/verify` | – | 2 | Đăng nhập bằng OTP (`login`) |
| POST | `/v1/auth/mfa` | – | 2 | Bước 2: mã TOTP / mã khôi phục |
| POST | `/v1/auth/password/reset` | – | 2 | Đặt lại mật khẩu bằng OTP |
| PUT | `/v1/me/password` | Bearer | 2 | Đổi / đặt mật khẩu |
| POST | `/v1/me/2fa/totp/setup` · `/v1/me/2fa/totp/enable` | Bearer | 2 | Bật 2FA |
| DELETE | `/v1/me/2fa/totp` | Bearer | 2 | Tắt 2FA |
| POST | `/v1/me/2fa/recovery-codes` | Bearer | 2 | Sinh lại mã khôi phục |
| GET | `/v1/features` | – (Bearer nếu có) | 3.0 | Tính năng đang bật (§13) |
| GET | `/v1/me/credit` · `/v1/me/credit/entries?cursor&limit` | Bearer | 3.0 | Số dư · lịch sử credit (§14) |
| POST | `/v1/events` | – (Bearer nếu có) | 3.0 | Gửi nhóm sự kiện (§15) |
| GET | `/v1/quizzes/random?limit` | Bearer | 3.1 | Quiz chưa trả lời (§16) |
| POST | `/v1/quizzes/{id}/answer` | Bearer | 3.1 | Trả lời quiz (§16) |
| GET · POST | `/v1/chatbot/intro` · `/v1/chatbot` | Bearer | 3.2 | Mở đầu · hỏi chatbot (§17) |
| GET | `/v1/rewards` | Bearer | 3.3 | Kho quà (§18) |
| GET · PUT · DELETE | `/v1/me/cart` · `/v1/me/cart/items/{rewardId}` | Bearer | 3.3 | Giỏ (§18) |
| POST | `/v1/me/checkout` | Bearer | 3.3 | Đổi quà (§18) |
| GET | `/v1/me/rewards` | Bearer | 3.3 | Bộ sưu tập (§18) |
| GET | `/v1/payments/products` | Bearer | 3.4 | Gói nạp, gói subscription, quyền lợi (§19) |
| POST · GET | `/v1/payments/orders` · `/v1/payments/orders/{id}` | Bearer | 3.4 | Tạo · xem thanh toán (§19) |
| GET | `/v1/payments/subscription` | Bearer | 3.4 | Gói hiện tại (§19) |
| POST | `/v1/payments/subscription/cancel` · `/resume` · `/plan-change` | Bearer | 3.4 | Hủy · nối lại · đổi gói (§19) |
| GET | `/v1/payments/transactions?cursor&limit` | Bearer | 3.4 | Lịch sử giao dịch (§19) |
| GET · PUT | `/v1/me/appearance` | Bearer | 3.4 | Avatar, khung, giao diện, icon (§20) |
| GET · POST | `/v1/me/inapp-messages` · `/v1/me/inapp-messages/{id}/actions` | Bearer | 3.5 | Tin in-app (§21) |
| GET · PUT | `/v1/me/message-preferences` | Bearer | 3.5 | Nhận tin khuyến khích (§21) |
| PUT · DELETE | `/v1/me/devices/{installationId}/push-token` | Bearer | 3.5 | FCM token (§21) |

Dashboard `/admin` (Phase 1c) là trang HTML cho người vận hành, **không** thuộc API của client: plan.md §8b.

Đọc dữ liệu Pokémon **không cần đăng nhập** (người chưa đăng nhập vẫn xem được list / detail / search).

Push notification (Phase 1b) không phải endpoint: server gửi qua FCM tới topic, client chỉ đăng ký topic. Hợp đồng tin: §10.

## 2. Model dùng chung

```jsonc
// PokemonItem: list, search, favourite, cây tiến hóa
{ "id": 25, "name": "pikachu", "imageUrl": "https://pokepoke-khang.duckdns.org/images/artwork/25.png",
  "thumbnailUrl": "https://pokepoke-khang.duckdns.org/images/thumb/25.png", "types": ["electric"] }   // types [] nếu chưa warmup

// User
{ "id": "0190d0f2-...", "email": "ash@example.com", "emailVerified": true, "displayName": "Ash",
  "hasPassword": true, "linkedProviders": ["google"], "twoFactorEnabled": false, "createdAt": "2026-12-01T08:00:00Z" }

// LoginResult: mọi endpoint đăng nhập trả một trong hai dạng (HTTP 200). Phase 1 luôn là "authenticated",
// nhưng client vẫn nên coi status lạ là lỗi (để Phase 2 thêm "mfa_required" không làm app cũ hiểu sai)
{ "status": "authenticated", "session": { /* Session */ }, "user": { /* User */ } }
{ "status": "mfa_required", "mfaToken": "Zk1...", "mfaExpiresAt": "2026-12-01T08:05:00Z", "methods": ["totp", "recovery_code"] }
```

```jsonc
// Session (Phase 1e): cặp token của một phiên đăng nhập (plan.md §7.1)
{ "accessToken": "eyJhbGciOiJIUzI1NiIs...",        // JWT, gửi qua Authorization: Bearer; sống 15 phút
  "accessTokenExpiresAt": "2026-12-22T08:15:00Z",
  "refreshToken": "q8V...",                          // chuỗi ngẫu nhiên, chỉ gửi tới /v1/auth/refresh và /v1/auth/logout
  "refreshTokenExpiresAt": "2027-02-20T08:00:00Z" }  // 60 ngày kể từ lần refresh gần nhất (sliding)
```

Client coi JWT là chuỗi mờ (không cần tự giải mã); dùng `accessTokenExpiresAt` nếu muốn refresh trước khi hết hạn. Từ Phase 1e không còn field `token` / `expiresAt` cũ, và Bearer không nhận refresh token.

## 3. Pokémon

### 3.1. `GET /v1/pokemon?offset=0&limit=20`

`offset` ≥ 0, `limit` 1..100 (mặc định 20); sai → `400 invalid_parameter`.

```json
{ "offset": 0, "limit": 20, "total": 1302,
  "items": [ { "id": 1, "name": "bulbasaur", "imageUrl": "...", "thumbnailUrl": "...", "types": ["grass", "poison"] } ] }
```

Sắp theo thứ tự PokeAPI (vị trí của item = `offset + index`, ổn định giữa các trang). `offset >= total` → `items: []`.

### 3.2. `GET /v1/pokemon/{id}`

```json
{
  "id": 1, "name": "bulbasaur", "imageUrl": "...", "thumbnailUrl": "...",
  "heightDecimeters": 7, "weightHectograms": 69, "baseExperience": 64,
  "types": ["grass", "poison"],
  "abilities": [ { "name": "overgrow", "isHidden": false }, { "name": "chlorophyll", "isHidden": true } ],
  "stats": [ { "name": "hp", "baseValue": 45 }, { "name": "attack", "baseValue": 49 } ],
  "evolutionChain": {
    "pokemon": { "id": 1, "name": "bulbasaur", "imageUrl": "...", "thumbnailUrl": "...", "types": ["grass", "poison"] },
    "condition": null,
    "evolvesTo": [ {
      "pokemon": { "id": 2, "name": "ivysaur", "imageUrl": "...", "thumbnailUrl": "...", "types": ["grass", "poison"] },
      "condition": { "trigger": "level-up", "minLevel": 16, "item": null },
      "evolvesTo": []
    } ]
  },
  "fetchedAt": "2026-12-01T08:00:00Z"
}
```

- `types`, `stats[].name`, `abilities[].name`, `condition.trigger`, `condition.item` là **key PokeAPI** (vd. `special-attack`, `level-up`, `use-item`, `trade`); client tự dịch / định dạng. Key lạ → client hiển thị dạng "khác". `condition` = `evolution_details[0]` của PokeAPI; `null` ở gốc chuỗi.
- Lỗi: `400 invalid_parameter` (id không phải số nguyên dương), `404 pokemon_not_found`, `502 upstream_unavailable`.

### 3.3. `GET /v1/pokemon/search?q=pikahcu&limit=20`

`q` sau chuẩn hóa 1..50 ký tự, `limit` 1..50.

```json
{ "query": "pikahcu", "items": [ { "id": 25, "name": "pikachu", "...": "..." } ] }
```

Không có kết quả → `items: []` (không phải 404). Cách xếp hạng: plan.md §6.

## 4. Auth

Mục 4.1–4.5, 4.7, 4.8 thuộc **Phase 2**.

### 4.1. `POST /v1/auth/register`

```json
{ "email": "ash@example.com", "password": "pikachu-123", "displayName": "Ash" }
```

→ `202 { "otpExpiresAt": "...", "resendAvailableAt": "..." }`. Email đã có cũng trả 202 (plan.md §7.2).
Lỗi: `400 invalid_email` / `invalid_password` / `invalid_display_name`, `429 rate_limited`.

### 4.2. `POST /v1/auth/email/verify`

`{ "email", "code": "483920" }` → `200 LoginResult`. Lỗi: `400 invalid_otp` (sai, kèm `"attemptsLeft"` trong `error`), `400 otp_expired` (hết hạn / hết lượt / đã dùng).

### 4.3. `POST /v1/auth/login`

`{ "email", "password" }` → `200 LoginResult`.
Lỗi: `401 invalid_credentials`, `403 email_not_verified` (đã tự gửi OTP mới; client chuyển sang bước nhập OTP `verify_email`), `429 rate_limited`.

### 4.4. `POST /v1/auth/otp/request`

`{ "email", "purpose": "verify_email" | "login" | "reset_password" }` → luôn `202 { "otpExpiresAt", "resendAvailableAt" }` (không lộ email có tồn tại).
Lỗi: `429 otp_cooldown` (kèm `Retry-After`), `429 rate_limited`.

### 4.5. `POST /v1/auth/otp/verify`

`{ "email", "purpose": "login", "code" }` → `200 LoginResult`. Lỗi: `invalid_otp`, `otp_expired`.

### 4.6. `POST /v1/auth/google` (Phase 1)

`{ "idToken": "eyJ..." }` → `200 LoginResult` (user mới được tạo nếu chưa có, plan.md §7.3).
Lỗi: `401 invalid_google_token` (chữ ký / `aud` / hết hạn / `email_verified = false`), `409 account_conflict` (Phase 1: email đã thuộc user khác không có identity Google này; không nên xảy ra), `429 rate_limited`.

### 4.7. `POST /v1/auth/mfa`

`{ "mfaToken", "code": "123456" }` hoặc `{ "mfaToken", "recoveryCode": "k3f9-2mxq" }` → `200 LoginResult` (`authenticated`, kèm `"recoveryCodesLeft"` khi dùng mã khôi phục).
Lỗi: `400 invalid_mfa_code` (kèm `attemptsLeft`), `401 mfa_token_invalid` (hết hạn / hết lượt → đăng nhập lại từ đầu).

### 4.8. `POST /v1/auth/password/reset`

`{ "email", "code", "newPassword" }` → `200 LoginResult`. Mọi session cũ bị xóa.
Lỗi: `invalid_otp`, `otp_expired`, `invalid_password`.

### 4.9. `POST /v1/auth/logout` (Phase 1; body đổi ở 1e)

`{ "refreshToken": "q8V..." }` → `204`, xóa phiên của refresh token đó (token hiện tại hoặc token ngay trước lần xoay gần nhất) (access token của phiên còn dùng được đến khi hết hạn, tối đa 15 phút; client xóa token cục bộ nên không ảnh hưởng). Token không hợp lệ / thiếu cũng trả `204`. Không cần Bearer (access token hết hạn vẫn logout được).

### 4.10. `POST /v1/auth/refresh` (Phase 1e)

`{ "refreshToken": "q8V..." }` → `200 { "session": { /* Session */ } }` với **refresh token mới** (token cũ hết hiệu lực; xem plan.md §7.1 về cửa sổ 60 giây).
Lỗi: `400 invalid_body` (body không phải JSON hoặc thiếu `refreshToken`), `401 unauthorized` (sai / hết hạn / phiên đã bị xóa / token cũ bị dùng lại sau 60 giây → phiên bị xóa), `429 rate_limited` (chung 10 / phút / IP của `/v1/auth/*`). Gặp `401` → đăng xuất cục bộ.

## 5. Tài khoản (`/v1/me`)

Mọi endpoint (và favourite §6): thiếu / sai access token → `401 unauthorized`; access token hết hạn → `401 token_expired`; cả hai kèm `WWW-Authenticate: Bearer`. User đã bị xóa → `401 unauthorized`.

**Xác minh lại** (`reauth`) dùng cho các thao tác nhạy cảm, một trong các dạng (plan.md §7.6a):

```json
{ "googleIdToken": "eyJ..." }        // Phase 1: ID token MỚI (≤ 5 phút) của chính tài khoản Google đã liên kết
{ "password": "..." }  |  { "totpCode": "123456" }  |  { "emailOtp": "483920" }   // Phase 2
```

Dạng `emailOtp` dành cho user không có mật khẩu: client gọi `otp/request` với `purpose: "login"` trước. Sai / không thuộc user / quá cũ → `403 reauth_failed`.

| Endpoint | Phase | Body | Kết quả |
|---|---|---|---|
| `GET /v1/me` | 1 | – | `200 User` |
| `PATCH /v1/me` | 1 | `{ "displayName" }` (1..50 ký tự sau trim) | `200 User`. Sai → `400 invalid_display_name` |
| `DELETE /v1/me` | 1 | `{ "reauth": {...} }` | `204`, xóa user + session + favourite |
| `GET /v1/me/sessions` | 1 | – | `200 { "items": [ { "id", "deviceName", "createdAt", "lastUsedAt", "current": true } ] }` |
| `DELETE /v1/me/sessions/{id}` | 1 | – | `204` (xóa phiên hiện tại = logout; phiên hiện tại xác định theo claim `sid` của access token, 1e). Phiên của user khác / không có → `404 not_found` |
| `PUT /v1/me/password` | 2 | `{ "newPassword", "reauth": {...} }` | `204`, xóa mọi session **khác** phiên hiện tại. User chưa có mật khẩu (chỉ Google) dùng `reauth.emailOtp` |
| `POST /v1/me/2fa/totp/setup` | 2 | `{ "reauth": {...} }` | `200 { "secret": "JBSWY3DP...", "otpauthUri": "otpauth://totp/..." }`. Đã bật → `409 two_factor_already_enabled` |
| `POST /v1/me/2fa/totp/enable` | 2 | `{ "code" }` | `200 { "recoveryCodes": ["k3f9-2mxq", ... 10 mã] }`, chỉ trả một lần. Sai mã → `400 invalid_mfa_code`; chưa setup → `409 two_factor_not_set_up` |
| `DELETE /v1/me/2fa/totp` | 2 | `{ "code" }` hoặc `{ "recoveryCode" }` | `204` |
| `POST /v1/me/2fa/recovery-codes` | 2 | `{ "code" }` | `200 { "recoveryCodes": [...] }`, mã cũ hết hiệu lực |

## 6. Favourite (Phase 1)

- `GET /v1/me/favourites` → `200 { "items": [ { "pokemon": { /* PokemonItem */ }, "addedAt": "..." } ] }`, mới nhất trước, không phân trang.
- `PUT /v1/me/favourites/{pokemonId}` → `204` (có rồi vẫn `204`, giữ `addedAt`). Lỗi: `404 pokemon_not_found`, `409 favourite_limit_reached`.
- `DELETE /v1/me/favourites/{pokemonId}` → `204` (không có vẫn `204`).

## 7. Lỗi

```json
{ "error": { "code": "invalid_otp", "message": "OTP is incorrect", "requestId": "7f3a...", "attemptsLeft": 3 } }
```

| HTTP | `code` |
|---|---|
| 400 | `invalid_parameter`, `invalid_body`, `invalid_email`, `invalid_password`, `invalid_display_name`, `invalid_otp`, `otp_expired`, `invalid_mfa_code` |
| 401 | `unauthorized`, `token_expired` (1e), `invalid_google_token`; (P2) `invalid_credentials`, `mfa_token_invalid` |
| 403 | `reauth_failed`; (P2) `email_not_verified`; (P3) `feature_disabled`, `plan_required` |
| 404 | `pokemon_not_found`, `not_found` |
| 409 | `favourite_limit_reached`, `account_conflict`; (P2) `two_factor_already_enabled`, `two_factor_not_set_up`; (P3) `insufficient_credit`, `quiz_already_answered`, `quiz_daily_limit`, `reward_out_of_stock`, `reward_unavailable`, `reward_owned`, `price_changed`, `cart_full`, `subscription_exists`, `no_active_subscription`, `payment_required` |
| 413 | `payload_too_large` |
| 426 | `update_required` (mọi endpoint trừ ngoại lệ ở §12.2; kèm `minVersion`, `updateUrl`) |
| 429 | `rate_limited` (kèm `Retry-After`); (P2) `otp_cooldown` |
| 500 | `internal_error` (không lộ chi tiết) |
| 502 | `upstream_unavailable` |
| 503 | `not_ready` |

Field phụ tùy lỗi: `attemptsLeft` (`invalid_otp`, `invalid_mfa_code`), `fields` (`invalid_body`: danh sách field sai), `minVersion` + `updateUrl` (`update_required`); Phase 3: `feature` (`feature_disabled`), `requiredPlan` (`plan_required`), `balance` + `required` (`insufficient_credit`), `resetsAt` (`quiz_daily_limit`), `rewardIds` (các lỗi `reward_*` của §18.2 / §18.3, `price_changed`).

## 8. Ghi chú cho client

- **Session (Phase 1e)**: lưu `accessToken` và `refreshToken` ở nơi lưu trữ an toàn của nền tảng (Android Keystore / EncryptedStorage, iOS Keychain; web: bộ nhớ hoặc storage của trình duyệt, xem plan.md §7.8). Gửi `Authorization: Bearer <accessToken>`.
  - Gặp `401 token_expired` → gọi `POST /v1/auth/refresh` **một lần**, lưu cặp token mới (ghi đè cả refresh token), gửi lại request. Refresh trả `401` → xóa session cục bộ, coi như đã đăng xuất.
  - Gặp `401 unauthorized` → xóa session cục bộ, coi như đã đăng xuất.
  - **Chỉ một luồng refresh tại một thời điểm** (mutex / single-flight): nhiều request cùng gặp `token_expired` thì đợi chung một lần refresh. Gửi một refresh token cũ sau khi đã xoay hơn 60 giây làm server **xóa phiên** (plan.md §7.1).
  - (Tùy chọn) refresh trước khi `accessTokenExpiresAt` tới khoảng 1 phút để tránh một lần 401.
- **Đăng nhập nhiều bước (Phase 2)**: mọi endpoint trả `LoginResult` phải xử lý cả `authenticated` lẫn `mfa_required` (→ màn nhập mã TOTP / mã khôi phục → `POST /v1/auth/mfa`). Phase 1 chỉ có `authenticated`; `status` khác → coi như lỗi.
- **Luồng màn hình tối thiểu (đủ Phase 2)**: chọn cách đăng nhập (Google / email + mật khẩu / mã qua email) → đăng ký → nhập OTP (đếm ngược theo `resendAvailableAt`) → nhập mã 2FA; quên mật khẩu; phần Bảo mật (bật / tắt 2FA, mã khôi phục, phiên đăng nhập, đổi mật khẩu, xóa tài khoản).
- **Google**: lấy ID token bằng SDK của nền tảng (Android: Credential Manager + Sign in with Google, dùng **Web client ID**; iOS: Google Sign-In SDK với iOS client ID; web: Google Identity Services với Web client ID). Client ID nào dùng thì phải có trong `GOOGLE_CLIENT_IDS` của server. Android còn phải đăng ký Android client ID (package + SHA-1) cho mỗi package name / keystore.
- **2FA setup**: hiển thị QR từ `otpauthUri`, nút mở app authenticator (mở thẳng URI `otpauth://`), cho copy `secret`. Mã khôi phục chỉ trả một lần, nên bắt người dùng xác nhận đã lưu.
- **Lỗi**: hiển thị theo `error.code` (bảng §7) bằng text đã dịch của client; không hiển thị `error.message`. `attemptsLeft` dùng để báo số lần còn lại.
- **Phiên bản app (§12)**: gắn `X-App-Platform` và `X-App-Version` vào **mọi** request ở một chỗ (Android: interceptor của OkHttp; iOS: `httpAdditionalHeaders` của `URLSessionConfiguration`), kể cả refresh và heartbeat (heartbeat không bao giờ nhận `426`). Lúc khởi động gọi `GET /v1/app-config` (không chặn UI; lỗi thì bỏ qua). Phiên bản đang chạy < `minVersion`, hoặc bất kỳ request nào trả `426 update_required` → màn "Vui lòng cập nhật" chặn toàn app, nút mở `updateUrl` (không có URL thì chỉ hiện thông báo). Không xóa session, không retry. Phiên bản đang chạy < `latestVersion` → banner "Có bản mới", bỏ qua được.
- **Ảnh**: URL tuyệt đối, luôn thuộc server này, có thể cache lâu (nội dung ở một URL không bao giờ đổi). Dùng `thumbnailUrl` cho list, `imageUrl` cho detail. Ảnh chưa sẵn sàng thì URL là `/images/placeholder.png`; khi có ảnh thật, URL đổi theo, nên client không cần xử lý gì thêm.
- **Favourite**: PUT / DELETE idempotent, nên có thể cập nhật UI lạc quan rồi gọi API; lỗi thì hoàn tác.

## 9. Gợi ý tích hợp Android (Phase 1)

Không phải task của backend; repo app tự lập task (Txx) từ danh sách này.

1. **Base URL theo flavor** (`configs/env/config.toml`): `dev` → `https://dev.pokepoke-khang.duckdns.org/`, `qa` và `stg` → `https://qa.pokepoke-khang.duckdns.org/`, `prod` → `https://pokepoke-khang.duckdns.org/`. Mọi môi trường đều HTTPS nên không cần cho phép cleartext.
2. **Dữ liệu Pokémon** (`:business:data`): đổi DTO / API sang §3 (list có sẵn ảnh + types, detail gộp 1 request, search). Bỏ phần tự dựng URL ảnh và 3 request detail. Không còn gọi PokeAPI.
3. **Đăng nhập Google**: Credential Manager + Sign in with Google, `serverClientId` = **Web client ID** của Firebase project tương ứng (dev / qa / stg: `pokepoke2026`; prod: `pokepoke2026-prod`) → `POST /v1/auth/google` → lưu `session.accessToken` + `session.refreshToken` vào secure storage (Phase 1e, §2). Thay login username / password giả hiện tại.
   - Android OAuth client (package + SHA-1) phải được khai báo cho **từng** package: `com.khangtm.pokepoke.dev` (khóa debug, chưa có trong Firebase → tạo Android OAuth client trong project `pokepoke2026`), `.qa`, `.stg` (khóa debug), `com.khangtm.pokepoke` (khóa release + khóa debug cho `prodDebug`; nếu lên Play thì thêm SHA-1 của khóa ký của Google Play).
4. **Session (Phase 1e)**: interceptor OkHttp thêm `Authorization: Bearer <accessToken>`, `Accept-Language`, `X-Device-Name`; `okhttp3.Authenticator` (hoặc interceptor có `Mutex`) xử lý `401 token_expired` theo §8 (refresh một luồng, ghi đè cả hai token, gửi lại request); `401 unauthorized` hoặc refresh lỗi 401 → xóa session cục bộ (luồng logout hiện có). Logout gọi `POST /v1/auth/logout {refreshToken}` rồi xóa cục bộ dù API lỗi. Request refresh / logout không đi qua Authenticator (tránh vòng lặp).
5. **Favourite**: chuyển nguồn sự thật lên server (§6); cập nhật lạc quan rồi hoàn tác khi lỗi; cache cục bộ để hiển thị offline (tùy chọn).
6. **Tab Me**: hiển thị `User` từ `GET /v1/me`; (tùy chọn) danh sách phiên, xóa tài khoản (`reauth.googleIdToken`).
7. **Lỗi**: map `error.code` (§7) sang string trong `:ui:translation` (en + vi).
8. **Push (Phase 1b)**: xem §10 (đăng ký topic theo flavor, dựng notification từ `data`, bấm mở deeplink `pokemon/{id}`).
9. **Heartbeat (Phase 1c)**: xem §11.
10. **Kiểm phiên bản app**: interceptor OkHttp thêm `X-App-Platform: android` + `X-App-Version` (= `versionName`, hậu tố như `-dev` được phép); gọi `GET /v1/app-config?platform=android` lúc khởi động; xử lý `426` theo §8 và §12.

## 10. Push notification: Pokémon ngẫu nhiên (Phase 1b)

Server gửi qua **FCM HTTP v1** tới **topic** (không gửi theo token từng máy, server không lưu token). Client đăng ký topic của mình bằng SDK FCM; người chưa đăng nhập vẫn nhận.

Chỉ Android. iOS không nhận push thật (FCM trên iOS cần APNs key, chỉ có với tài khoản Apple Developer trả phí); app iOS chỉ thử hiển thị / bấm notification bằng payload giả trên simulator, không đăng ký topic.

### 10.1. Topic

Mỗi flavor app một topic, **kể cả** khi nhiều flavor chung một Firebase project hoặc chung một backend env (topic là của cả Firebase project, nên phải có hậu tố để bản dev không nhận tin của qa):

| Flavor app | Firebase project | Topic | Backend env gửi |
|---|---|---|---|
| `dev` | `pokepoke2026` | `random-pokemon-dev` | dev |
| `qa` | `pokepoke2026` | `random-pokemon-qa` | qa |
| `stg` | `pokepoke2026` | `random-pokemon-stg` | qa (stg dùng backend qa) |
| `prod` | `pokepoke2026-prod` | `random-pokemon-prod` | prod |

Chu kỳ gửi cấu hình **riêng cho từng topic** ở server (`PUSH_TOPICS`, plan.md §10): mặc định 12 tiếng, dev có thể đặt 5 phút để thử.

### 10.2. Lịch gửi

- Mốc gửi = `00:00 UTC + k × interval` (12 tiếng: 00:00, 12:00 UTC). `interval` phải chia hết 24 tiếng.
- Mỗi mốc gửi **đúng một** tin cho mỗi topic. Server restart / deploy không gửi trùng; lỡ mốc quá `min(interval / 2, 15 phút)` thì bỏ, chờ mốc sau (không gửi bù).
- Pokémon chọn ngẫu nhiên trong catalog đang hiển thị (không chọn item đã ẩn), không lặp lại 50 tin gần nhất của cùng topic.

### 10.3. Nội dung tin

Tin **chỉ có `data`** (không có khối `notification`): client tự dựng notification (text đã dịch theo ngôn ngữ app, deeplink theo scheme của flavor). Mọi giá trị là chuỗi (giới hạn của FCM).

```jsonc
// message gửi tới FCM (projects/<FCM_PROJECT_ID>/messages:send)
{ "message": {
    "topic": "random-pokemon-prod",
    "data": {
      "type": "random_pokemon",
      "pokemonId": "25",
      "pokemonName": "pikachu",                                              // như `name` của PokemonItem (§2): client tự định dạng tên hiển thị
      "imageUrl": "https://pokepoke-khang.duckdns.org/images/thumb/25.png",   // thumbnailUrl của PokemonItem; có thể là placeholder
      "slotAt": "2026-12-10T06:00:00Z"                                       // mốc gửi (để debug / chống trùng ở client nếu cần)
    },
    "android": { "priority": "HIGH", "ttl": "21600s", "collapse_key": "random_pokemon" }   // ttl = interval của topic
} }
```

- `ttl` = interval: máy offline lâu không nhận tin đã cũ; `collapse_key`: chỉ giữ tin mới nhất khi máy offline.
- Client **bỏ qua** tin có `type` lạ hoặc `pokemonId` không phải số nguyên dương (để sau này thêm loại tin khác không làm app cũ lỗi).
- Bấm notification → mở deeplink `<scheme của flavor>://pokemon/{pokemonId}` (deeplink sẵn có của app: chưa đăng nhập thì qua màn đăng nhập trước).

## 11. Heartbeat của client (Phase 1c)

Client báo "đang hoạt động" để dashboard (plan.md §8b) đếm thiết bị theo nền tảng / flavor / phiên bản. Không bắt buộc đăng nhập.

### 11.1. `POST /v1/heartbeat`

```jsonc
// request (Authorization: Bearer … nếu đã đăng nhập; không có hoặc token sai vẫn nhận, chỉ không gắn user)
{
  "installationId": "4f1c2b9e-7c1d-4a51-9d0e-3b8f0e2a6c11",  // UUID v4 client tự sinh lần đầu chạy, lưu cục bộ; cài lại app → id mới
  "platform": "android",                                      // "android" | "ios"
  "flavor": "dev",                                            // "dev" | "qa" | "stg" | "prod" (iOS: "dev" | "qa" | "prod")
  "appVersion": "1.5.0",                                      // ≤ 32 ký tự
  "buildNumber": 501,                                         // số nguyên ≥ 0 (Android versionCode, iOS CFBundleVersion)
  "osVersion": "16",                                          // ≤ 32 ký tự (Android: Build.VERSION.RELEASE, iOS: "18.2")
  "deviceModel": "Pixel 9",                                   // ≤ 64 ký tự; simulator: tên máy giả lập
  "locale": "vi",                                             // ngôn ngữ app đang dùng: "en" | "vi"
  "pushEnabled": true                                         // đã cho phép hiển thị notification (iOS simulator: theo quyền đã cấp)
}
// response: 204, không body
```

- Lỗi: `400 invalid_body` (thiếu field, sai kiểu, sai giá trị enum, quá dài; kèm `fields`), `429 rate_limited` (chung 120 / phút / IP).
- Bearer sai / hết hạn **không** trả 401 ở endpoint này (heartbeat không được làm app đăng xuất); server bỏ qua token đó.
- Server **không lưu IP**. Một `installationId` là một hàng (ghi đè thông tin mới nhất, giữ `firstSeenAt`); không hoạt động 90 ngày thì bị xóa.

### 11.2. Khi nào gửi

- Mỗi lần app vào **foreground**, nếu lần gửi thành công gần nhất cách đây ≥ **15 phút** (lưu thời điểm cục bộ). Ngoài ra không gửi định kỳ ở nền.
- Ngay sau đăng nhập / đăng xuất / đổi ngôn ngữ / đổi quyền notification: gửi luôn (bỏ qua 15 phút) để dashboard cập nhật.
- Lỗi mạng / 5xx: bỏ qua, lần foreground sau thử lại; không retry dồn dập, không chặn UI.

## 12. Phiên bản app tối thiểu

Khi API đổi không tương thích, server đặt phiên bản tối thiểu để bản app cũ báo người dùng cập nhật thay vì hỏng âm thầm. Cấu hình theo môi trường và nền tảng, **người vận hành sửa trên `/admin/app`** (B24, plan.md §8b; lưu trong DB của môi trường), **có hiệu lực ngay, không cần restart**; response `GET /v1/app-config` có thể còn được cache tới 5 phút.

### 12.1. `GET /v1/app-config?platform=android|ios`

Không cần đăng nhập; rate limit mặc định (120 / phút / IP); `Cache-Control: public, max-age=300`.

```json
{ "platform": "android", "minVersion": "1.6.0", "latestVersion": "1.7.0",
  "updateUrl": "https://play.google.com/store/apps/details?id=com.khangtm.pokepoke" }
```

- `minVersion`: bản thấp hơn bị từ chối; `"0.0.0"` khi chưa cấu hình (không bản nào bị từ chối).
- `latestVersion`, `updateUrl`: `null` khi chưa cấu hình. `updateUrl` luôn là `https://`.
- Thiếu / sai `platform` → `400 invalid_parameter`.

### 12.2. Header và `426 Upgrade Required`

App gửi kèm **mọi** request:

| Header | Giá trị |
|---|---|
| `X-App-Platform` | `android` \| `ios` (chữ thường) |
| `X-App-Version` | `MAJOR.MINOR.PATCH`, được thêm `-hậu_tố` hoặc `+build` (vd. `1.6.0-dev`); tối đa 64 ký tự. Chỉ so ba số: `1.6.0-beta` bằng `1.6.0` |

Cả hai header hợp lệ **và** phiên bản < `minVersion` của nền tảng đó → mọi endpoint (kể cả refresh, logout, path không tồn tại; trừ ngoại lệ bên dưới) trả:

```json
{ "error": { "code": "update_required", "message": "This app version is no longer supported", "requestId": "7f3a...",
             "minVersion": "1.6.0", "updateUrl": "https://play.google.com/store/apps/details?id=com.khangtm.pokepoke" } }
```

- `updateUrl` không có trong body khi chưa cấu hình. Response có `Cache-Control: no-store`.
- Được kiểm **trước** xác thực: access token hết hạn trên bản cũ vẫn nhận `426`, không phải `401`.
- Thiếu hoặc sai định dạng header → đi tiếp như bình thường (bản app phát hành trước khi có header không bị ảnh hưởng; muốn chặn được thì bản phát hành phải gửi header ngay từ bây giờ).
- Không bao giờ chặn: `/health/*`, `/admin*`, `/v1/app-config`, `/v1/heartbeat`, `/images/*`. **Heartbeat không bao giờ nhận `426`** (dashboard vẫn đếm được bản cũ sau khi nâng mức tối thiểu); app biết phải cập nhật qua các request khác và `/v1/app-config`.

## 13. Tính năng bật/tắt (Phase 3, đợt 0)

### 13.1. `GET /v1/features`

```json
{
  "features": {
    "credit_balance": true,
    "event_tracking": true,
    "quiz": false,
    "chatbot": false,
    "rewards": false,
    "collection": false,
    "topup": false,
    "subscription": false,
    "appearance": false,
    "inapp_message": false
  }
}
```

- Luôn trả đủ mọi key đã khai báo trong code của server. `Cache-Control: private, no-store`.
- Không có Bearer: xét theo `X-Installation-Id`. Có Bearer: xét theo user. Bearer sai / hết hạn: `401` như bình thường.
- Kết quả có thể đổi sau khi đăng nhập hoặc đăng xuất.

### 13.2. Thứ tự xét ở server

1. Tắt chung → `false`.
2. Nền tảng không được bật, phiên bản app thấp hơn mức tối thiểu, hoặc thiếu header nền tảng / phiên bản → `false`.
3. User nằm trong danh sách bật riêng → `true`.
4. Tỉ lệ mở: lấy 4 byte đầu (big-endian, không dấu) của `SHA-256("<key>:<user id hoặc installation id>")`, chia lấy dư cho 100. Nhỏ hơn tỉ lệ → `true`. Không có ID nào → chỉ `true` khi tỉ lệ là 100.

### 13.3. Client

- Gọi lúc khởi động, ngay sau đăng nhập / đăng xuất, và khi vào foreground nếu lần thành công gần nhất cách đây từ 5 phút.
- Lưu bản gần nhất. Lỗi mạng: dùng bản đã lưu. Chưa có bản nào: mọi tính năng là tắt.
- Key không có trong response là tắt. Key lạ thì bỏ qua. Không chặn giao diện để chờ.
- Nhận `403 feature_disabled` ở một API do user thao tác: coi tính năng đó là tắt, tải lại `/v1/features`, hiện "Tính năng tạm dừng" và rời màn. Ở API chạy nền (`/v1/events`): chỉ coi là tắt, không hiện gì.

### 13.4. Cờ nào chặn API nào

| Key | API trả `403 feature_disabled` khi tắt |
|---|---|
| `credit_balance` | Không chặn: chỉ ẩn dòng credit trong app |
| `event_tracking` | `POST /v1/events` |
| `quiz` | `/v1/quizzes/*` |
| `chatbot` | `/v1/chatbot*` |
| `rewards` | `/v1/rewards`, `/v1/me/cart*`, `/v1/me/checkout` |
| `collection` | `GET /v1/me/rewards` |
| `topup`, `subscription` | `POST /v1/payments/orders` cho loại sản phẩm tương ứng; `subscription` chặn thêm `plan-change`. `GET /v1/payments/products` trả danh sách rỗng cho loại đang tắt |
| `appearance` | `PUT /v1/me/appearance` |
| `inapp_message` | Không trả 403: `GET /v1/me/inapp-messages` trả rỗng và không gắn `X-InApp-Pending` |

Xem gói hiện tại, hủy / nối lại gia hạn, xem thanh toán và lịch sử giao dịch **không bao giờ bị chặn**: tắt bán không ảnh hưởng gói đã mua.

## 14. Credit (Phase 3, đợt 0)

### 14.1. `GET /v1/me/credit`

```json
{ "balance": 20, "updatedAt": "2026-12-28T08:00:00Z" }
```

Tài khoản chưa có credit được tặng 20 ở lần đầu server đụng tới credit của user đó (endpoint này, quiz, chatbot, đổi quà, nạp), chỉ một lần. Áp dụng cho cả tài khoản có từ trước.

### 14.2. `GET /v1/me/credit/entries?cursor=&limit=20`

`limit` 1..50, mặc định 20. Mới nhất trước.

```json
{
  "items": [
    { "id": 42, "amount": 50, "balanceAfter": 70, "reason": "admin_adjust", "createdAt": "2026-12-28T09:00:00Z" },
    { "id": 17, "amount": 20, "balanceAfter": 20, "reason": "welcome", "createdAt": "2026-12-28T08:00:00Z" }
  ],
  "nextCursor": null
}
```

- `amount` dương là cộng, âm là trừ, không bao giờ bằng 0.
- `nextCursor` là chuỗi mờ, `null` khi hết. Cursor hoặc limit sai → `400 invalid_parameter`. Mọi danh sách có cursor ở Phase 3 theo đúng quy ước này.
- `reason`: `welcome`, `admin_adjust` (đợt 0); `quiz_correct`, `quiz_retry_correct` (1); `chatbot_question` (2); `reward_redeem` (3); `topup`, `refund` (4). **Client gặp giá trị lạ thì hiện "Khác".**
- Không trả ghi chú và tên admin.

### 14.3. Client

- Số dư luôn lấy từ server, không tự cộng trừ. Response có `creditBalance` thì dùng luôn giá trị đó.
- Tải khi mở màn Me và sau thao tác đổi credit mà response không có `creditBalance`.
- Mất mạng: hiện số đã lưu gần nhất kèm dấu hiệu "chưa cập nhật". Xóa khi đăng xuất.

## 15. Sự kiện (Phase 3, đợt 0)

### 15.1. `POST /v1/events`

```json
{
  "events": [
    {
      "id": "7d0b6c1e-2f7e-4a0b-8a53-0c5b1f3f9a10",
      "name": "app_opened",
      "sessionId": "c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33",
      "seq": 1,
      "occurredAt": "2026-12-28T08:00:00.120Z",
      "properties": {}
    },
    {
      "id": "0e9f4b57-9a0c-4b39-b0f7-6d2f7d1c5e21",
      "name": "screen_viewed",
      "sessionId": "c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33",
      "seq": 2,
      "occurredAt": "2026-12-28T08:00:00.480Z",
      "properties": { "screen": "home" }
    }
  ]
}
```

Response `200` cho ví dụ trên: `{ "accepted": 2, "duplicates": 0, "rejected": [] }`. Khi có sự kiện bị từ chối:

```json
{ "accepted": 1, "duplicates": 0, "rejected": [ { "id": "0e9f4b57-9a0c-4b39-b0f7-6d2f7d1c5e21", "reason": "unknown_event" } ] }
```

- Bắt buộc có `X-Installation-Id` hợp lệ, thiếu → `400 invalid_parameter`.
- 1 đến 30 sự kiện mỗi lần, body tối đa 16 KB (quá → `413 payload_too_large` như mọi endpoint). Sai cấu trúc chung → `400 invalid_body`, không ghi sự kiện nào. "Cấu trúc chung" gồm cả vỏ của **từng** sự kiện: `id`, `sessionId` là UUID dạng 36 ký tự; `name` là chuỗi không rỗng; `seq` là số nguyên ≥ 1; `occurredAt` là ISO-8601 có múi giờ; `fields` chỉ chỗ sai đầu tiên (vd. `events[1].seq`).
- `properties`: object; bỏ được khi sự kiện không có thuộc tính. `screen`: chuỗi trong danh sách §15.3; `pokemonId`: số nguyên ≥ 1, tùy chọn. `push_opened`: đúng một trong `topic` (tên topic FCM, `[A-Za-z0-9_.~%-]`, tối đa 64 ký tự) hoặc `messageId` (UUID).
- Thứ tự kiểm: Bearer (`401`) → cờ (`403`) → `X-Installation-Id` (`400`) → body.
- Một sự kiện sai không làm hỏng cả nhóm: nó nằm trong `rejected` (`id` đúng như client gửi). `reason`: `unknown_event`, `invalid_properties` (thiếu, lạ hoặc sai kiểu), `too_old` (quá 7 ngày).
- Trùng `id`: tính vào `duplicates`, không ghi lại.
- `occurredAt` ở tương lai quá 5 phút so với giờ server: server thay bằng giờ nhận.
- **Gắn user:** có Bearer → gắn user đó vào sự kiện và vào các sự kiện chưa có user của **cùng phiên, cùng bản cài**. Không có Bearer nhưng phiên + bản cài đó đã thuộc một user → gắn user đó. Không bao giờ đổi user đã gắn. Phiên + bản cài đã có sự kiện của **hai** user (client sai §15.2) thì sự kiện không Bearer để trống user.
- Bearer sai / hết hạn → `401` như API khác (khác heartbeat): client refresh rồi gửi lại, sự kiện vẫn còn trong hàng chờ.
- Cờ `event_tracking` tắt: `403 feature_disabled`. Client xóa hàng chờ và ngừng ghi cho đến khi cờ bật lại.

### 15.2. Phiên và thứ tự

- Phiên mới khi: khởi động app, vào foreground sau từ 30 phút ở nền, **hoặc sau khi đăng xuất**. Vì vậy một phiên thuộc nhiều nhất một user.
- `seq` bắt đầu từ 1 trong mỗi phiên, tăng 1 mỗi sự kiện.
- "Phiên" ở đây là phiên sử dụng, không liên quan phiên đăng nhập (`/v1/me/sessions`).

### 15.3. Sự kiện client gửi

| `name` | Thuộc tính | Khi nào | Đợt |
|---|---|---|---|
| `app_opened` | – | Bắt đầu phiên mới | 0 |
| `screen_viewed` | `screen` (bắt buộc), `pokemonId` (số, chỉ `details`) | Màn hiện ra. Quay lại cùng màn từ nền không tính | 0 |
| `push_opened` | `topic` (push Pokémon ngẫu nhiên) **hoặc** `messageId` (push CRM, §21.4) | Bấm notification | 0, 5 |

`screen`: đợt 0 `onboarding`, `login`, `home`, `details`, `favourite`, `me`, `sessions`, `credit`, `credit_history`; đợt 1 `explore`, `quiz`; đợt 2 `chatbot`; đợt 3 `rewards`, `cart`, `collection`; đợt 4 `subscription`, `transactions`, `appearance`.

Tên và danh sách màn khai báo ở server. Thêm mới phải sửa bảng này trước.

### 15.4. Sự kiện server tự ghi

Ghi cùng transaction với hành động, lấy bản cài từ `X-Installation-Id` và phiên từ `X-Session-Id` nếu có. Sự kiện server của một user cũng gắn user đó vào các sự kiện chưa có user của cùng phiên, cùng bản cài (như Bearer ở §15.1): vì vậy **`POST /v1/auth/google` phải gửi hai header này** để sự kiện trước khi đăng nhập được nối vào tài khoản. `logged_in` ghi khi tạo phiên đăng nhập (refresh không ghi); `user_registered` khi tạo tài khoản. Cờ `event_tracking` không áp cho sự kiện server. Client không gửi được các tên này (`unknown_event`).

| Đợt | Sự kiện | Thuộc tính |
|---|---|---|
| 0 | `user_registered`, `logged_in` | – |
| 1 | `quiz_answered` | `result`, `credit` |
| 2 | `chatbot_asked` · `credit_depleted` (số dư vừa về 0) | `intent` · – |
| 3 | `cart_added` (chỉ khi món mới vào giỏ) · `reward_redeemed` (mỗi món một sự kiện) | `rewardId`, `price` (giá sau giảm) |
| 4 | `payment_created` (khi `POST /v1/payments/orders` tạo thanh toán mới, không phải khi gửi lại `requestId` hay dùng lại thanh toán đang mở; `kind`, `productId`) · `payment_succeeded`, `payment_failed` · `subscription_started`, `subscription_renewed`, `subscription_expired` | `kind`, `productId`, `failureCode` · `planId` |
| 5 | `inapp_shown`, `inapp_clicked`, `inapp_dismissed` (mỗi tin, mỗi loại một lần, §21.2) | `messageId` (chuỗi), `campaignId` (số) |

### 15.5. Client gửi

- Lưu hàng chờ trên máy, tối đa 500 sự kiện, đầy thì bỏ cái cũ nhất.
- Gửi khi đủ 20 sự kiện, mỗi 30 giây khi đang mở app, và khi xuống nền. Chỉ một lần gửi tại một thời điểm.
- Xóa khỏi hàng chờ khi nhận `200` (kể cả sự kiện bị từ chối), `400` hoặc `413` (gửi lại cũng vẫn sai). Lỗi mạng, `401`, `429`, `5xx`: giữ lại, thử ở lần sau.
- Mỗi sự kiện nhớ user lúc xảy ra. Chỉ gửi kèm Bearer những sự kiện của user đang đăng nhập và sự kiện chưa có user của phiên hiện tại; sự kiện của user khác, **và sự kiện chưa có user của phiên cũ**, gửi riêng, **không kèm Bearer** (kèm thì server gắn chúng cho user đang đăng nhập).
- User tắt theo dõi trong màn Me: xóa hàng chờ, ngừng ghi, bỏ header `X-Session-Id`. Sự kiện server (§15.4) vẫn ghi vì cần cho vận hành.
- **Không gửi:** email, tên, từ khóa tìm kiếm, nội dung user nhập.

## 16. Quiz (Phase 3, đợt 1)

Mọi endpoint cần Bearer và cờ `quiz`.

### 16.1. `GET /v1/quizzes/random?limit=10`

`limit` 1..10, mặc định 10; giá trị khác → `400 invalid_parameter`. Quiz đang làm dở (đã sai, còn lượt) đứng trước, sau đó là quiz chưa trả lời, ngẫu nhiên. Số quiz mới trả về không vượt lượt còn lại trong ngày.

```json
{
  "items": [
    {
      "id": 101,
      "imageUrl": "https://dev.pokepoke-khang.duckdns.org/images/quiz/3f9c0a7be21d4c55.png",
      "options": [
        { "id": 1, "name": "raichu" }, { "id": 2, "name": "pikachu" },
        { "id": 3, "name": "eevee" }, { "id": 4, "name": "jolteon" }
      ],
      "attemptsLeft": 1,
      "wrongOptionIds": []
    }
  ],
  "daily": { "limit": 10, "used": 3, "resetsAt": "2026-12-28T17:00:00Z" },
  "emptyReason": null
}
```

- `items` rỗng thì `emptyReason` là `daily_limit` (hết lượt hôm nay, hiện đếm ngược tới `resetsAt`) hoặc `no_quiz` (đã làm hết quiz đang có).
- `attemptsLeft`: số lần được chọn còn lại, đã gồm lượt thử lại của gói (§19.3). Quiz chưa trả lời: theo gói **lúc lấy danh sách** (1, 2 hoặc 3); số thật chốt ở lần trả lời đầu, client lấy `attemptsLeft` của câu trả lời làm chuẩn.
- `wrongOptionIds`: các lựa chọn đã thử và sai (luôn là mảng), client khóa chúng. `options` và `items` không bao giờ `null`.
- `daily.used`: số quiz đã trả lời lần đầu trong ngày; `limit`, `used` do server quyết, client không tự tính (`used` có thể lớn hơn `limit` nếu giới hạn vừa hạ).
- `name` là key tiếng Anh như `PokemonItem.name`; client tự định dạng.
- Response không chứa đáp án; tên file bóng đen là chuỗi ngẫu nhiên.
- Ngày tính theo giờ Việt Nam (UTC+7).

### 16.2. `POST /v1/quizzes/{id}/answer`

`{ "optionId": 2 }` → `200`:

```json
{
  "result": "correct",
  "attemptsLeft": 0,
  "correctOptionId": 2,
  "pokemon": { "id": 25, "name": "pikachu", "imageUrl": "https://dev.pokepoke-khang.duckdns.org/images/artwork/25.png",
               "thumbnailUrl": "https://dev.pokepoke-khang.duckdns.org/images/thumb/25.png", "types": ["electric"] },
  "creditEarned": 10,
  "creditBalance": 30,
  "daily": { "limit": 10, "used": 4, "resetsAt": "2026-12-28T17:00:00Z" }
}
```

| `result` | Nghĩa | `correctOptionId`, `pokemon` |
|---|---|---|
| `correct` | Đúng. `creditEarned` 10, hoặc 5 nếu đúng ở lượt thử lại | có |
| `wrong_retry` | Sai, còn lượt. Khóa lựa chọn này, chưa lộ đáp án | `null` |
| `wrong` | Sai, hết lượt | có |

- **Gửi lại cùng `optionId`** của một quiz (mạng lỗi, bấm hai lần) không tính thêm lượt hay credit, không cần mã chống trùng:
  - quiz còn lượt: `optionId` đã thử → `wrong_retry` với `attemptsLeft` hiện tại;
  - quiz đã xong: chỉ `optionId` **cuối cùng** được trả lại kết quả (`result`, `creditEarned` như lần đó); mọi lựa chọn khác, kể cả cái đã thử trước đó → `409 quiz_already_answered`.
  - `creditBalance` và `daily` luôn là giá trị **hiện tại**. Client không tự cộng `creditEarned` vào số dư.
- `result` luôn kèm `creditEarned` (0 nếu không được), `creditBalance`, `daily`; `correctOptionId`, `pokemon` là `null` khi `wrong_retry`. `pokemon` cùng hình dạng item của §3.1.
- Lần trả lời đầu tiên của một quiz trừ 1 lượt trong ngày, đúng hay sai. Lượt thử lại không trừ lượt ngày, và chốt theo gói tại lần trả lời đầu: mua gói sau đó không mở lại quiz đã xong, hết gói không lấy lại lượt của quiz đang làm dở. Gói tính như §19.3 (gồm `canceled` chưa hết kỳ và `past_due`).
- Lỗi: `404 not_found` (không có / đã tắt), `400 invalid_parameter` (`id` không phải số dương, `optionId` không thuộc quiz), `400 invalid_body` (thiếu `optionId`, kèm `fields`), `409 quiz_already_answered` (đã xong, gửi lựa chọn khác), `409 quiz_daily_limit` (kèm `resetsAt`).
- **Quiz bị tắt giữa chừng**: không còn trong danh sách; mọi lựa chọn → `404`, kể cả quiz đang làm dở. Riêng gửi lại lựa chọn cuối của quiz **đã xong** vẫn trả kết quả (credit đã cộng rồi). Client gặp `404` thì bỏ quiz đó.

## 17. Chatbot (Phase 3, đợt 2)

Mọi endpoint cần Bearer và cờ `chatbot`. Chạy theo mẫu câu, không dùng AI. Bản đầu chỉ hiểu và trả lời tiếng Việt. Response có `Cache-Control: no-store`. Thứ tự kiểm: Bearer (`401`) → cờ (`403`) → body (`400`).

### 17.1. `GET /v1/chatbot/intro`

Gọi khi mở màn chatbot. `creditCost` là giá một câu được tính (mặc định 1); `bubbles` chỉ có bubble chữ.

```json
{
  "bubbles": [ { "type": "text", "text": "Chào bạn! Mình là trợ lý Pokémon." } ],
  "suggestions": ["Pikachu hệ gì?", "So sánh Pikachu và Raichu", "Pokémon hệ lửa", "Pokémon ngẫu nhiên"],
  "creditCost": 1,
  "creditBalance": 20
}
```

### 17.2. `POST /v1/chatbot`

```json
{ "messageId": "b7c1d9a2-54b7-4b7e-9a53-1f0f7a1d2c33", "text": "Pikachu tiến hóa thành gì", "context": null }
```

- `messageId`: UUID (36 ký tự, hoa / thường như nhau) client sinh cho mỗi câu; gửi lại (mất mạng, bấm thử lại) thì **dùng lại đúng mã đó**. Chi tiết ở "Gửi lại" bên dưới.
- `text`: 1..200 ký tự (code point) sau trim. Sai `messageId` hoặc `text` → `400 invalid_body` kèm `fields`.
- `context`: giá trị `context` của response ngay trước, `null` hoặc `""` ở câu đầu. Dùng để hiểu câu nối tiếp ("còn chỉ số"). Chuỗi mờ ≤ 512 ký tự; hỏng (kể cả sai kiểu) thì server bỏ qua, không báo lỗi. Server không lưu hội thoại.

```json
{
  "intent": "evolution",
  "bubbles": [
    { "type": "text", "text": "Chuỗi tiến hóa của Pikachu:" },
    { "type": "evolution_chain", "fallbackText": "Pichu → Pikachu → Raichu",
      "chain": { "pokemon": { "id": 172, "name": "pichu", "imageUrl": "...", "thumbnailUrl": "...", "types": ["electric"] },
                 "condition": null, "evolvesTo": [] } }
  ],
  "suggestions": ["Chỉ số Pikachu", "So sánh Pikachu và Raichu"],
  "actions": [],
  "context": "eyJwIjoyNX0",
  "creditCost": 1,
  "creditBalance": 19
}
```

(Ví dụ rút gọn: `chain` thật có đủ `evolvesTo` như §3.2.)

- `suggestions`: bấm thì gửi nguyên văn như user gõ. Server bảo đảm mỗi gợi ý khớp một mẫu.
- Mọi field luôn có mặt; `suggestions`, `actions` là mảng (có thể rỗng), `context` là chuỗi (có thể `""`).
- `actions`: nút mở màn của app: `open_quiz`, `open_topup`. Server chỉ gửi nút có tính năng (`quiz`, `topup`) đang bật cho request này; hiện chỉ có ở câu `insufficient_credit`. Giá trị lạ hoặc tính năng đang tắt thì client vẫn ẩn nút.
- `intent` chỉ để debug và thống kê; client không rẽ nhánh theo nó.

**Tính credit**

| Trường hợp | `creditCost` |
|---|---|
| Câu hỏi về Pokémon được trả lời | 1 |
| Không khớp, ngoài chủ đề, chưa có dữ liệu, hỏi lại "Pokémon nào?" | 0 |
| Chào hỏi, cảm ơn, trợ giúp | 0 |
| Hết credit | 0 |

Hết credit (câu có tính credit mà số dư nhỏ hơn giá) **không phải lỗi HTTP**: `200` với `intent: "insufficient_credit"`, bubble chữ "Bạn đã hết credit" và `actions: ["open_quiz", "open_topup"]` (lọc theo tính năng đang bật), `suggestions: []`, `creditCost: 0`, `context` là đúng chuỗi client vừa gửi. Các câu miễn phí vẫn dùng được, kể cả khi số dư 0.

**Gửi lại**

- Cùng `messageId` trong 24 giờ: trả đúng câu trả lời đầu (`intent`, `bubbles`, `suggestions`, `actions`, `context`, `creditCost`), không trừ thêm; riêng `creditBalance` là số dư **hiện tại**. Server **không so `text` / `context`** mới: câu khác phải dùng `messageId` mới. Gửi song song cùng mã cũng chỉ trừ một lần.
- `insufficient_credit` **không được lưu**: nạp credit xong gửi lại cùng `messageId` thì nhận câu trả lời thật (và bị trừ lúc đó).
- Lỗi (`4xx`, `5xx`): không trừ gì, gửi lại cùng mã được.
- Sau 24 giờ, cùng mã được coi là câu mới (trả lời lại và tính credit lại).
- `messageId` tính riêng theo user.

**Cách server trả lời (bộ máy mẫu câu, B30)**

- Mẫu câu ở `internal/feature/chatbot/rules.json` (nhúng vào binary), chỉ đọc 200 ký tự đầu của `text`. Gõ có dấu hay không đều được (cả hai kiểu Unicode); tên Pokémon gõ sai được đoán khi từ đó dài ≥ 5 ký tự và không giống từ tiếng Việt.
- `intent` là id mẫu câu trong file, hoặc `askPokemon`, `notUnderstood`, `outOfScope`, `insufficient_credit`.
- Miễn phí (`creditCost: 0`), ngoài bảng trên: ba loại "chưa có dữ liệu chiêu thức / khắc chế / nơi xuất hiện", tạm biệt, Pokémon chưa có chi tiết trong cache (chữ + `pokemon_card`), danh sách yêu thích trống. "Không tiến hóa" là một câu trả lời (tính credit), chỉ có bubble chữ.
- Danh sách, xếp hạng và ngẫu nhiên không lấy dạng phụ (id ≥ 10000); xếp hạng và hỏi theo chỉ số chỉ gồm Pokémon đã có chi tiết. Gọi đích danh thì dạng phụ vẫn trả lời được.
- `context` chỉ nhớ Pokémon nói tới sau cùng và câu đang chờ tên Pokémon.
- Dữ liệu trong RAM được nạp lại chậm nhất 30 giây sau khi đổi (đồng bộ danh mục, chi tiết, ảnh).

### 17.3. Loại bubble

Mọi bubble khác `text` có `fallbackText`. **Client gặp `type` lạ thì hiện `fallbackText`.** Bubble mang đủ dữ liệu, client không phải gọi thêm API.

| `type` | Field | Hiển thị |
|---|---|---|
| `text` | `text` | Đoạn chữ |
| `image` | `pokemonId`, `imageUrl` | Một ảnh lớn |
| `pokemon_card` | `pokemon` (PokemonItem) | Ảnh, tên, hệ; bấm mở chi tiết |
| `pokemon_list` | `items` (1..10 PokemonItem) | Danh sách ngang |
| `stats` | `pokemon`, `stats` (như §3.2), `total` | Thanh chỉ số |
| `evolution_chain` | `chain` (đúng hình dạng `evolutionChain` §3.2) | Chuỗi ảnh kèm điều kiện |
| `compare` | `left`, `right`: mỗi bên `{ "pokemon", "stats", "total", "heightDecimeters", "weightHectograms" }` | Hai Pokémon cạnh nhau, không nói con nào thắng |

## 18. Kho quà (Phase 3, đợt 3)

Mọi endpoint cần Bearer. §18.1–18.3 cần cờ `rewards`, §18.4 cần cờ `collection`. App chính gọi thay cho trang CMP / Flutter qua `HostApi`.

```jsonc
// Reward
{ "id": 7, "name": "Charizard", "rarity": "ultra_rare",           // common | rare | ultra_rare; lạ → hiện như common
  "imageUrl": "https://dev.pokepoke-khang.duckdns.org/images/cards/a81c.png",
  "price": 500, "finalPrice": 475,                                 // finalPrice = giá sau giảm của gói (bằng price khi không có gói)
  "stock": 3, "available": true,                                   // false: đã tắt trên dashboard
  "owned": false, "inCart": true }
```

### 18.1. `GET /v1/rewards`

`200 { "items": [ /* Reward */ ], "discountPercent": 5, "creditBalance": 520 }`. Không phân trang. Quà hết hàng vẫn trả (`stock: 0`).

- **Chỉ trả quà đang bật** (`available` luôn `true` ở đây; `false` chỉ gặp trong giỏ §18.2 và bộ sưu tập §18.4). Quà đã đổi mà bị tắt không còn trong danh sách này.
- Thứ tự: quà tạo sau đứng trước (`id` giảm dần). Chưa có quà: `items: []`.
- `discountPercent` là số nguyên 0..100, `0` khi không có gói, `5` gói tháng, `10` gói năm (gồm `canceled` chưa hết kỳ và `past_due`, §19.3). `finalPrice = price * (100 - discountPercent) / 100`, chia lấy phần nguyên.
- `creditBalance` là số dư hiện tại; lần gọi đầu tiên mở tài khoản credit và tặng quà chào mừng như §14.
- `name` là chữ người vận hành đặt (1..80 ký tự, thường là tên thẻ tiếng Anh), không theo `Accept-Language`.
- `imageUrl`: PNG 600 × 825, nền trong suốt ở góc bo. Ảnh chưa sẵn sàng (vd. vừa restore) thì là `…/images/placeholder.png` (vuông), khi có lại thì về đúng URL cũ. Client đặt khung theo tỉ lệ thẻ 600:825 và co ảnh vừa khung.
- Response `Cache-Control: no-store`. Lỗi: `401 unauthorized`, `403 feature_disabled` (`feature: "rewards"`).

### 18.2. Giỏ hàng

| Endpoint | Kết quả |
|---|---|
| `GET /v1/me/cart` | `200` Cart |
| `PUT /v1/me/cart/items/{rewardId}` | `200` Cart. Có rồi vẫn `200`. Lỗi: `404 not_found`, `409 reward_owned` (kèm `rewardIds`), `409 cart_full` (tối đa 20 món) |
| `DELETE /v1/me/cart/items/{rewardId}` | `200` Cart. Không có vẫn `200` |

- `rewardId` không phải số nguyên dương → `400 invalid_parameter`. PUT không cần body.
- PUT xét theo thứ tự: **món đã ở trong giỏ → `200`** (kể cả giỏ đầy, quà đã tắt hay hết hàng; `addedAt` giữ nguyên) → quà không có hoặc đang tắt → `404` → đã sở hữu → `409 reward_owned` → giỏ đủ 20 món → `409 cart_full`. **Quà hết hàng thêm được.** 20 món tính mọi món trong giỏ, kể cả món đã tắt / hết hàng.
- DELETE mã quà không tồn tại → `200`.
- Giỏ xếp **thêm sau đứng trước**. Quà bị tắt sau khi vào giỏ vẫn nằm trong giỏ với `available: false`.

```json
{ "items": [ { "reward": { "id": 7, "...": "Reward" }, "addedAt": "2027-01-10T08:00:00Z" } ],
  "totalPrice": 500, "totalFinalPrice": 475, "discountPercent": 5, "creditBalance": 520 }
```

- **Giỏ không giữ chỗ.** Giá và `stock` luôn là mới nhất lúc gọi.
- Gói đổi (mua, đổi tháng → năm, hết hạn, hoàn tiền) giữa lúc user xem và bấm đổi thì `finalPrice` gửi lên không còn khớp → `409 price_changed`. Giá quá thấp và quá cao đều bị từ chối; làm tròn có thể giữ nguyên giá (vd. giá 9: 5% và 10% đều ra 8), khi đó không lỗi.
- Tổng chỉ tính món đổi được (`available`, còn hàng, chưa sở hữu); món khác client làm mờ, user tự bỏ ra.
- Giảm giá tính từng món, làm tròn xuống: `price * (100 - discountPercent) / 100`. `totalPrice` / `totalFinalPrice` là tổng `price` / `finalPrice` của các món đổi được.
- `creditBalance` như §18.1. Response `Cache-Control: no-store`.

### 18.3. `POST /v1/me/checkout`

```json
{ "checkoutId": "5b7f3c0e-0d0a-4d0e-8a53-7a1d2c33b7c1", "items": [ { "rewardId": 7, "finalPrice": 475 } ] }
```

`200`: `{ "orderId": 31, "items": [ { "rewardId": 7, "finalPrice": 475 } ], "totalFinalPrice": 475, "creditBalance": 45 }`

- `items`: các món user đang thấy và muốn đổi (1..20, không trùng), kèm giá đang hiện. **Tất cả hoặc không gì cả**: một món lỗi thì không trừ gì. Món đổi xong được bỏ khỏi giỏ.
- `checkoutId`: UUID cho mỗi lần bấm (hoa / thường như nhau), riêng theo user. Gửi lại cùng mã sau khi thành công → trả đúng đơn cũ (`orderId`, `items`, `totalFinalPrice`), kể cả khi quà đã tắt, đổi giá, hết hàng hay gửi song song; `items` mới gửi kèm bị **bỏ qua** (vẫn phải đúng dạng). `creditBalance` là số dư **hiện tại** (§14.3). Sau khi lỗi, dùng lại mã cũ được.
- `items` trong response xếp theo `rewardId` tăng dần (không theo thứ tự gửi).
- `checkoutId` không phải UUID, `items` rỗng / hơn 20 / trùng `rewardId` / thiếu `rewardId` hay `finalPrice` / `rewardId` < 1 / `finalPrice` < 0 → `400 invalid_body` kèm `fields` (`checkoutId`, `items`). Sai kiểu JSON → `400 invalid_body` không có `fields`.
- `rewardId` không tồn tại → `reward_unavailable`. Đổi quà không cần món nằm sẵn trong giỏ.
- Giảm 100% thì tổng là 0: vẫn thành công, sổ credit không có dòng nào.

| Lỗi | Field phụ | Client |
|---|---|---|
| `409 reward_out_of_stock` | `rewardIds` | Báo món nào hết, tải lại giỏ |
| `409 reward_unavailable` | `rewardIds` | Như trên |
| `409 reward_owned` | `rewardIds` | Như trên |
| `409 price_changed` | `rewardIds` | Tải lại giỏ, hỏi user xác nhận giá mới |
| `409 insufficient_credit` | `balance`, `required` | Hiện nút nạp credit |

Nhiều lỗi cùng lúc thì trả lỗi đứng trước trong bảng; `rewardIds` gồm **mọi** món mắc đúng lỗi đó, theo thứ tự gửi (một món mắc nhiều lỗi có thể xuất hiện lại ở lần gọi sau). Quà vừa tắt vừa hết hàng tính là `reward_out_of_stock`. `price_changed` cả khi giá rẻ đi. `required` là tổng cả đơn (không phải phần thiếu). Lỗi khác như mọi endpoint: `401 unauthorized`, `403 feature_disabled`.

### 18.4. `GET /v1/me/rewards`

`200 { "items": [ { "reward": { /* Reward */ }, "redeemedAt": "2027-01-10T08:05:00Z" } ] }`, mới nhất trước (cùng một đơn thì `rewardId` lớn đứng trước). Thẻ đã đổi vẫn còn dù quà bị tắt. Không phân trang, không có `creditBalance`; chưa đổi gì: `items: []`.

- `reward` là trạng thái **hiện tại** của quà (tên, giá, `stock`, `available`), `owned: true`, `inCart: false`. Không trả giá đã mua.
- Response `Cache-Control: no-store`. Lỗi: `401 unauthorized`, `403 feature_disabled` (`feature: "collection"`).

## 19. Thanh toán và gói (Phase 3, đợt 4)

**Mô phỏng hoàn toàn**, không có tiền thật. Mọi endpoint JSON cần Bearer.

Mọi thứ thuộc thanh toán nằm dưới `/v1/payments/`: `products` (mua được gì), `orders` (một lần mua), `transactions` (tiền đã thu / hoàn), `subscription` (gói đang có). Loại mới là một đường dẫn con mới.

### 19.1. `GET /v1/payments/products`

```json
{
  "creditPacks": [
    { "id": "credit_100", "credits": 100, "priceVnd": 10000 },
    { "id": "credit_300", "credits": 300, "priceVnd": 25000 },
    { "id": "credit_1000", "credits": 1000, "priceVnd": 70000 }
  ],
  "plans": [
    { "id": "monthly", "period": "month", "priceVnd": 99000 },
    { "id": "yearly", "period": "year", "priceVnd": 990000 }
  ],
  "benefits": [
    { "key": "reward_discount_percent", "platforms": ["android", "ios"], "values": { "free": 0, "monthly": 5, "yearly": 10 } },
    { "key": "quiz_retries", "platforms": ["android", "ios"], "values": { "free": 0, "monthly": 1, "yearly": 2 } },
    { "key": "avatar_frames", "platforms": ["android", "ios"], "values": { "free": 0, "monthly": 1, "yearly": -1 } },
    { "key": "themes", "platforms": ["android", "ios"], "values": { "free": 0, "monthly": 3, "yearly": -1 } },
    { "key": "app_icons", "platforms": ["ios"], "values": { "free": 0, "monthly": 2, "yearly": -1 } }
  ]
}
```

- `values`: `0` = không có, `-1` = tất cả. `platforms` không có nền tảng của app → làm mờ dòng đó, ghi "Not available". `key` lạ → bỏ qua dòng.
- Tên gói và quyền lợi do client dịch theo `id` / `key`.
- Loại đang tắt cờ trả danh sách rỗng: `topup` → `creditPacks: []`; `subscription` → `plans: []` **và** `benefits: []`. Endpoint này không trả `403`.

### 19.2. Thanh toán

**`POST /v1/payments/orders`** `{ "requestId": "<uuid>", "productId": "monthly" }` → `201` (gửi lại cùng `requestId` → `200`, cùng giao dịch):

```json
{ "payment": { "id": "0193f1c2-5a70-7e1b-9d2c-0f5b6a7c8d9e", "productId": "monthly", "amountVnd": 99000, "status": "pending",
               "lastFailureCode": null, "creditBalance": null, "createdAt": "2027-01-20T08:00:00Z", "expiresAt": "2027-01-20T08:15:00Z" },
  "checkoutUrl": "https://dev.pokepoke-khang.duckdns.org/pay/Jk3v..." }
```

- App gửi mã sản phẩm, **không gửi giá**.
- `checkoutUrl` chứa mã ngẫu nhiên, hết hạn sau 15 phút, không chứa token đăng nhập. Mở bằng Custom Tab / SFSafariViewController, **không dùng webview**.
- Lỗi: `400 invalid_parameter` (sản phẩm lạ), `403 feature_disabled`, `409 subscription_exists` (bảng dưới).
- `requestId` là UUID, mỗi lần user bấm "mua" sinh một cái, **gửi lại khi thử lại cùng lần bấm đó** (mất mạng...). Không phân biệt hoa thường, theo từng user. Đã có thanh toán của `requestId` đó thì trả lại nó (`200`, kể cả đã `succeeded` / `expired`; `productId` mới bị bỏ qua), muốn mua tiếp thì sinh `requestId` mới. Thiếu / sai dạng → `400 invalid_body` (`fields`).
- **Mỗi user có tối đa một thanh toán đang mở** (`pending` còn hạn hoặc `processing`). Bấm mua với `requestId` mới khi đang có một cái:

| Đang mở | Kết quả |
|---|---|
| `processing` (thẻ chậm), sản phẩm nào cũng vậy | `200`, trả chính thanh toán đó (`productId` có thể khác cái vừa bấm), không tạo mới |
| `pending`, cùng sản phẩm | `200`, dùng lại: cùng `id`, cùng `checkoutUrl`, `expiresAt` tính lại 15 phút, trang về bước nhập thẻ, `lastFailureCode` về `null` |
| `pending`, sản phẩm khác | Cái cũ thành `canceled`, `201` với thanh toán mới |

  Vì vậy app **không** cần nhắc user về thanh toán bỏ dở: user đóng trang thì thôi, thanh toán tự hết hạn.
- Thứ tự kiểm: Bearer (`401`) → body (`400`) → sản phẩm (`400`) → cờ (`403`) → `requestId` đã có (`200`) → `processing` đang có (`200`) → gói đang có (`409`) → `pending` đang có (bảng trên). Cờ tắt thì gửi lại `requestId` cũ cũng `403`; thanh toán đã tạo vẫn xem và trả được.
- `checkoutUrl` của cùng một thanh toán không đổi (trừ khi server đổi khóa ký: khi đó link cũ chết, gửi lại `requestId` để lấy link mới).

**`GET /v1/payments/orders/{id}`** → `200 { "payment": { ... } }`; của user khác → `404 not_found`.

| `status` | Nghĩa |
|---|---|
| `pending` | Chờ user nhập thẻ. Thẻ lỗi thì vẫn `pending` (thử thẻ khác ngay trên trang), lý do ở `lastFailureCode` |
| `processing` | Thẻ xử lý chậm. Client hỏi lại mỗi 3 giây, tối đa 60 giây, rồi để user tự làm mới |
| `succeeded` | Xong; `creditBalance` là số dư mới nếu là nạp credit |
| `canceled` | User bấm hủy, thử sai quá 10 lần, bấm mua sản phẩm khác, hoặc là thanh toán mua gói mà lúc trả tài khoản đã có gói đó rồi (không thu tiền) |
| `expired` | Quá 15 phút |

`lastFailureCode`, `failureCode`: `card_declined`, `insufficient_funds`, `card_expired`, `otp_failed`. Lạ → "Thanh toán không thành công".

- `lastFailureCode` là lý do của **lần thu tiền** bị từ chối gần nhất, `null` khi chưa có và khi `succeeded`. Gõ sai thông tin thẻ không đổi nó (chỉ trang báo).
- `creditBalance` chỉ có khi `succeeded` và là thanh toán nạp; đó là số dư **lúc hỏi**.
- `pending` quá `expiresAt` trả `expired` ngay. `processing` **không** hết hạn: đã bấm trả trước hạn thì vẫn hoàn tất, kể cả sau `expiresAt`. Thẻ chậm mất khoảng 10–15 giây; bị từ chối thì quay về `pending` (hoặc `expired` nếu đã quá hạn) kèm `lastFailureCode`.
- Client dừng hỏi khi `succeeded`, `canceled`, `expired`; `pending` kèm `lastFailureCode` chưa phải kết quả cuối (user còn thử thẻ khác trên trang).
- Thanh toán mất theo tài khoản.

**Quay lại app:** trang thanh toán **không biết gì về app** (không deeplink, không scheme). Chỉ app biết `checkoutUrl`. Trang hiện kết quả và "Bạn có thể đóng trang này để quay lại ứng dụng". App nhớ `payment.id` đang chờ và tự gọi `GET /v1/payments/orders/{id}`:
- khi user đóng trang: app có nhận sự kiện (Android `ON_RESUME`, iOS `onDismiss` của sheet) nhưng sự kiện không cho biết kết quả;
- khi mở lại app mà còn thanh toán đang chờ (app bị tắt giữa chừng);
- iOS: mỗi 3 giây khi SFSafariViewController đang mở, thấy trạng thái cuối thì app tự đóng trang. Android: Custom Tab do user đóng.

**Mua gói khi đang có gói**

| Hiện tại | Mua `monthly` | Mua `yearly` |
|---|---|---|
| Không có / `expired` | Bắt đầu gói | Bắt đầu gói |
| `monthly` `active` / `canceled` | `409 subscription_exists` | Đổi ngay sang năm, không hoàn phần còn lại |
| `yearly` `active` / `canceled` | `409` (dùng `plan-change`) | `409` |
| `past_due` | Cùng gói: thu lại kỳ đang nợ bằng thẻ mới. Khác gói: như dòng `active` | như bên trái |

- `canceled` đã quá `currentPeriodEnd` tính là `expired`. "Cùng gói" khi `past_due` là gói của kỳ đang nợ (`nextPlanId` nếu có, không thì `planId`).
- Bảng này được xét **lại lúc thu tiền**, không chỉ lúc tạo thanh toán: hai thanh toán mở cùng lúc (hay job gia hạn thu được trước) thì chỉ một lần thu; thanh toán còn lại thành `canceled`, trang ghi "Bạn đã có gói này. Không trừ tiền". App thấy `canceled` thì tải lại `GET /v1/payments/subscription`.
- Đổi tháng → năm: gói năm bắt đầu từ lúc trả (ngày neo mới). Trả kỳ đang nợ: kỳ tính tiếp từ ngày neo cũ (`currentPeriodStart` = `currentPeriodEnd` cũ), không tính từ ngày trả; dòng lịch sử là `subscription_renewal`.
- Thẻ lưu để gia hạn là thẻ của lần trả thành công gần nhất. Gia hạn không hỏi OTP, không chậm.

### 19.3. Gói hiện tại

**`GET /v1/payments/subscription`** → `200`:

```json
{
  "subscription": {
    "planId": "monthly", "status": "active",
    "currentPeriodStart": "2027-01-20T08:01:00Z", "currentPeriodEnd": "2027-02-20T08:01:00Z",
    "graceEndsAt": null, "nextPlanId": null, "cardLast4": "0103", "testMode": false
  },
  "entitlements": { "rewardDiscountPercent": 5, "quizRetries": 1 }
}
```

Chưa từng mua: `subscription: null`, `entitlements` toàn 0. Đã hết: `status: "expired"`.

| `status` | Nghĩa | Còn quyền lợi |
|---|---|---|
| `active` | Đang dùng, tự gia hạn lúc `currentPeriodEnd` | Có |
| `canceled` | Đã hủy gia hạn, dùng đến `currentPeriodEnd` | Có |
| `past_due` | Gia hạn lỗi, chờ đến `graceEndsAt` | Có |
| `expired` | Đã hết | Không |

| Endpoint | Việc |
|---|---|
| `POST /v1/payments/subscription/cancel` | Hủy gia hạn. `200` như GET. Đã hủy vẫn `200`. Đang `past_due`: hết ngay (`expired`), không thu lại |
| `POST /v1/payments/subscription/resume` | Bật lại gia hạn khi đang `canceled`. `200` như GET. `active`, `past_due` vẫn `200`, không đổi gì |
| `POST /v1/payments/subscription/plan-change` | `{ "planId": "monthly" }`: từ năm về tháng, áp dụng khi hết năm (`nextPlanId`). Gửi lại gói hiện tại để bỏ thay đổi. `200` như GET. Từ tháng lên năm → `409 payment_required` (mua qua §19.2) |

Không có gói phù hợp để thao tác → `409 no_active_subscription`.

`testMode: true` (tài khoản test): 1 tháng = 3 phút, 1 năm = 10 phút, thời gian chờ 1 phút, gia hạn 6 lần rồi tự hủy. Client hiện "Chế độ test" và giờ gia hạn đủ giây.

- Bốn endpoint đều cần Bearer, `Cache-Control: no-store`. `cancel`, `resume` không cần body và không cờ nào chặn; `plan-change` bị cờ `subscription` chặn (`403`).
- `plan-change`: thiếu `planId` → `400 invalid_body` (`fields`), id lạ → `400 invalid_parameter`. Được cả khi `canceled`, `past_due` (khi `past_due` thì đổi luôn gói của kỳ đang nợ).
- "Không có gói" = chưa từng mua, đã `expired`, hoặc `canceled` quá hạn.
- Luôn đủ mọi field của `subscription`. `graceEndsAt` chỉ khác `null` khi `past_due`; `nextPlanId` chỉ khi có đổi gói đang chờ. `expired` giữ `planId`, kỳ và `cardLast4` cũ; `entitlements` toàn 0.
- `active` có thể quá `currentPeriodEnd` vài giây (job 10 giây chưa chạy): client tải lại sau, không tự coi là hết.
- Kỳ tính theo ngày neo, giờ UTC: 31/01 → 28/02 → 31/03. Server nghỉ qua hẳn một kỳ thì kỳ đó không thu bù, kỳ mới bắt đầu từ lúc thu.
- `testMode` là của **kỳ đang chạy**: đánh dấu / bỏ đánh dấu tài khoản test áp dụng cho gói mua sau đó và từ kỳ kế tiếp; kỳ đang chạy giữ nguyên hạn.
- Sau lần gia hạn thứ 6 của tài khoản test, `status` là `canceled` và gói hết khi kỳ đó hết. `resume` lúc đó cho thêm 6 lần.
- Xóa tài khoản: gói mất theo, không thu nữa; dòng giao dịch được giữ.

### 19.4. `GET /v1/payments/transactions?type=&cursor=&limit=20`

```json
{
  "items": [
    { "id": "0193f1c9-...", "kind": "subscription_renewal", "productId": "monthly", "amountVnd": 99000,
      "status": "failed", "failureCode": "insufficient_funds", "cardLast4": "0806", "credits": null,
      "periodStart": "2027-02-20T08:01:00Z", "periodEnd": "2027-03-20T08:01:00Z", "createdAt": "2027-02-20T08:01:05Z" }
  ],
  "nextCursor": null
}
```

- `kind`: `topup`, `subscription_purchase`, `subscription_renewal`, `refund`. `status`: `succeeded`, `failed`. Refund có `amountVnd` âm. `kind` lạ → client hiện "Khác".
- `type` (bỏ được): `topup` = chỉ các dòng nạp credit, `subscription` = chỉ các dòng gói; dòng hoàn tiền theo loại của thứ được hoàn. Bỏ trống = tất cả; giá trị khác → `400 invalid_parameter`. Cursor chỉ dùng tiếp với cùng `type`.
- Mỗi lần thu tiền một dòng, kể cả thất bại. Thẻ OTP / chậm chưa có kết quả thì chưa có dòng; gõ sai thông tin thẻ, bấm hủy hay hết hạn tự chúng không tạo dòng.
- Mới nhất trước. Cursor, `limit` (1..50, mặc định 20) và lỗi `400 invalid_parameter` như §14.2. `no-store`. Không cờ nào chặn (§13.4). Chỉ trả dòng của user đang đăng nhập.
- Mọi trường luôn có mặt. `failureCode` chỉ khác `null` khi `failed` (mã như §19.2). `credits`: số credit dòng này cộng (+) hoặc trừ lại (âm, ở dòng `refund`); `null` khi không phải nạp; dòng nạp `failed` vẫn có số credit của gói định mua (chưa cộng). `periodStart`, `periodEnd`: `null` khi không phải gói.
- Hoàn tiền một kỳ gói: kỳ đang chạy → gói `expired` ngay (kể cả đang chờ đổi gói hay `past_due`), không thu nữa; kỳ cũ → chỉ trả tiền, gói giữ nguyên.
- **Hoàn tiền** (người vận hành làm ở `/admin/transactions`, app không có API): thêm một dòng `kind: "refund"`, `status: "succeeded"`, `productId` và `cardLast4` của lần thu được hoàn, `amountVnd` và `credits` âm, kỳ gói chép từ dòng gốc. Dòng gốc giữ nguyên `succeeded`, không có trường nào trỏ giữa hai dòng. Credit bị trừ lại, có dòng `reason: "refund"` ở §14.2. `GET /v1/payments/orders/{id}` của thanh toán đó vẫn `succeeded`. Không có push hay sự kiện.

| Dòng nạp đã hoàn | `kind` | `amountVnd` | `credits` |
|---|---|---|---|
| Dòng hoàn | `refund` | `-25000` | `-300` |
| Dòng gốc | `topup` | `25000` | `300` |

### 19.5. Trang web `/pay/{mã}`

HTML responsive, không thuộc hợp đồng JSON của client: nhập thẻ, OTP, kết quả. Ghi rõ "Mô phỏng, không nhập thẻ thật". Mô tả: plan.md §13.6. Client chỉ mở URL, không đọc nội dung trang.

- Không cần đăng nhập: ai có link thì trả được. Mã sai → trang `404`. Link còn đọc được kết quả thêm 24 giờ sau `expiresAt`, sau đó `404`.
- Tiếng Việt / Anh theo `Accept-Language` (mặc định tiếng Anh). Không có JavaScript.
- Mọi env trừ prod: nút **Chọn thẻ thử** mở danh sách thẻ ảo, chọn một thẻ thì form được điền sẵn; bước OTP điền sẵn mã. Prod không có nút này và không điền gì.
- Sai quá 10 lần → `canceled`: lần thử thứ 11 hủy. Tính mọi lần gõ sai thông tin thẻ (kể cả số không bắt đầu 9999), thẻ bị từ chối, mã OTP sai.
- Bấm hai lần, hai tab: chỉ thu một lần; form cũ (trước một lần thử sai) bị bỏ qua, trang hiện trạng thái hiện tại.

## 20. Avatar, khung, giao diện, icon (Phase 3, đợt 4)

### 20.1. `GET /v1/me/appearance`

```json
{
  "selected": { "avatarPokemonId": 25, "frameId": "basic", "themeId": "fire", "iconId": null },
  "effective": { "avatarPokemonId": 25, "frameId": "basic", "themeId": "fire", "iconId": null },
  "avatarImageUrl": "https://dev.pokepoke-khang.duckdns.org/images/thumb/25.png",
  "options": {
    "frames": [ { "id": "basic", "requiredPlan": "monthly" }, { "id": "gold", "requiredPlan": "yearly" } ],
    "themes": [
      { "id": "fire", "requiredPlan": "monthly" }, { "id": "water", "requiredPlan": "monthly" }, { "id": "grass", "requiredPlan": "monthly" },
      { "id": "electric", "requiredPlan": "yearly" }, { "id": "psychic", "requiredPlan": "yearly" }, { "id": "dragon", "requiredPlan": "yearly" }
    ],
    "icons": [
      { "id": "fire", "requiredPlan": "monthly" }, { "id": "water", "requiredPlan": "monthly" },
      { "id": "electric", "requiredPlan": "yearly" }, { "id": "dragon", "requiredPlan": "yearly" }
    ]
  }
}
```

- `selected` là lựa chọn đã lưu; `effective` là phần đang được hưởng (hết gói thì khung / giao diện / icon về `null`). **Client vẽ theo `effective`.** Mua lại gói thì lựa chọn cũ có hiệu lực lại.
- `null` = mặc định (avatar: chữ cái đầu của tên). `requiredPlan: "monthly"` thì gói năm cũng dùng được.
- Avatar Pokémon miễn phí: `effective.avatarPokemonId` luôn bằng `selected`. `avatarImageUrl` là ảnh nhỏ (thumb) của nó, `…/images/placeholder.png` khi ảnh chưa sẵn sàng, `null` khi không chọn.
- Gói năm xuống gói tháng: mục của gói năm về `null` trong `effective`, mục của gói tháng vẫn còn. "Có gói" như §19.3 (gồm `canceled` chưa hết kỳ và `past_due`).
- `options` giống nhau cho mọi user và nền tảng, thứ tự cố định như mẫu, không theo cờ.
- **Icon chỉ có trên iOS** (§19.1 `app_icons`). Server không xét nền tảng: Android bỏ qua `iconId`, nhưng khi `PUT` phải **gửi lại đúng `selected.iconId`** đã nhận, không thì lựa chọn của iOS bị đổi.
- Màu, khung, icon đóng gói sẵn trong app. App không có `id` đó → coi như mặc định và không liệt kê.
- Lưu bản gần nhất để vẽ ngay khi mở app; xóa khi đăng xuất.
- `Cache-Control: no-store`. `GET` không bị cờ `appearance` chặn (§13.4). Lỗi: `401 unauthorized` (cả tài khoản đã xóa mà token còn hạn).

### 20.2. `PUT /v1/me/appearance`

Body là cả bốn field của `selected`, `200` như GET. Lỗi: `400 invalid_body` (id lạ, thiếu field), `404 pokemon_not_found`, `403 plan_required` (kèm `requiredPlan`) khi **đổi sang** một mục cao hơn gói hiện tại; giữ nguyên lựa chọn cũ thì không lỗi.

- Field nào cũng phải có mặt, `null` là mặc định. Thiếu, sai kiểu, `avatarPokemonId` < 1, chuỗi rỗng hay id không có trong `options` (phân biệt hoa thường) → `400 invalid_body` kèm `fields` (mọi field sai). Body không phải object JSON → `400 invalid_body` (không chắc có `fields`). Field thừa bị bỏ qua.
- `avatarPokemonId` phải là Pokémon đang có trong danh sách (§3.1); Pokémon đã chọn mà sau này rời danh sách thì giữ được.
- `403 plan_required`: `requiredPlan` là gói nhỏ nhất dùng được **toàn bộ** phần đổi (`monthly` hoặc `yearly`). Một mục bị từ chối thì không lưu gì, kể cả avatar.
- "Giữ nguyên" là bằng giá trị đang lưu ở `selected`. Đã đổi về mặc định thì chọn lại phải có gói.
- Thứ tự xét: `401` → cờ (`403 feature_disabled`) → body (`400`) → Pokémon (`404`) → gói (`403`). Nhiều `PUT` song song: cái sau cùng thắng, không trộn field.

## 21. Tin CRM: in-app và push theo user (Phase 3, đợt 5)

Push Pokémon ngẫu nhiên (§10) giữ nguyên, không liên quan mục này.

### 21.1. `GET /v1/me/inapp-messages`

```json
{
  "items": [
    {
      "id": "0194a0b1-3c5d-7a10-8b1e-2f3a4b5c6d7e",
      "category": "promotion", "template": "popup",
      "title": "Hết credit rồi", "body": "Chơi quiz để kiếm thêm nhé.",
      "imageUrl": null, "buttonText": "Chơi quiz", "link": "quiz",
      "expiresAt": "2027-02-11T08:00:00Z"
    }
  ]
}
```

- Tối đa 5 tin còn hạn, thứ tự ưu tiên giảm dần (`service` trước `promotion`). `template`: `popup`, `banner`; lạ → bỏ qua tin.
- `link`: phần sau `://` của deeplink (`quiz`, `rewards/cart`, `pokemon/25`), client tự ghép scheme của mình. `null` → nút chỉ đóng. Không mở được → chỉ đóng.
- Gọi khi vào foreground (đã đăng nhập, cờ `inapp_message` bật) và khi thấy header `X-InApp-Pending: 1` ở response của API bất kỳ.
- Cần Bearer (thiếu / sai → `401`); `Cache-Control: private, no-store`. Cờ `inapp_message` tắt với người gọi, đang dừng khẩn cấp, hoặc không có gì → `200 {"items":[]}`.
- Tin còn trong danh sách cho tới khi có `shown` / `clicked` / `dismissed`, hết hạn, hoặc bị server hủy (user đã đạt đích, chiến dịch kết thúc, dừng khẩn cấp). Chiến dịch tạm dừng hoặc user tắt `promotions` → tin bị giữ lại, không trả về.
- Chữ theo `locale` của bản cài dùng gần nhất: `en*` và chiến dịch có bản tiếng Anh → tiếng Anh, còn lại tiếng Việt. Biến đã được server thay, client hiển thị nguyên văn. `imageUrl` luôn `https`; `expiresAt` RFC 3339 UTC.

**Header `X-InApp-Pending: 1`**

- Gắn vào response của request **đã xác thực** (Bearer hợp lệ) khi người gọi có ít nhất một tin lấy được lúc này: còn hạn, chưa hiện, không bị giữ, cờ `inapp_message` bật với request đó (theo `X-App-Platform` / `X-App-Version`). Không có tin → **không gửi header** (không bao giờ là `0`). Không phụ thuộc status của response.
- **Không** gắn vào `GET /v1/me/inapp-messages` (tránh vòng lặp tải). Client chỉ gọi lại danh sách khi thấy header, và bỏ qua nếu đang tải.
- Chiến dịch hành vi **chờ 0 phút**: tin được tạo ngay trong request vừa ghi sự kiện kích hoạt, nên chính response đó (vd. câu hỏi làm hết credit) đã mang header. Sự kiện ghi ngoài request của user (trang `/pay`, job) → tin tạo ở lượt job kế tiếp (tối đa 30 giây).

### 21.2. `POST /v1/me/inapp-messages/{id}/actions`

`{ "action": "shown" | "clicked" | "dismissed" }` → `204`, idempotent. Tin lạ hoặc của user khác (kể cả `id` không phải UUID) → `404 not_found`; `action` khác → `400 invalid_body` (`fields: ["action"]`). Tin đã hết hạn / bị hủy vẫn nhận (`204`): client có thể gửi bù. Không phụ thuộc cờ `inapp_message`. Sự kiện `inapp_*` lấy bản cài / phiên từ header như §15.4.

- Gửi **kể cả khi user tắt theo dõi hành vi**: đây là trạng thái của tin, nếu không gửi thì tin hiện lại mãi. Server tự ghi sự kiện `inapp_*`; client không gửi chúng qua `/v1/events`.
- Mất mạng: client nhớ id đã hiện, không hiện lại, gửi bù sau.

**Luật hiện ở client:** tối đa 1 tin mỗi lần mở app; tải xong ảnh mới hiện (ảnh lỗi thì hiện không ảnh); không hiện ở onboarding, đăng nhập, checkout, thanh toán, đang trả lời quiz (chờ tới màn được phép); quá `expiresAt` thì bỏ.

### 21.3. `GET` · `PUT /v1/me/message-preferences`

`{ "promotions": true }`, mặc định `true`. `PUT` trả `200` cùng body; thiếu `promotions` hoặc sai kiểu → `400 invalid_body`. Tắt thì không nhận tin `promotion` (push và in-app), kể cả tin đang chờ; tin `service` vẫn nhận. Không phụ thuộc cờ `inapp_message`.

### 21.4. Push theo user (chỉ Android)

- `PUT /v1/me/devices/{installationId}/push-token` `{ "token": "<FCM token>" }` → `204`. `installationId` trùng `X-Installation-Id`. Một bản cài thuộc nhiều nhất một user: đăng ký lại thì chuyển sang user mới.
- `DELETE` cùng đường dẫn → `204`. Gọi **trước** khi đăng xuất. Server cũng tự gỡ khi phiên đăng nhập bị xóa hoặc FCM báo token hỏng.
- Gọi PUT sau đăng nhập, khi FCM đổi token, và khi mở app nếu token hoặc user khác lần gửi thành công gần nhất.
- Cả hai cần Bearer. `installationId` không phải UUID hoặc khác `X-Installation-Id` → `400 invalid_parameter` (`fields: ["installationId"]`). `PUT` cần `X-App-Platform: android`, khác → `400 invalid_parameter` (`fields: ["X-App-Platform"]`). `token`: 1–4096 ký tự ASCII in được, không khoảng trắng; sai → `400 invalid_body` (`fields: ["token"]`). Phiên đăng nhập của access token không còn → `401`.
- Một token cũng chỉ thuộc một bản cài: xuất hiện ở bản cài khác thì chuyển sang đó. Mỗi user tối đa 10 bản cài có token, quá thì bỏ cái cũ nhất.
- `DELETE` chỉ gỡ token của chính user đó; không có gì để gỡ vẫn `204`. Phiên bị xóa theo cách nào (đăng xuất, thu hồi, refresh bị dùng lại, hết hạn, xóa tài khoản) token cũng đi theo: đăng nhập lại phải `PUT` lại.

Tin FCM chỉ có `data`, mọi giá trị là chuỗi:

```json
{ "type": "crm_message", "messageId": "0194a0b1-...", "category": "promotion", "title": "Quà vẫn chờ bạn",
  "body": "Thẻ trong giỏ sắp hết.", "imageUrl": "", "link": "rewards/cart" }
```

App cũ bỏ qua `type` này (§10.3). Client bỏ qua nếu chưa đăng nhập. Bấm → mở `link` và ghi `push_opened` với `messageId`. Notification channel riêng: `crm_promotion`, `crm_service`.

- Luôn đủ 7 khóa; `imageUrl` / `link` rỗng nghĩa là không có (link rỗng: mở app). `category` chọn notification channel. Chữ đã thay biến, theo ngôn ngữ như §21.1. Không có nút.
- `android.priority = HIGH`, `ttl` = thời gian còn lại của tin, không collapse key. Client bỏ qua tin trùng `messageId`.
- `messageId` của push **khác** `id` của tin in-app (nếu chiến dịch dùng cả hai kênh). Tin đã hiện / bấm / đóng trong app thì không push nữa; `push_opened` thì tin in-app cùng lần gửi không hiện nữa. Server nhận ra `push_opened` chỉ khi sự kiện gửi kèm user đó (§15.5) và cờ `event_tracking` cho phép; `messageId` của user khác bị bỏ qua.
- **Luật gửi** (chỉ push): giờ yên lặng 22:00–08:00 giờ VN (chờ tới 08:00, quá hạn thì bỏ); tin `promotion` tối đa 2 trong 24 giờ và 5 trong 7 ngày (cửa sổ trượt) cho một user; mỗi máy nhiều nhất một lần. Push **không** phụ thuộc cờ `inapp_message`.

## 22. Deeplink dùng chung (Phase 3)

Phần sau `<scheme>://`. Server chỉ dùng các đường dẫn trong bảng này và các đường dẫn đã có (`home`, `favourite`, `me`, `pokemon/{id}`).

| Đường dẫn | Màn | Cờ | Đợt |
|---|---|---|---|
| `me/credit` | Credit: số dư, nạp, lịch sử | `credit_balance` hoặc `topup` | 0 |
| `explore` | Tab Explore (**không cần đăng nhập**) | – | 1 |
| `quiz` | Quiz | `quiz` | 1 |
| `chatbot` | Chatbot | `chatbot` | 2 |
| `rewards`, `rewards/cart` | Kho quà, giỏ | `rewards` | 3 |
| `collection` | Bộ sưu tập | `collection` | 3b |
| `me/subscription` | Gói thành viên | `subscription` | 4 |

Tất cả cần đăng nhập, trừ `explore`. Cờ đang tắt → mở Home và báo "Tính năng tạm dừng".
