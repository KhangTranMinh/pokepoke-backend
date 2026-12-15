# Poke Poke Backend — Danh sách task

> `Bxx` (backend) và `Dxx` (deploy) làm ở **repo backend** `pokepoke-backend`. Quy trình: mỗi task một branch + đúng 1 commit `Bxx: <tóm tắt>` + PR, chỉ user merge, quyết định ghi vào [decisions.md](decisions.md). Chi tiết quy trình: `CLAUDE.md` ở gốc repo. Không có task của client: client tự lập task từ [api.md](api.md) (Android: [api.md §9](api.md#9-gợi-ý-tích-hợp-android-phase-1)).
>
> **Làm theo đúng thứ tự trong bảng dưới** (không theo số task): deploy sớm bản chỉ có `/health` để học deploy khi code còn đơn giản.
>
> DoD chung của `Bxx`: `go vet ./...`, `golangci-lint run`, `go test -race -cover ./...` xanh, coverage ≥ 80% (không tính `cmd/`); API khớp [api.md](api.md); log không chứa secret / token. Test chỉ chạy local (PokeAPI / Google giả), không cần mạng.
>
> `Dxx`: agent viết file trong `deploy/` + hướng dẫn, chạy thử được phần nào ở local (vd. `caddy validate`, `shellcheck`, `systemd-analyze verify`); **user** chạy trên VPS và xác nhận DoD.

## Phase 1: app Android dùng được hoàn toàn với backend

| # | Task | Mốc |
|---|---|---|
| 1 | D01 ✅ | VPS an toàn |
| 2 | B01 ✅ | Khung Go + CI |
| 3 | D02 ✅ → D03 ✅ | `https://pokepoke-{dev,qa,prod}.duckdns.org/health/live` → 200 |
| 4 | B02 ✅ → D11 ✅ → B03 ✅ → B04 ✅ → B05 ✅ → B06 ✅ → B07 ✅ | API Pokémon đủ; app có thể bỏ PokeAPI. D11 (Caddy nhiều app) chen sau B02 vì VPS sắp chứa thêm app thứ hai |
| 5 | D04 ✅ → B08 ✅ → B09 ✅ | Đăng nhập Google thật |
| 6 | B10 ✅ | Favourite trên server |
| 7 | D05 ✅ | Backup prod + đã thử restore → **xong Phase 1** (2026-12-09) |

### Deploy

- [x] **D01: Chuẩn bị VPS.** Xong 2026-12-08: [vps-setup.md](vps-setup.md) (từng lệnh + lý do). Kết quả: SSH key vào `deploy`, root / mật khẩu bị từ chối, 22 / 80 / 443 mở ở cả tường lửa nhà cung cấp và `ufw`, fail2ban, unattended-upgrades, swap 1 GB, UTC; DuckDNS `pokepoke-{dev,qa,prod}.duckdns.org` → `221.121.0.96`.
- [x] **D02: Caddy + HTTPS 3 tên miền.** Xong 2026-12-08 (user xác nhận DoD): Caddy v2.11.9 chạy; 3 tên miền có cert Let's Encrypt hợp lệ (đến 2027-03-08), HTTPS → 502 (chưa có backend), HTTP → 308 sang HTTPS; log lệnh: [vps-setup.md §9](vps-setup.md#9-phần-4--d02-caddy--https-cho-3-tên-miền). `deploy/Caddyfile` (deploy.md §7), hướng dẫn cài Caddy. DoD (user): 3 tên miền có cert hợp lệ (`curl -I https://...`), `http://` tự chuyển sang `https://`, `caddy validate` sạch.
- [x] **D03: systemd + deploy tay.** Xong 2026-12-08 (user xác nhận DoD, reviewer kiểm): smoke xanh cả dev / qa / prod; `pokepoke-backend@{dev,qa,prod}` `active` + `enabled`; `ss -tln` chỉ `127.0.0.1:8081/8082/8083`; cả 3 env chạy release `46da2ff`; rollback thử ở dev (deploy `46da2ff-dirty-20261208093615` → về `46da2ff`, smoke xanh); `sudo reboot` 09:37:47 UTC → cả 3 tự chạy lại, smoke xanh. Log lệnh: [vps-setup.md §10](vps-setup.md#10-phần-5--d03-systemd--deploy-tay). Sửa ở B02: rollback hoán đổi `current` ↔ `previous` (`deploy.sh <env> --rollback`). User hệ thống + thư mục (deploy.md §5), `deploy/pokepoke-backend@.service`, `deploy/env/{dev,qa,prod}.env.example`, `deploy/deploy.sh <env> [<version>]` (build, `scp`, symlink `current` / `previous`, restart, smoke, dọn release cũ), `deploy/smoke.sh` (lúc này chỉ kiểm `/health/live`; mở rộng dần theo task sau), `deploy/install.md`, `deploy/bootstrap.md` (bản rút gọn của [vps-setup.md §12](vps-setup.md#12-dựng-lại-từ-đầu-tóm-tắt-lệnh)). DoD (user): 3 env chạy bản B01, smoke xanh; `sudo reboot` → cả 3 tự chạy lại; rollback bằng `previous` đã thử; `ss -tlnp` chỉ thấy backend ở `127.0.0.1`.
- [x] **D11: Caddy cho nhiều app.** Xong 2026-12-08 (user xác nhận DoD, reviewer kiểm chỉ-đọc): `/etc/caddy/Caddyfile` = `import sites/*.caddy`; `/etc/caddy/sites/pokepoke.caddy` đã cài; `caddy validate` sạch, `reload` OK; smoke OK dev / qa / prod; log mới `/var/log/caddy/pokepoke-{dev,qa,prod}.access.log` đang được ghi; log cũ `{dev,qa,prod}.access.log*` đã xóa; giữ tạm `/etc/caddy/Caddyfile.d02.bak`. Log lệnh: [vps-setup.md §10b](vps-setup.md#10b-d11-caddy-chia-file-theo-app). Làm sau B02, trước B03. `deploy/Caddyfile` thu gọn thành file gốc (`import sites/*.caddy`, repo backend sở hữu); cấu hình pokepoke chuyển sang `deploy/caddy/sites/pokepoke.caddy` (snippet `pokepoke_app`, log `/var/log/caddy/pokepoke-<env>.access.log`); `install.md` mục D11, cập nhật `bootstrap.md`, `vps-setup.md`, deploy.md §5 / §7 / §7.1. Sửa kèm: B02 dùng `sudo grep -q` khi kiểm `DB_PATH` (`/etc/pokepoke` là root 700). DoD (user): `caddy validate` sạch, `reload` xong 3 tên miền vẫn `/health/live` 200 qua HTTPS (smoke xanh), có file `pokepoke-<env>.access.log` đang được ghi. **Quy ước nhiều app** (deploy.md §7.1): mỗi app một user hệ thống, `/opt|/etc|/var/lib|/srv/<app>`, unit systemd riêng có `MemoryMax`, dải cổng localhost riêng (pokepoke 8081–8089, hanzi 8091–8099...), `/etc/caddy/sites/<app>.caddy` do repo của app đó quản lý, log `/var/log/caddy/<app>-*.log`, tên snippet có tiền tố app.
- [x] **D04: Google Cloud.** Xong 2026-12-09 (user xác nhận DoD): Web client ID của `pokepoke2026` (dev / qa / stg) và `pokepoke2026-prod` (prod) đã điền vào env file và vào `configs/env/config.toml` của app (T25c); Android OAuth client cho `com.khangtm.pokepoke.dev`, `.qa`, `.stg`, `com.khangtm.pokepoke` đã tạo; đăng nhập Google thật từ app `devDebug` → `POST /v1/auth/google` thành công (user + session tạo trên dev), tab Me hiện đúng tên / email. Chưa kiểm bản prod (làm cùng D05). Hướng dẫn theo deploy.md §6 cho 2 project (`pokepoke2026`: dev / qa; `pokepoke2026-prod`: prod). DoD (user): consent screen Testing + test user; có Web client ID mỗi project, điền vào env file; Android OAuth client cho `.dev`, `.qa`, `.stg`, prod. (Kiểm ID token thật sau B09 bằng app dev.)
- [x] **D05: Backup DB prod.** Xong 2026-12-09 (user xác nhận DoD): app prod 1.3.0 đăng nhập Google được (Android OAuth client của khóa release đúng) và thêm favourite; `pokepoke-backup` chạy tay trên VPS ra `prod-<ngày>.db.gz`; `deploy/pull-backup.sh` kéo về Mac, `integrity_check` = ok; restore vào dev theo `deploy/restore.md` §2, smoke dev xanh; app dev đăng nhập cùng tài khoản Google → đúng user, favourite thêm ở prod còn đủ. `deploy/backup-prod.sh` + cron, `deploy/pull-backup.sh` (Mac), `deploy/restore.md` (deploy.md §9). DoD (user): có file backup ngày hôm nay trên VPS và trên Mac; restore thử trên dev thành công (`integrity_check` = ok, đăng nhập + favourite còn).

### Backend

- [x] **B01: Khung project.** `go.mod` (pin Go stable mới nhất), `cmd/server`, `internal/config` (env + validate, thiếu biến bắt buộc → thoát với thông báo rõ; `ENV` ∈ `local|dev|qa|prod`), `internal/httpx` (middleware request id, `slog` JSON, recover, giới hạn body 16 KB, `writeJSON` / `writeError` theo api.md §7), `/health/live`, graceful shutdown (`SIGTERM`, ≤ 10 s), `-X main.version` (log khi khởi động), `Makefile` (`run`, `test`, `lint`, `ci` = toàn bộ kiểm tra như CI, `build-linux`), `.golangci.yml`, `.env.example`, cập nhật bảng lệnh trong `CLAUDE.md` theo `Makefile`, GitHub Actions `ci.yml` (deploy.md §10.2 phần CI).
  Test: health 200; panic trong handler → 500 `internal_error`, không lộ chi tiết; mọi response có `X-Request-Id`; body quá lớn → 413; thiếu biến env → lỗi rõ ràng.
- [x] **B02: SQLite + migration.** `internal/db` (`Open` với pragma plan.md §4, pool ghi 1 connection + pool đọc), `goose` nhúng, `sqlc.yaml`, migration `001_pokemon.sql`, `/health/ready`.
  Test: migration chạy từ DB rỗng và chạy lại không lỗi; `/health/ready` 503 `not_ready` khi catalog chưa sync, 200 khi đã sync; ghi song song từ nhiều goroutine không gặp `SQLITE_BUSY`.
- [x] **B03: PokeAPI client + mapper.** Timeout, retry (3 lần, backoff), giới hạn song song, User-Agent `pokepoke-backend`. DTO + mapper sang response api.md §3.2. JSON mẫu thật ở `testdata/pokeapi/`.
  Test: map đủ trường (types theo slot, ability hidden, stats, cây tiến hóa nhiều nhánh như Eevee, không tiến hóa, `evolution_details` rỗng); 404; 5xx → retry; timeout.
- [x] **B04: Catalog sync + list.** `CatalogSync` (plan.md §5.1), job định kỳ có `context`, `GET /v1/pokemon`, `Cache-Control` + `ETag`. Smoke: thêm list.
  Test: upsert idempotent, item biến mất bị ẩn, phân trang, `offset >= total`, limit sai → 400, `If-None-Match` → 304.
- [x] **B05: Detail read-through + warmup.** `GET /v1/pokemon/{id}`, TTL 30 ngày + làm mới nền, `singleflight`, warmup 4 song song, cập nhật `pokemon.types`. Smoke: thêm detail.
  Test: cache hit không gọi PokeAPI; 10 request song song cùng id chỉ gọi 3 API một lần; PokeAPI lỗi khi có / không có bản cũ (200 / 502); id lạ → 404; warmup bỏ qua id lỗi.
- [x] **B06: Cache ảnh.** `internal/images` (tải, ghi nguyên tử, thumbnail 256 px, quyền file 644), `ImageCacheJob`, `image_status`, URL theo trạng thái (plan.md §5.3), `SERVE_IMAGES`. Smoke: thêm tải ảnh.
  Test: tải OK → `cached` + file đúng kích thước; 404 → `missing` + placeholder; lỗi mạng → vẫn `pending` + placeholder; tải theo thứ tự `position`; mọi URL trong response đều bắt đầu bằng `PUBLIC_IMAGE_BASE_URL`; `placeholder.png` được ghi khi khởi động.
- [x] **B07: Fuzzy search.** Index trong bộ nhớ, chấm điểm theo plan.md §6, `GET /v1/pokemon/search`. Smoke: thêm search.
  Test (bảng): `pikachu` exact đứng đầu, `pika` tiền tố, `pikahcu` / `charzard` / `bulbsaur` gõ sai vẫn ra, `25` theo id, `q` rỗng / quá dài → 400, không khớp → `[]`; index dựng lại sau sync.
- [x] **B08: Session + `/v1/me`.** Migration `002_auth.sql` (Phase 1: `users`, `user_identities`, `sessions`; plan.md §4); session token (plan.md §7.1: 32 byte, lưu SHA-256, sliding 60 ngày, ghi `last_used_at` ≤ 1 lần / giờ); middleware Bearer (`401 unauthorized` + `WWW-Authenticate`); `POST /v1/auth/logout`, `GET` / `PATCH /v1/me`, `GET /v1/me/sessions`, `DELETE /v1/me/sessions/{id}`; rate limit theo IP thật sau Caddy (plan.md §7.7); job dọn session hết hạn. Smoke: thêm `/v1/me` không token → 401.
  Test (tạo user / session trực tiếp qua store, `Clock` giả): token đúng / sai / hết hạn / đã logout → 401; sliding gia hạn và chỉ ghi DB ≤ 1 lần / giờ; logout token lạ vẫn 204; danh sách phiên có `current`; xóa phiên của user khác → 404; `displayName` sai → 400; rate limit → 429 + `Retry-After`; `X-Forwarded-For` chỉ được tin khi đến từ `127.0.0.1`; log không chứa token (handler `slog` ghi vào buffer).
- [x] **B09: Đăng nhập Google + xóa tài khoản.** Interface `GoogleVerifier` (bản thật dùng `idtoken.Validate`, kiểm `aud` thuộc `GOOGLE_CLIENT_IDS` theo plan.md §2), `POST /v1/auth/google` (nhánh Phase 1 của plan.md §7.3), `reauth` dạng `googleIdToken` (plan.md §7.6a), `DELETE /v1/me`.
  Test với verifier giả: token sai / `aud` không thuộc danh sách / hết hạn / `email_verified=false` → 401; identity có sẵn → đúng user, không tạo mới; user mới → tạo user (đã xác thực, không mật khẩu, `displayName` = `name`) + identity + session; email trùng user khác không có identity này → 409 `account_conflict`; `reauth` đúng → xóa user cascade (session, identity); `reauth` của tài khoản Google khác / `iat` quá 5 phút → 403 `reauth_failed`; log không chứa ID token.
  DoD thêm (user, sau deploy dev + D04): đăng nhập bằng app flavor `dev` thật → `authenticated`.
- [x] **B10: Favourite.** Migration `003_favourite.sql`, 3 endpoint (api.md §6), giới hạn 2.000.
  Test: PUT idempotent giữ `addedAt`; DELETE idempotent; thứ tự mới nhất trước; pokemon lạ → 404; quá giới hạn → 409; user A không thấy dữ liệu user B; xóa user → xóa favourite; item trả đủ ảnh + types như list.

## Phase 1b: push Pokémon ngẫu nhiên

Thứ tự: **B13 → D12** (D12 cài key + unit, rồi deploy B13 lần lượt dev → qa → prod). Repo app làm task push riêng (Txx) theo [api.md §10](api.md#10-push-notification-pokémon-ngẫu-nhiên-phase-1b).

- [x] **B13: Push Pokémon ngẫu nhiên.** Đọc plan.md §4 (`004_push.sql`), §8a, §10 (`FCM_PROJECT_ID`, `FCM_CREDENTIALS_FILE`, `PUSH_TOPICS`), §11; api.md §10. Migration `004_push.sql`; `internal/push` (`Sender` + bản FCM HTTP v1 qua `google.golang.org/api/fcm/v1`, `RandomPokemonJob`); config + validate; nối vào `cmd/server` (tắt khi `PUSH_TOPICS` rỗng); `deploy/env/<env>.env.example` thêm biến (dạng comment), `deploy/pokepoke-backend@.service` thêm `LoadCredential` (deploy.md §8.1); smoke không đổi.
  Test: như hàng "Push (1b)" ở plan.md §11; HTTP test bản FCM thật bằng `httptest.Server` (đúng URL `projects/<id>/messages:send`, đúng body api.md §10.3, map 4xx / 5xx).
- [ ] **D12: FCM service account + deploy push.** deploy.md §6a. DoD (user): 3 file key trên VPS (root 600), unit có `LoadCredential`, cả 3 env `active`; dev đặt `PUSH_TOPICS=random-pokemon-dev=5m` → app dev nhận push mỗi 5 phút, bấm mở đúng Details; trả dev về `12h`; qa / prod log có dòng gửi ở mốc kế tiếp (prod: app prod nhận tin).

## Phase 1c: heartbeat + dashboard giám sát

Thứ tự: **B14 → B15 → D13**. Đọc plan.md §8b trước. App làm task gửi heartbeat riêng (Android: repo `pokepoke-android`; iOS: repo `pokepoke-ios`) theo [api.md §11](api.md#11-heartbeat-của-client-phase-1c).

- [x] **B14: Heartbeat client.** Migration `005_heartbeat.sql` (plan.md §4); `internal/heartbeat` (handler, service, dọn > 90 ngày trong job dọn hằng ngày); `POST /v1/heartbeat` (api.md §11): auth tùy chọn (Bearer sai không 401); smoke thêm một heartbeat mẫu (`platform` = `android`, `flavor` = env, `deviceModel` = `smoke`).
  Test: hàng "Heartbeat (1c)" ở plan.md §11.
- [x] **B15: Dashboard `/admin`.** `internal/jobstatus` (nối vào mọi job nền hiện có), `internal/logbuf` (bọc slog handler, 2.000 dòng), `internal/admin` (đăng nhập + 4 trang theo plan.md §8b, template + CSS `embed`); config `ADMIN_USERNAME`, `ADMIN_PASSWORD_HASH` (validate là bcrypt hợp lệ, sai → thoát lúc khởi động); `golang.org/x/crypto/bcrypt` (module đã có gián tiếp, chuyển thành trực tiếp); `deploy/env/<env>.env.example` + `.env.example` thêm biến (dạng comment); smoke thêm kiểm `/admin` không trả 200 khi chưa đăng nhập.
  Test: hàng "Dashboard (1c)" ở plan.md §11.
- [ ] **D13: Bật dashboard.** deploy.md §6b. DoD (user): 3 env có `ADMIN_PASSWORD_HASH` riêng; deploy B14 + B15 dev → qa → prod, smoke xanh; đăng nhập `/admin` cả 3 env, thấy Tổng quan / Thiết bị / Push / Log; sai mật khẩu 6 lần liền → 429; app dev (Android hoặc iOS simulator) mở lên → hiện ở trang Thiết bị.

## Phase 2: đủ tính năng tài khoản + vận hành tự động

Thứ tự: D09 → B11 → B12; D06–D08 xen kẽ bất kỳ lúc nào.

- [ ] **D06: Litestream → R2** (deploy.md §10.1). DoD: có replica trên R2; restore thử thành công. Thay `pull-backup.sh` làm nguồn backup chính.
- [ ] **D07: CI/CD deploy** (deploy.md §10.2). DoD: deploy dev / qa / prod bằng Actions thành công (prod cần user duyệt); smoke fail giả lập → tự rollback.
- [ ] **D08: Giám sát** (deploy.md §10.3). DoD: tắt backend prod → nhận cảnh báo ≤ 10 phút.
- [ ] **D09: Gmail SMTP** (deploy.md §10.4). DoD: email thử từ VPS tới Gmail / Outlook không vào spam.
- [ ] **B11: Email + mật khẩu + OTP.** Migration `006_email_otp.sql` (004 push, 005 heartbeat); Argon2id; `Mailer` (`log` + SMTP) với template en / vi; `register`, `email/verify`, `login`, `otp/request`, `otp/verify`, `password/reset`, `PUT /v1/me/password`; `reauth` dạng `password` / `emailOtp`; Google login nhánh 3 / 4 (liên kết với tài khoản email, plan.md §7.3) thay cho `409 account_conflict`; email thông báo sự kiện bảo mật; job dọn OTP.
  Test: validate email / mật khẩu / displayName; email trùng → vẫn 202 + email "đã có tài khoản"; OTP đúng / sai (`attemptsLeft`) / hết hạn / quá 5 lần / mã cũ bị hủy khi có mã mới / cooldown 60 s / giới hạn theo giờ; login sai email và sai mật khẩu trả cùng lỗi; `email_not_verified` tự gửi OTP; reset mật khẩu xóa mọi session; đổi mật khẩu giữ phiên hiện tại; `reauth` đủ dạng; liên kết Google đủ 5 nhánh; log không chứa mật khẩu / OTP.
- [ ] **B12: 2FA TOTP.** Migration `007_mfa.sql`; mã hóa secret AES-GCM (`DATA_KEY`), `mfa_challenges`, `recovery_codes`, `setup` / `enable` / `DELETE` / `recovery-codes`, `POST /v1/auth/mfa`; mọi luồng đăng nhập (kể cả Google) trả `mfa_required` khi đã bật; `reauth` dạng `totpCode`.
  Test (`Clock` giả): mã đúng / lệch ±1 bước / lệch 2 bước bị từ chối / dùng lại cùng mã bị từ chối; `mfaToken` hết hạn / quá 5 lần; mã khôi phục dùng một lần, `recoveryCodesLeft` giảm; bật 2FA xóa session khác; setup lại khi đã bật → 409; secret trong DB không phải plaintext.
- [ ] **D10 (tùy chọn): Docker** (deploy.md §10.5).
