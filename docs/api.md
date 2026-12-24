# Poke Poke Backend — REST API v1

> Hợp đồng giữa backend và mọi client (Android: repo `pokepoke-android`; iOS: repo `pokepoke-ios`, chỉ chạy simulator; web). Quy ước chung: [plan.md §9](plan.md#9-quy-ước-api-chung). Base URL: dev `https://dev.pokepoke-khang.duckdns.org/`, qa `https://qa.pokepoke-khang.duckdns.org/`, prod `https://pokepoke-khang.duckdns.org/` (README.md §Môi trường); test local: `httptest`. Cột **Phase** cho biết endpoint có từ phase nào; client Phase 1 chỉ dùng endpoint Phase 1.
>
> Header client gửi kèm mọi request: `Accept-Language: en|vi` (ngôn ngữ email OTP), `X-Device-Name: Pixel 9` (hiển thị ở danh sách phiên), `Authorization: Bearer <accessToken>` (khi đã đăng nhập), `X-App-Platform: android|ios` và `X-App-Version: 1.6.0` (§12: server từ chối bản quá cũ bằng `426 update_required`).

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
| 403 | `reauth_failed`; (P2) `email_not_verified` |
| 404 | `pokemon_not_found`, `not_found` |
| 409 | `favourite_limit_reached`, `account_conflict`; (P2) `two_factor_already_enabled`, `two_factor_not_set_up` |
| 413 | `payload_too_large` |
| 426 | `update_required` (mọi endpoint trừ ngoại lệ ở §12.2; kèm `minVersion`, `updateUrl`) |
| 429 | `rate_limited` (kèm `Retry-After`); (P2) `otp_cooldown` |
| 500 | `internal_error` (không lộ chi tiết) |
| 502 | `upstream_unavailable` |
| 503 | `not_ready` |

Field phụ tùy lỗi: `attemptsLeft` (`invalid_otp`, `invalid_mfa_code`), `fields` (`invalid_body`: danh sách field sai), `minVersion` + `updateUrl` (`update_required`).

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
