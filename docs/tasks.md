# Danh sách task

> `Bxx` là backend, `Dxx` là deploy. Quy trình (mỗi task một branch, một commit, một PR, chỉ user merge): `CLAUDE.md` ở gốc repo. Quyết định trong lúc làm: [decisions.md](decisions.md). Task của app nằm ở repo của app.
>
> DoD chung của `Bxx`: `go vet ./...`, `golangci-lint run`, `go test -race -cover ./...` xanh, coverage ≥ 80% (không tính `cmd/`); API khớp [api.md](api.md); log không chứa secret / token. Test chỉ chạy local (PokeAPI / Google giả), không cần mạng.
>
> `Dxx`: agent viết file trong `deploy/` + hướng dẫn, chạy thử được phần nào ở local (vd. `caddy validate`, `shellcheck`, `systemd-analyze verify`); **user** chạy trên VPS và xác nhận DoD.

## Trạng thái

| Phase | Nội dung | Trạng thái |
|---|---|---|
| 1 | API Pokémon, đăng nhập Google, favourite, deploy 3 môi trường, backup | ✅ 2026-12-09 |
| 1b | Push Pokémon ngẫu nhiên | ✅ 2026-12-15 |
| 1c | Heartbeat, dashboard `/admin` | ✅ 2026-12-15 |
| 1d | Dựng VPS và restore bằng script, backup tự động về Mac | ✅ |
| 1e | Access token JWT, refresh token | ✅ 2026-12-22 |
| 1f | Deploy tự động, secret từ Mac, giám sát, mỗi env một user | ✅ trừ diễn tập VPS mới của D21 (⏸ hoãn) |
| 1g | Phiên bản app tối thiểu | ✅ 2026-12-24 |
| 3 | Cờ tính năng, credit, sự kiện, quiz, chatbot, kho quà, thanh toán giả lập, CRM (B25–B57) | ✅ đã merge vào `main` |
| – | [Kiểm hợp đồng API tự động](#hợp-đồng-api-kiểm-tra-tự-động) (B58, B59) | Chờ user nói làm |
| 2 | Email + mật khẩu, OTP, 2FA, Litestream (D15, D18, B16, B17, D19) | ⏸ hoãn (user, 2026-12-31) |

Ngoài phạm vi: Apple / Facebook login, OTP qua SMS, passkey, push thật trên iOS (cần tài khoản Apple Developer trả phí), nhiều tài khoản admin.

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

Ngày 2026-12-22 các task chưa làm được đánh số lại: B11 / B12 cũ → **B16 / B17**, D06–D10 cũ → **D15–D19**. Tài liệu viết trước ngày đó dùng số cũ.

### Deploy

- [x] **D01: Chuẩn bị VPS.** Xong 2026-12-08: [vps-setup.md](archive/vps-setup.md) (từng lệnh + lý do). Kết quả: SSH key vào `deploy`, root / mật khẩu bị từ chối, 22 / 80 / 443 mở ở cả tường lửa nhà cung cấp và `ufw`, fail2ban, unattended-upgrades, swap 1 GB, UTC; DuckDNS `pokepoke-{dev,qa,prod}.duckdns.org` → `221.121.0.96`.
- [x] **D02: Caddy + HTTPS 3 tên miền.** Xong 2026-12-08 (user xác nhận DoD): Caddy v2.11.9 chạy; 3 tên miền có cert Let's Encrypt hợp lệ (đến 2027-03-08), HTTPS → 502 (chưa có backend), HTTP → 308 sang HTTPS; log lệnh: [vps-setup.md §9](archive/vps-setup.md#9-phần-4--d02-caddy--https-cho-3-tên-miền). `deploy/Caddyfile` (deploy.md §7), hướng dẫn cài Caddy. DoD (user): 3 tên miền có cert hợp lệ (`curl -I https://...`), `http://` tự chuyển sang `https://`, `caddy validate` sạch.
- [x] **D03: systemd + deploy tay.** Xong 2026-12-08 (user xác nhận DoD, reviewer kiểm): smoke xanh cả dev / qa / prod; `pokepoke-backend@{dev,qa,prod}` `active` + `enabled`; `ss -tln` chỉ `127.0.0.1:8081/8082/8083`; cả 3 env chạy release `46da2ff`; rollback thử ở dev (deploy `46da2ff-dirty-20261208093615` → về `46da2ff`, smoke xanh); `sudo reboot` 09:37:47 UTC → cả 3 tự chạy lại, smoke xanh. Log lệnh: [vps-setup.md §10](archive/vps-setup.md#10-phần-5--d03-systemd--deploy-tay). Sửa ở B02: rollback hoán đổi `current` ↔ `previous` (`deploy.sh <env> --rollback`). User hệ thống + thư mục (deploy.md §5), `deploy/pokepoke-backend@.service`, `deploy/env/{dev,qa,prod}.env.example`, `deploy/deploy.sh <env> [<version>]` (build, `scp`, symlink `current` / `previous`, restart, smoke, dọn release cũ), `deploy/smoke.sh` (lúc này chỉ kiểm `/health/live`; mở rộng dần theo task sau), `deploy/install.md`, `deploy/bootstrap.md` (bản rút gọn của [vps-setup.md §13](archive/vps-setup.md#13-dựng-lại-từ-đầu-tóm-tắt-lệnh)). DoD (user): 3 env chạy bản B01, smoke xanh; `sudo reboot` → cả 3 tự chạy lại; rollback bằng `previous` đã thử; `ss -tlnp` chỉ thấy backend ở `127.0.0.1`.
- [x] **D11: Caddy cho nhiều app.** Xong 2026-12-08 (user xác nhận DoD, reviewer kiểm chỉ-đọc): `/etc/caddy/Caddyfile` = `import sites/*.caddy`; `/etc/caddy/sites/pokepoke.caddy` đã cài; `caddy validate` sạch, `reload` OK; smoke OK dev / qa / prod; log mới `/var/log/caddy/pokepoke-{dev,qa,prod}.access.log` đang được ghi; log cũ `{dev,qa,prod}.access.log*` đã xóa; giữ tạm `/etc/caddy/Caddyfile.d02.bak`. Log lệnh: [vps-setup.md §10b](archive/vps-setup.md#10b-d11-caddy-chia-file-theo-app). Làm sau B02, trước B03. `deploy/Caddyfile` thu gọn thành file gốc (`import sites/*.caddy`, repo backend sở hữu); cấu hình pokepoke chuyển sang `deploy/caddy/sites/pokepoke.caddy` (snippet `pokepoke_app`, log `/var/log/caddy/pokepoke-<env>.access.log`); `install.md` mục D11, cập nhật `bootstrap.md`, `vps-setup.md`, deploy.md §5 / §7 / §7.1. Sửa kèm: B02 dùng `sudo grep -q` khi kiểm `DB_PATH` (`/etc/pokepoke` là root 700). DoD (user): `caddy validate` sạch, `reload` xong 3 tên miền vẫn `/health/live` 200 qua HTTPS (smoke xanh), có file `pokepoke-<env>.access.log` đang được ghi. **Quy ước nhiều app** (deploy.md §7.1): mỗi app một user hệ thống, `/opt|/etc|/var/lib|/srv/<app>`, unit systemd riêng có `MemoryMax`, dải cổng localhost riêng (pokepoke 8081–8089, hanzi 8091–8099...), `/etc/caddy/sites/<app>.caddy` do repo của app đó quản lý, log `/var/log/caddy/<app>-*.log`, tên snippet có tiền tố app.
- [x] **D04: Google Cloud.** Xong 2026-12-09 (user xác nhận DoD): Web client ID của `pokepoke2026` (dev / qa / stg) và `pokepoke2026-prod` (prod) đã điền vào env file và vào `configs/env/config.toml` của app (T25c); Android OAuth client cho `com.khangtm.pokepoke.dev`, `.qa`, `.stg`, `com.khangtm.pokepoke` đã tạo; đăng nhập Google thật từ app `devDebug` → `POST /v1/auth/google` thành công (user + session tạo trên dev), tab Me hiện đúng tên / email. Chưa kiểm bản prod (làm cùng D05). Hướng dẫn theo deploy.md §6 cho 2 project (`pokepoke2026`: dev / qa; `pokepoke2026-prod`: prod). DoD (user): consent screen Testing + test user; có Web client ID mỗi project, điền vào env file; Android OAuth client cho `.dev`, `.qa`, `.stg`, prod. (Kiểm ID token thật sau B09 bằng app dev.)
- [x] **D05: Backup DB prod.** Xong 2026-12-09 (user xác nhận DoD): app prod 1.3.0 đăng nhập Google được (Android OAuth client của khóa release đúng) và thêm favourite; `pokepoke-backup` chạy tay trên VPS ra `prod-<ngày>.db.gz`; `deploy/pull-backup.sh` kéo về Mac, `integrity_check` = ok; restore vào dev theo `deploy/restore.md` §2, smoke dev xanh; app dev đăng nhập cùng tài khoản Google → đúng user, favourite thêm ở prod còn đủ. `deploy/backup-prod.sh` + cron, `deploy/pull-backup.sh` (Mac), `deploy/restore.md` (deploy.md §9). DoD (user): có file backup ngày hôm nay trên VPS và trên Mac; restore thử trên dev thành công (`integrity_check` = ok, đăng nhập + favourite còn).

### Backend

- [x] **B01: Khung project.** `go.mod` (pin Go stable mới nhất), `cmd/server`, `internal/config` (env + validate, thiếu biến bắt buộc → thoát với thông báo rõ; `ENV` ∈ `local|dev|qa|prod`), `internal/httpx` (middleware request id, `slog` JSON, recover, giới hạn body 16 KB, `writeJSON` / `writeError` theo api.md §7), `/health/live`, graceful shutdown (`SIGTERM`, ≤ 10 s), `-X main.version` (log khi khởi động), `Makefile` (`run`, `test`, `lint`, `ci` = toàn bộ kiểm tra như CI, `build-linux`), `.golangci.yml`, `.env.example`, cập nhật bảng lệnh trong `CLAUDE.md` theo `Makefile`, GitHub Actions `ci.yml` (deploy.md §9a phần CI).
  Test: health 200; panic trong handler → 500 `internal_error`, không lộ chi tiết; mọi response có `X-Request-Id`; body quá lớn → 413; thiếu biến env → lỗi rõ ràng.
- [x] **B02: SQLite + migration.** `internal/db` (`Open` với pragma design.md §4, pool ghi 1 connection + pool đọc), `goose` nhúng, `sqlc.yaml`, migration `001_pokemon.sql`, `/health/ready`.
  Test: migration chạy từ DB rỗng và chạy lại không lỗi; `/health/ready` 503 `not_ready` khi catalog chưa sync, 200 khi đã sync; ghi song song từ nhiều goroutine không gặp `SQLITE_BUSY`.
- [x] **B03: PokeAPI client + mapper.** Timeout, retry (3 lần, backoff), giới hạn song song, User-Agent `pokepoke-backend`. DTO + mapper sang response api.md §3.2. JSON mẫu thật ở `testdata/pokeapi/`.
  Test: map đủ trường (types theo slot, ability hidden, stats, cây tiến hóa nhiều nhánh như Eevee, không tiến hóa, `evolution_details` rỗng); 404; 5xx → retry; timeout.
- [x] **B04: Catalog sync + list.** `CatalogSync` (design.md §5.1), job định kỳ có `context`, `GET /v1/pokemon`, `Cache-Control` + `ETag`. Smoke: thêm list.
  Test: upsert idempotent, item biến mất bị ẩn, phân trang, `offset >= total`, limit sai → 400, `If-None-Match` → 304.
- [x] **B05: Detail read-through + warmup.** `GET /v1/pokemon/{id}`, TTL 30 ngày + làm mới nền, `singleflight`, warmup 4 song song, cập nhật `pokemon.types`. Smoke: thêm detail.
  Test: cache hit không gọi PokeAPI; 10 request song song cùng id chỉ gọi 3 API một lần; PokeAPI lỗi khi có / không có bản cũ (200 / 502); id lạ → 404; warmup bỏ qua id lỗi.
- [x] **B06: Cache ảnh.** `internal/images` (tải, ghi nguyên tử, thumbnail 256 px, quyền file 644), `ImageCacheJob`, `image_status`, URL theo trạng thái (design.md §5.3), `SERVE_IMAGES`. Smoke: thêm tải ảnh.
  Test: tải OK → `cached` + file đúng kích thước; 404 → `missing` + placeholder; lỗi mạng → vẫn `pending` + placeholder; tải theo thứ tự `position`; mọi URL trong response đều bắt đầu bằng `PUBLIC_IMAGE_BASE_URL`; `placeholder.png` được ghi khi khởi động.
- [x] **B07: Fuzzy search.** Index trong bộ nhớ, chấm điểm theo design.md §6, `GET /v1/pokemon/search`. Smoke: thêm search.
  Test (bảng): `pikachu` exact đứng đầu, `pika` tiền tố, `pikahcu` / `charzard` / `bulbsaur` gõ sai vẫn ra, `25` theo id, `q` rỗng / quá dài → 400, không khớp → `[]`; index dựng lại sau sync.
- [x] **B08: Session + `/v1/me`.** Migration `002_auth.sql` (Phase 1: `users`, `user_identities`, `sessions`; design.md §4); session token (design.md §7.1: 32 byte, lưu SHA-256, sliding 60 ngày, ghi `last_used_at` ≤ 1 lần / giờ); middleware Bearer (`401 unauthorized` + `WWW-Authenticate`); `POST /v1/auth/logout`, `GET` / `PATCH /v1/me`, `GET /v1/me/sessions`, `DELETE /v1/me/sessions/{id}`; rate limit theo IP thật sau Caddy (design.md §7.7); job dọn session hết hạn. Smoke: thêm `/v1/me` không token → 401.
  Test (tạo user / session trực tiếp qua store, `Clock` giả): token đúng / sai / hết hạn / đã logout → 401; sliding gia hạn và chỉ ghi DB ≤ 1 lần / giờ; logout token lạ vẫn 204; danh sách phiên có `current`; xóa phiên của user khác → 404; `displayName` sai → 400; rate limit → 429 + `Retry-After`; `X-Forwarded-For` chỉ được tin khi đến từ `127.0.0.1`; log không chứa token (handler `slog` ghi vào buffer).
- [x] **B09: Đăng nhập Google + xóa tài khoản.** Interface `GoogleVerifier` (bản thật dùng `idtoken.Validate`, kiểm `aud` thuộc `GOOGLE_CLIENT_IDS` theo design.md §2), `POST /v1/auth/google` (nhánh Phase 1 của design.md §7.3), `reauth` dạng `googleIdToken` (design.md §7.6a), `DELETE /v1/me`.
  Test với verifier giả: token sai / `aud` không thuộc danh sách / hết hạn / `email_verified=false` → 401; identity có sẵn → đúng user, không tạo mới; user mới → tạo user (đã xác thực, không mật khẩu, `displayName` = `name`) + identity + session; email trùng user khác không có identity này → 409 `account_conflict`; `reauth` đúng → xóa user cascade (session, identity); `reauth` của tài khoản Google khác / `iat` quá 5 phút → 403 `reauth_failed`; log không chứa ID token.
  DoD thêm (user, sau deploy dev + D04): đăng nhập bằng app flavor `dev` thật → `authenticated`.
- [x] **B10: Favourite.** Migration `003_favourite.sql`, 3 endpoint (api.md §6), giới hạn 2.000.
  Test: PUT idempotent giữ `addedAt`; DELETE idempotent; thứ tự mới nhất trước; pokemon lạ → 404; quá giới hạn → 409; user A không thấy dữ liệu user B; xóa user → xóa favourite; item trả đủ ảnh + types như list.

## Phase 1b: push Pokémon ngẫu nhiên

Thứ tự: **B13 → D12** (D12 cài key + unit, rồi deploy B13 lần lượt dev → qa → prod). Repo app làm task push riêng (Txx) theo [api.md §10](api.md#10-push-notification-pokémon-ngẫu-nhiên-phase-1b).

- [x] **B13: Push Pokémon ngẫu nhiên.** Đọc design.md §4 (`004_push.sql`), §8a, §10 (`FCM_PROJECT_ID`, `FCM_CREDENTIALS_FILE`, `PUSH_TOPICS`), §11; api.md §10. Migration `004_push.sql`; `internal/push` (`Sender` + bản FCM HTTP v1 qua `google.golang.org/api/fcm/v1`, `RandomPokemonJob`); config + validate; nối vào `cmd/server` (tắt khi `PUSH_TOPICS` rỗng); `deploy/env/<env>.env.example` thêm biến (dạng comment), `deploy/pokepoke-backend@.service` thêm `LoadCredential` (deploy.md §8.1); smoke không đổi.
  Test: như hàng "Push (1b)" ở design.md §11; HTTP test bản FCM thật bằng `httptest.Server` (đúng URL `projects/<id>/messages:send`, đúng body api.md §10.3, map 4xx / 5xx).
- [x] **D12: FCM service account + deploy push.** deploy.md §6a. DoD (user): 3 file key trên VPS (root 600), unit có `LoadCredential`, cả 3 env `active`; dev đặt `PUSH_TOPICS=random-pokemon-dev=5m` → app dev nhận push mỗi 5 phút, bấm mở đúng Details; trả dev về `12h`; qa / prod log có dòng gửi ở mốc kế tiếp (prod: app prod nhận tin).

## Phase 1c: heartbeat + dashboard giám sát

Thứ tự: **B14 → B15 → D13**. Đọc design.md §8b trước. App làm task gửi heartbeat riêng (Android: repo `pokepoke-android`; iOS: repo `pokepoke-ios`) theo [api.md §11](api.md#11-heartbeat-của-client-phase-1c).

- [x] **B14: Heartbeat client.** Migration `005_heartbeat.sql` (design.md §4); `internal/heartbeat` (handler, service, dọn > 90 ngày trong job dọn hằng ngày); `POST /v1/heartbeat` (api.md §11): auth tùy chọn (Bearer sai không 401); smoke thêm một heartbeat mẫu (`platform` = `android`, `flavor` = env, `deviceModel` = `smoke`).
  Test: hàng "Heartbeat (1c)" ở design.md §11.
- [x] **B15: Dashboard `/admin`.** `internal/jobstatus` (nối vào mọi job nền hiện có), `internal/logbuf` (bọc slog handler, 2.000 dòng), `internal/admin` (đăng nhập + 4 trang theo design.md §8b, template + CSS `embed`); config `ADMIN_USERNAME`, `ADMIN_PASSWORD_HASH` (validate là bcrypt hợp lệ, sai → thoát lúc khởi động); `golang.org/x/crypto/bcrypt` (module đã có gián tiếp, chuyển thành trực tiếp); `deploy/env/<env>.env.example` + `.env.example` thêm biến (dạng comment); smoke thêm kiểm `/admin` không trả 200 khi chưa đăng nhập.
  Test: hàng "Dashboard (1c)" ở design.md §11.
- [x] **D13: Bật dashboard.** deploy.md §6b. DoD (user): 3 env có `ADMIN_PASSWORD_HASH` riêng; deploy B14 + B15 dev → qa → prod, smoke xanh; đăng nhập `/admin` cả 3 env, thấy Tổng quan / Thiết bị / Push / Log; sai mật khẩu 6 lần liền → 429; app dev (Android hoặc iOS simulator) mở lên → hiện ở trang Thiết bị.
- [x] **B18: Làm lại giao diện dashboard `/admin` + mô tả cho từng chỉ số.** Xong 2026-12-22: giao diện mới cho đăng nhập và 4 trang (thẻ chỉ số, pill trạng thái, màu theo env, dark mode, dùng được ở 390 px), mỗi chỉ số / cột có mô tả tiếng Anh, thời gian tương đối kèm UTC; không JavaScript, CSP và đăng nhập giữ nguyên; chỉ cần deploy như thường.
- [x] **B19: Bớt log của `/admin` + cache CSS dashboard.** Xong 2026-12-22: request `/admin`, `/admin/*` có status < 400 không còn ghi log `request` (4xx / 5xx vẫn ghi; Caddy access log giữ đủ), CSS liên kết bằng `?v=<version>` và được cache `immutable`, trang HTML vẫn `no-store`; chỉ cần deploy như thường.
- [x] **B20: Tab Traffic của dashboard.** Xong 2026-12-22: `internal/traffic` đếm request 24 giờ theo route (mẫu của `ServeMux`, không theo path thô), latency p50 / p95 từ histogram, trang `/admin/traffic` (thẻ chỉ số, biểu đồ cột theo giờ bằng CSS, bảng theo route); không tính request `/admin*`; số liệu trong RAM, mất khi restart. Chỉ cần deploy như thường.
- [x] **B21: Mục Machine trên trang Tổng quan + trạng thái backup.** Xong 2026-12-22: bộ nhớ process / máy, đĩa chứa DB, bản backup prod gần nhất (`internal/machine`); `deploy/backup-prod.sh` ghi file trạng thái, biến mới `BACKUP_STATUS_FILE` (chỉ prod). Trên VPS (user): cài lại script, thêm biến vào `prod.env`, chạy backup một lần, deploy (lệnh trong PR).
- [x] **B22: Tab Users (số liệu user / favourite).** Xong 2026-12-22: `/admin/users` với số user (tổng, mới 24 h / 7 / 30 ngày), phiên còn hạn, favourite (tổng, trung bình, top 10), biểu đồ 30 ngày user mới và bản cài mới; query qua `sqlc`, không migration. Chỉ cần deploy như thường.

## Phase 1d: chuyển VPS nhanh + backup tự động

Một task duy nhất. Mục tiêu: sau D14, user tự làm được 3 việc chỉ bằng tài liệu trong repo: **(1) dựng VPS Ubuntu mới đến 3 env chạy bằng vài lệnh**, **(2) backup prod tự động ra ngoài VPS**, **(3) restore một file backup vào env bất kỳ**. Không đổi code Go; không đổi gì trên VPS hiện tại ngoài những bước user tự chạy.

- [x] **D14: Dựng VPS mới bằng script + backup / restore tự động.** Xong 2026-12-22 (user xác nhận DoD; agent kiểm launchd trên Mac: job đã nạp, `last exit code = 0`, `~/pokepoke-backups/` có bản tự kéo về các ngày 2026-12-20 → 2026-12-22, `integrity_check` ok). Trang chính: [`docs/ops/runbook.md`](ops/runbook.md) (kịch bản A / B / C, launchd, mục «Kiểm DoD D14»). Đọc trước: `deploy/bootstrap.md`, `docs/vps-setup.md` §13, `deploy/install.md`, deploy.md §1.3 / §5 / §6a / §6b / §9, `deploy/restore.md`, deploy.md §7.1 (nhiều app).
  Phạm vi (agent viết, user chạy):
  1. **`deploy/bootstrap.sh`** (chạy trên VPS mới bằng `sudo`, Ubuntu 22.04 / 24.04, **idempotent**: chạy lại không hỏng, không đổi gì nếu đã đúng; có `--dry-run` chỉ in việc sẽ làm). Gộp phần dán tay của D01 (gói, user `deploy`, swap, UTC, `ufw`, sshd hardening có kiểm `sshd -t` và cảnh báo giữ phiên SSH, fail2ban, unattended-upgrades), D02 / D11 (Caddy từ kho chính thức, `/etc/caddy/sites/`, log), D03 (user `pokepoke`, thư mục, unit `pokepoke-backend@.service`, `enable` 3 env), D05 (`/usr/local/bin/pokepoke-backup` + cron 03:00 UTC, `/var/backups/pokepoke`). Không tạo / sinh secret: chỉ **kiểm** đủ `/etc/pokepoke/<env>.env` và `/etc/pokepoke/<env>-fcm.json` (tồn tại, root 600; không in nội dung), thiếu thì dừng và chỉ cách đưa lên.
  2. **`deploy/provision.sh <ssh-host>`** (chạy trên Mac): `scp` các file cần (bootstrap.sh, Caddyfile + `caddy/sites/pokepoke.caddy`, unit, backup-prod.sh) → chạy `bootstrap.sh` qua `ssh -t` → `deploy.sh` dev / qa / prod cùng version → smoke 3 env. Lỗi bước nào dừng ở bước đó, in rõ chạy lại từ đâu.
  3. **Chuyển secret VPS cũ → VPS mới** khi VPS cũ còn sống: `deploy/copy-secrets.sh <old-host> <new-host>` chuyền `/etc/pokepoke/*` qua pipe `sudo tar` giữa hai VPS (không ghi ra đĩa Mac, không in nội dung), giữ owner / quyền. Khi VPS cũ đã chết: danh sách secret phải có trong password manager (env file từng env, 3 key FCM, `ADMIN_PASSWORD_HASH`...) + cách đưa lên.
  4. **`deploy/restore.sh <ssh-host> <env> <file.db.gz>`** (chạy trên Mac): tự động hóa `deploy/restore.md` §1–§2 (kiểm `integrity_check` trước, dừng backend, giữ `pokepoke.db.before-restore`, xóa WAL / SHM, cài DB owner `pokepoke` 600, start, smoke). `prod` phải gõ xác nhận. Có `--undo` quay về bản `before-restore`.
  5. **Backup tự động ra Mac**: launchd plist `deploy/launchd/*.plist` chạy `pull-backup.sh` mỗi ngày (và khi Mac thức dậy nếu lỡ giờ), log ra file; `pull-backup.sh` báo lỗi rõ khi bản mới nhất cũ hơn 2 ngày (cron trên VPS hỏng). Hướng dẫn cài / gỡ / kiểm tra launchd.
  6. **Tài liệu**: `deploy/migrate.md` (mới) là trang chính, đọc từ đầu đến cuối là làm được: 3 kịch bản *chuyển VPS khi VPS cũ còn sống*, *VPS cũ đã chết*, *chỉ restore DB*; mỗi bước gắn nhãn [MAC] / [VPS] / [TRÌNH DUYỆT], mỗi lệnh có chú thích làm gì / vì sao, kết quả mong đợi, chỗ dừng khi lỗi, bảng xử lý sự cố; thời gian dự kiến; checklist DNS (DuckDNS 3 tên miền), `~/.ssh/config`, tường lửa nhà cung cấp, `ssh-keygen -R`; nhắc app `hanzi` dựng theo repo riêng. Cập nhật `deploy/bootstrap.md` (trỏ sang script, giữ bản lệnh tay làm phụ lục), `deploy/restore.md` (lệnh script), deploy.md §1.3 / §9, `docs/vps-setup.md` §13, bảng Lệnh trong `CLAUDE.md`.
  Kiểm local (agent): `shellcheck` sạch mọi script; `bash -n`; `bootstrap.sh --dry-run` chạy được trên Mac với biến môi trường trỏ thư mục tạm (không cần root); test `restore.sh` / `pull-backup.sh` với SSH giả (biến `SSH`/`SCP` thay được) và DB SQLite tạm; `plutil -lint` plist.
  DoD (user): (a) `bootstrap.sh --dry-run` trên VPS hiện tại báo "không có gì để đổi"; (b) `restore.sh pokepoke dev <bản prod mới nhất>` → smoke dev xanh, app dev đăng nhập thấy favourite của prod, `--undo` quay lại được; (c) launchd đã cài, sáng hôm sau `~/pokepoke-backups/` có bản mới tự kéo về; (d) (khuyến nghị) diễn tập đủ `migrate.md` trên một VPS tạm tính giờ với một tên miền DuckDNS tạm, xong thì hủy VPS.

## Phase 1e: access token JWT + refresh token

Ưu tiên làm **trước Phase 2** để app (Android / iOS) tích hợp hợp đồng đăng nhập mới sớm. Thứ tự: **B11 → D06**. App chưa có người dùng thật nên **không giữ tương thích** với session token cũ: sau B11, Bearer chỉ nhận JWT; `LoginResult.session` đổi hẳn sang dạng mới (api.md §2). Thiết kế: design.md §7.1; quyết định: decisions.md (2026-12-22, Phase 1e).

- [x] **B11: Access token JWT + refresh token.** Đọc design.md §2 (`golang-jwt/jwt/v5`), §4 (`006_session_rotation.sql`), §7.1, §7.7, §10 (`JWT_SIGNING_KEYS`, `ACCESS_TOKEN_TTL`), §11; api.md §2, §4.6, §4.9, §4.10, §5, §7, §8, §9.
  Phạm vi: migration `006_session_rotation.sql` (cột `prev_token_hash`, `rotated_at`); query sqlc xoay vòng / tra theo hash cũ / theo id; `internal/auth`: interface `TokenIssuer` (ký / kiểm JWT HS256 qua `Clock`, nhiều khóa theo `kid`, khóa đầu dùng để ký), `NewSession` trả cặp access + refresh, `Refresh` (xoay vòng, cửa sổ 60 s, dùng lại token cũ ngoài cửa sổ → xóa session), `Authenticate` chỉ nhận JWT, không đọc DB; `POST /v1/auth/refresh`, `POST /v1/auth/logout` theo `refreshToken` trong body; `GET` / `DELETE /v1/me/sessions` xác định phiên hiện tại theo claim `sid`; mã lỗi `token_expired`; user đã bị xóa mà access token còn hạn → `401` ở mọi endpoint cần đăng nhập (không `500` vì khóa ngoại); config + validate `JWT_SIGNING_KEYS` (bắt buộc), `ACCESS_TOKEN_TTL` (mặc định 15 phút, 1–60 phút); `.env.example` + `deploy/env/<env>.env.example` thêm biến (dạng comment, không có khóa thật); smoke thêm `POST /v1/auth/refresh` token rác → 401.
  Test: hàng "Token (1e)" ở design.md §11.
  Xong 2026-12-22: access JWT HS256 (`golang-jwt/jwt/v5` v5.4.0) + refresh token xoay vòng (compare-and-swap trên hash hiện tại), migration 006, `POST /v1/auth/refresh`, logout theo body, `token_expired`, user đã xóa → 401 (heartbeat: không gắn user), `JWT_SIGNING_KEYS` / `ACCESS_TOKEN_TTL`, smoke thêm refresh rác → 401. Deploy cần D06 (khóa trên VPS) trước.
- [x] **D06: Khóa ký JWT trên VPS + deploy B11.** Xong 2026-12-22 (user xác nhận DoD; agent kiểm chỉ-đọc: dev / qa / prod `active` trên bản `9db1c19`, `/health/live` + `/health/ready` 200, `POST /v1/auth/refresh` với token rác → 401 ở cả 3 env). deploy.md §6c. Agent viết: hướng dẫn sinh khóa / thêm vào env file (không in nội dung), `bootstrap.sh` kiểm env file có dòng `JWT_SIGNING_KEYS=` (chỉ `grep -q`, không in), `deploy/migrate.md` §0.3 thêm khóa vào danh sách secret, cách xoay khóa. DoD (user): 3 env có khóa riêng; deploy B11 lên **dev** → smoke xanh → app dev (bản đã tích hợp api mới) đăng nhập Google, dùng được favourite, sau 15 phút vẫn dùng tiếp (đã tự refresh), logout xong refresh token cũ → 401; rồi deploy qa → prod, smoke xanh. Script + tài liệu: [`docs/ops/runbook.md` §5](ops/runbook.md#52-xoay-khóa-jwt).

## Dọn dẹp

- [x] **D20: Sắp xếp lại `deploy/` và `docs/`.** Xong 2026-12-23 (user xác nhận DoD; agent kiểm: launchd `com.pokepoke.pull-backup` đã nạp, trỏ `deploy/scripts/pull-backup.sh`, `last exit code = 0`, kéo về `prod-2026-12-23.db.gz` `integrity_check ok`; dev `active` trên `9be7f47`, `/health/live` 200). `deploy/` chia `scripts/`, `config/`, `test/`; `docs/` chia `ops/` (deploy, runbook gộp migrate + restore + jwt-key) và `archive/`; fixture PokeAPI sang `internal/pokeapi/testdata/`. Không đổi hành vi trên VPS. DoD (user): cài lại launchd (`deploy/scripts/launchd-install.sh`), sau một lần chạy `--status` báo `last exit code = 0`; `deploy/scripts/deploy.sh dev` chạy được, smoke xanh.

## Phase 1f: deploy tự động + dựng VPS một lệnh

Thứ tự: **D16 → D21**. Thiết kế: [deploy.md §9a](ops/deploy.md#9a-phase-1f-deploy-tự-động-d16--dựng-vps-một-lệnh-d21); quyết định: decisions.md (2026-12-23, Phase 1f).

- [x] **D16: CI/CD theo nhánh `main` / `release` + `VERSION`.** Xong 2026-12-23 (user xác nhận DoD; agent kiểm qua lịch sử Actions + VPS chỉ-đọc: (a) `deploy-dev` cho PR #39 deploy dev `214edf5`, smoke xanh; (b) PR code #40 vào `release` → `release` xanh, không deploy; (c) PR trộn `VERSION` + code → `pr-checks` đỏ; (d) PR bump #42 → tag + GitHub Release `v1.0.0`, qa → Approve → prod, cả hai chạy `v1.0.0`; (e) `redeploy` dev `simulate_smoke_failure` → activate `52f887c`, smoke giả lập đỏ, tự rollback về `214edf5`, smoke xanh, workflow đỏ đúng mong đợi; (f) khóa CI dev: `status` được, `bash` / `upload v9.9.9` / `status; id` bị gate từ chối). deploy.md §9a.1–9a.2. Agent viết: file `VERSION` (`0.0.0`; PR bump đầu tiên đặt `1.0.0`); `Makefile` / `deploy.sh` đọc version (build `main` = `<sha>`, release = `vX.Y.Z`); `deploy/scripts/pokepoke-release` (phần chạy trên VPS của `deploy.sh`, `deploy.sh` chuyển sang gọi nó) và `deploy/scripts/pokepoke-ci-gate`; `deploy/config/ci/authorized_keys.template` + `deploy/scripts/ci-keys.sh` (3 khóa, mỗi khóa gắn một env, `restrict`), `deploy/config/ci/sudoers` (chỉ `pokepoke-release`); `bootstrap.sh` cài user `ci-deploy` + các file trên (`visudo -c`); workflow: `deploy-dev.yml` (push `main`: kiểm tra như `ci.yml` → build → upload + activate dev → smoke → lỗi thì rollback), `release.yml` (push `release`: commit merge chỉ đổi `VERSION` và `VERSION` > tag `v*` mới nhất → release; ngược lại → dừng xanh, không deploy; release: kiểm tra → build → tag + GitHub Release → qa → smoke → job prod `environment: prod` dùng lại artifact → smoke; lỗi → rollback env đó), `release-plan` (PR vào `release`: báo trước PR bump / PR code, đỏ khi trộn `VERSION` với file khác, `VERSION` sai định dạng / không tăng), check trên PR vào `main` đỏ khi sửa `VERSION`, `redeploy.yml` (`workflow_dispatch`: env + version đã có trên VPS, hoặc rollback); test gate (lệnh lạ, version lạ, env cố định theo khóa) trong `deploy/test/run.sh`; hướng dẫn user: tạo 3 khóa, Environment `dev` / `qa` / `prod` + secret, nhánh `release` + bảo vệ nhánh, chạy `bootstrap.sh` cập nhật VPS. Cập nhật runbook, CLAUDE.md (bảng lệnh). DoD (user): merge một PR vào `main` → dev tự deploy, dashboard hiện `<sha>` mới; merge PR code vào `release` → không deploy; PR trộn `VERSION` + code → check đỏ; merge PR bump `1.0.0` → tag `v1.0.0`, qa deploy, Approve → prod deploy, dashboard hiện `v1.0.0`; smoke lỗi giả lập ở dev → tự rollback về bản trước; `ssh` bằng khóa CI dev xin lệnh khác / env prod → bị từ chối.
- [ ] **D21: Secret từ file trên Mac + DuckDNS + provision một lệnh.** ⏸ *Phần còn lại tạm hoãn (user, 2026-12-31).* *(Đã chạy trên VPS thật: `pull` / `check` / `install` / `provision --dry-run` đạt; còn diễn tập trên VPS tạm (bước 11) user làm sau, xong mới tick.)* deploy.md §9a.3–9a.4. Agent viết: `deploy/scripts/secrets/secrets.sh` (`init`, `gen-jwt [--rotate]`, `gen-admin`, `check`, `install [--restart]`, `pull`), `deploy/config/env/duckdns.env.example`, `deploy/scripts/setup/duckdns.sh`, `provision.sh <ip> [--restore <file>] [--from <bước>]` chạy liền bootstrap → secret → DuckDNS → chờ chứng chỉ → deploy 3 env → restore → cập nhật `SSH_KNOWN_HOSTS` / `SSH_HOST` trên GitHub; bỏ `jwt-key.sh`, `copy-secrets.sh`; runbook viết lại kịch bản dựng VPS / xoay khóa theo cách mới; test (`check` bắt thiếu biến / giá trị mẫu / sai định dạng, `install` không in nội dung, `duckdns.sh` không lộ token) trong `deploy/test/run.sh`. DoD (user): `secrets.sh pull pokepoke` rồi `check` xanh; `install pokepoke` báo mọi file "không đổi"; diễn tập trên một VPS mới (tạo tạm theo giờ, xong thì xóa): `provision.sh <ip>` từ Ubuntu sạch → 3 env smoke xanh mà không thao tác tay ngoài đặt mật khẩu `deploy` (sau diễn tập trỏ DuckDNS về VPS cũ: `duckdns.sh <ip-cũ>`). *(Đã viết; chờ user xác nhận DoD để tick.)*

- [x] **D22: Một tên miền DuckDNS cho pokepoke.** deploy.md §2. Xong 2026-12-23 (user xác nhận DoD; agent kiểm chỉ-đọc: `dev.` / `qa.` / `pokepoke-khang.duckdns.org` có cert Let's Encrypt riêng (đến 2027-03-23), `/health/ready` 200, `/admin` 303, refresh rác 401, `imageUrl` dùng tên mới; `deploy-dev` PR #45 xanh; `main` đã gộp vào `release` (PR #46, không deploy); `hanzi-khang` vẫn 200). prod = `pokepoke-khang.duckdns.org`, qa = `qa.` + prod, dev = `dev.` + prod (ba tên cũ `pokepoke-<env>.duckdns.org` đã xóa). Agent viết: `deploy/scripts/env-url.sh` (nơi duy nhất khai tên miền cho script / workflow), khối Caddy + file env mẫu mới, `secrets.sh set-urls` + `check` kiểm URL, test, tài liệu. DoD (user): 3 env trả lời trên tên mới với chứng chỉ hợp lệ; smoke xanh; CI `deploy-dev` xanh với URL mới; `/admin` đăng nhập được ở cả 3.
  - Lưu ý: repo Android / iOS phải đổi base URL (task riêng ở các repo đó, không thuộc D22); app bản cũ không gọi được backend.
- [x] **D17: Giám sát.** Xong 2026-12-24 (user xác nhận DoD: UptimeRobot + 3 check healthchecks.io xanh, cảnh báo thử nhận được; agent kiểm chỉ-đọc: timer `vps-health` `Result=success` sau PR #50 sửa lỗi `systemctl` dưới `DynamicUser`, journald giới hạn 200M, backup prod `integrity ok`). deploy.md §9a.5, runbook §8. Agent viết: `deploy/scripts/vps-health.sh` + systemd service / timer, `deploy/scripts/lib-ping.sh`, ping trong `backup-prod.sh` / `pull-backup.sh`, `monitoring.env` trong `secrets.sh`, journald 200M + cài đặt trong `bootstrap.sh`, test, tài liệu. DoD (user): monitor UptimeRobot xanh và đã nhận một cảnh báo thử (monitor tạm với keyword sai); 3 check healthchecks.io xanh sau lần chạy đầu; `sudo pokepoke-vps-health --simulate-fail` làm tới cảnh báo email / Telegram; sau lần backup 03:00 UTC, check `backup` nhận ping.
- [x] **D23: Mỗi môi trường một user hệ thống.** Xong 2026-12-24 (user xác nhận DoD; agent kiểm chỉ-đọc: 3 process chạy bằng `pokepoke-dev` / `-qa` / `-prod`, `/var/lib/pokepoke/<env>` 750 đúng chủ, không còn drop-in tạm, 3 env `/health/ready` 200, backup 05:00 `integrity ok`, `deploy-dev` PR #52 xanh, `vps-health` `success`). deploy.md §5, §9a.2, runbook §9. Agent viết: unit `User=pokepoke-%i` / `Group=pokepoke-%i`; `bootstrap.sh` tạo 3 user, chuyển VPS đang chạy lần lượt dev → qa → prod (đổi quyền, kiểm `/health/ready`, lỗi thì tự trả lại và dừng, chạy lại an toàn); `backup-prod.sh` / `restore.sh` theo chủ thư mục DB; test, tài liệu. DoD (user): `ps -o user:32= -C pokepoke-backend` ra 3 user khác nhau; `sudo -u pokepoke-dev cat /var/lib/pokepoke/prod/pokepoke.db` → Permission denied; 3 env healthy; backup chạy và diễn tập restore trên dev đạt; CI `deploy-dev` vẫn xanh.

## Phase 1g: an toàn khi đổi API

- [x] **B23: Kiểm phiên bản app tối thiểu.** Xong 2026-12-23: `GET /v1/app-config`, header `X-App-Platform` / `X-App-Version`, `426 update_required` cho bản thấp hơn `APP_MIN_VERSION_*` (api.md §12), dashboard hiện mức cấu hình và đánh dấu bản cài cũ. Không cần làm gì trên VPS; khi phát hành thay đổi không tương thích mới đặt biến (runbook). Repo app tích hợp theo api.md §8 / §12.
- [x] **B24: Sửa cổng phiên bản app trên `/admin`.** Xong 2026-12-24: tab **App** sửa min / latest / update URL từng nền tảng (xác nhận hai bước, số thiết bị sẽ bị chặn, CSRF, lịch sử thay đổi), lưu trong bảng `app_config` + `app_config_history` (migration 007), hiệu lực ngay không cần restart; bỏ 6 biến `APP_*`. Hợp đồng API không đổi (api.md §12, design.md §8b, runbook §5.5). Không cần làm gì trên VPS.

## Phase 3: quiz, credit, chatbot, kho quà, thanh toán, CRM

Đọc trước mọi task: [design.md §13](design.md#13-phase-3-quiz-credit-chatbot-kho-quà-thanh-toán-crm) (nhất là **§13.3 luật chung**) và mục api.md ghi trong task. Lý do, bối cảnh: [ideas/](ideas/README.md). Thứ tự: B25 → B43; user ưu tiên phase này trước Phase 2. D15 làm xen lúc nào cũng được, **nên xong trước đợt 4** (từ đó DB có giao dịch).

Android và iOS làm song song, mỗi task của app chờ API của nó lên dev. Merge xong là dev tự deploy; cờ mặc định tắt, user bật ở `/admin/features`.

DoD chung thêm cho phase này: JSON mẫu của mục api.md tương ứng có trong test (so đúng tên field); `smoke.sh` thêm endpoint mới (không token → 401).

### Đợt 0: nền

- [x] **B25: Bật/tắt tính năng.** Xong 2026-12-25. Đọc api.md §13, §12; design.md §8b (cách làm trang App của B24).
  - Migration `feature_flags` (key, bật chung, android, ios, phiên bản tối thiểu từng nền tảng, tỉ lệ 0–100, cập nhật lúc nào, bởi ai), `feature_flag_users`, `feature_flag_history`.
  - Key khai báo trong Go. Chưa có dòng trong DB là tắt; dòng có key không còn trong code thì bỏ qua.
  - `internal/feature/flags`: `Enabled(ctx, key, subject)` và middleware `Require(key)` trả `403 feature_disabled`.
  - Đọc `X-Installation-Id`, `X-Session-Id` ở một chỗ (`httpx`), sai định dạng coi như không có.
  - `GET /v1/features`; `/admin/features` sửa hai bước, CSRF, lịch sử, thêm user bật riêng bằng email chính xác.
  Test: đủ thứ tự §13.2; tỉ lệ 0 và 100; tăng tỉ lệ thì user đã bật vẫn bật; cùng user cho cùng kết quả; vector SHA-256 cố định; thiếu header; Bearer hết hạn → 401; sửa có hiệu lực ngay; thiếu CSRF → 403.
- [x] **B26: Sổ credit.** Xong 2026-12-25. Đọc api.md §14.
  - Migration `credit_accounts`, `credit_entries`. `credit.Apply(ctx, tx, ...)`: trùng mã → trả kết quả cũ; thiếu → `insufficient_credit`, không ghi gì. Tặng lần đầu trong `EnsureAccount`.
  - `GET /v1/me/credit`, `GET /v1/me/credit/entries`.
  - `/admin/credit`: tìm user, số dư, lịch sử, cộng / trừ 1–10.000 bắt buộc ghi chú; lưu hai lần chỉ ghi một lần.
  Test: 50 lần trừ song song khi chỉ đủ 10 → đúng 10 thành công, số dư 0; số dư bằng tổng các dòng; gọi lần đầu song song chỉ tặng một lần; user cũ cũng được tặng; phân trang không sót, không lặp; không xem được của user khác; email không vào log.
- [x] **B27: Nhận sự kiện.** Xong 2026-12-25. Đọc api.md §15.
  - Migration `events`; danh sách sự kiện, thuộc tính, tên màn khai báo trong Go; `events.Record(ctx, tx, ...)`.
  - `POST /v1/events` với luật gắn user §15.1; ghi `user_registered`, `logged_in` (`CreateUserWithIdentity` và tạo phiên nhận thêm việc ghi sự kiện trong cùng transaction).
  - Dọn > 90 ngày. `/admin/events`: số lượng theo tên 24 giờ / 7 ngày, 100 sự kiện mới nhất, lọc theo tên và nguồn.
  Test: trùng id; tên lạ; thuộc tính lạ / sai kiểu; quá cũ; giờ tương lai; 31 sự kiện → 400; cờ tắt → 403; Bearer hết hạn → 401 và không ghi gì; nối user đúng phiên, không đụng phiên khác, không đổi user đã gắn; sự kiện gửi muộn không Bearer được gắn theo phiên; đăng ký lỗi thì không có sự kiện.

### Đợt 1: quiz

- [x] **B28: Quiz: dữ liệu, bóng đen, API.** Xong 2026-12-25. Đọc api.md §16; [idea-quiz.md](ideas/idea-quiz.md).
  - Migration `quizzes`, `quiz_options`, `quiz_answers`. Tạo bóng đen từ `artwork` bằng `image/png` (giữ alpha, tô một màu); ảnh không có nền trong suốt thì báo lỗi, không tạo quiz.
  - Hai endpoint §16. Số lượt thử lại lấy qua interface `Entitlements` (đợt này luôn trả 0, B38 nối thật).
  Test: response lấy quiz không chứa đáp án hay ID Pokémon; đủ 3 `result`; gửi lại cùng lựa chọn không cộng thêm; 20 request trả lời song song chỉ cộng một lần; hết lượt ngày; qua 0 giờ VN; quiz tắt giữa chừng; thiếu ảnh thì job tạo lại.
- [x] **B29: `/admin/quizzes`.** Xong 2026-12-25. Tạo một quiz (Pokémon + 3 tên sai, có gợi ý: cùng hệ hoặc tên gần giống), tạo hàng loạt (tối đa 50 mỗi lần, ở trạng thái tắt để duyệt), xem trước, bật / tắt, tỉ lệ trả lời đúng. Quiz đã có người trả lời thì không sửa đáp án, chỉ tắt. Dùng sẵn `quiz.Service.Create / SetEnabled / Get / Quizzes` (B28). Tạo hàng loạt phải trộn thứ tự Pokémon (id quiz tăng dần, không được trùng thứ tự Pokédex).
  Test: 4 lựa chọn khác nhau và có đúng một đáp án; hàng loạt bỏ qua Pokémon đã có quiz đang bật; CSRF.

### Đợt 2: chatbot

- [x] **B30: Bộ máy mẫu câu.** Xong 2026-12-25. Đọc `internal/feature/chatbot/rules.json`, api.md §17.3. Chưa có endpoint.
  - Chép rule vào `internal/feature/chat/rules.json` (`embed`; bản ở `ideas` thành tài liệu tham khảo). Rule sai cấu trúc → test đỏ và không khởi động.
  - Normalize, tìm Pokémon / hệ / chỉ số / so sánh nhất, `when`, `needs`, `maxWords`, gõ sai tên, câu nối tiếp qua `context`. Chỉ mục chỉ số trong RAM từ `pokemon_detail`, nạp lại khi dữ liệu đổi.
  - Dựng đủ 7 loại bubble, mỗi intent 3–4 cách trả lời, gợi ý.
  Test: **mọi** `examples`, `negativeExamples`, `conversationExamples` trong file; mọi gợi ý sinh ra đều khớp một intent; tên có ký tự đặc biệt (`mr-mime`, `nidoran-f`, `farfetchd`); 1.000 câu < 1 giây; fuzz không panic.
- [x] **B31: API chat + credit + `/admin/chat`.** Xong 2026-12-25. Đọc api.md §17. Cần B26, B27, B30.
  - Trừ credit + lưu `chat_replies` + sự kiện `chat_asked`, `credit_depleted` trong một transaction.
  - `/admin/chat`: danh sách mẫu câu từ file rule; ô thử câu chạy cùng đoạn code, không trừ credit; đếm theo intent 7 ngày.
  Test: gửi song song cùng `messageId` chỉ trừ 1; gửi lại trả nguyên câu cũ; câu miễn phí không trừ; hết credit → 200 đúng §17.2; lỗi khi dựng câu trả lời không trừ; `context` hỏng bị bỏ qua; log và DB không có nội dung câu hỏi.

### Đợt 3: kho quà

- [x] **B32: Quà + ảnh thẻ + `/admin/rewards`.** Xong 2026-12-25. Đọc api.md §18 (Reward, §18.1); [idea-rewards.md](ideas/idea-rewards.md).
  - Client TCGdex (đọc tài liệu API lúc làm; timeout, retry, giới hạn kích thước ảnh, chỉ tải từ host của TCGdex); JSON mẫu thật vào `testdata/`.
  - Trang admin: tìm thẻ, thêm quà, giá, bật / tắt, **cộng / bớt** kho (không ghi đè), đơn đã đổi.
  Test: TCGdex lỗi không tạo quà dở; bớt kho không âm; quà tắt vẫn có trong bộ sưu tập.
  - B33 dùng sẵn: bảng giỏ / đơn (migration `013`), `db.RewardsForUser` (gồm quà đã tắt, `Owned` / `InCart`), `rewards.Service.Item` / `FinalPrice` / `Entitlements`.
- [x] **B33: Giỏ, checkout, bộ sưu tập.** Xong 2026-12-25. Đọc api.md §18.2–18.4. Cần B26, B27, B32.
  - Checkout trong một transaction: trừ kho có điều kiện → credit → đơn → sự kiện `reward_redeemed`. Giảm giá qua `Entitlements`.
  Test: **100 user tranh 1 quà → đúng 1 thành công, kho 0, 99 người còn lại không mất credit và không có dòng sổ**; hai món mà một món hết → không trừ gì; `checkoutId` gửi lại; đủ 5 lỗi theo thứ tự; giá đổi; làm tròn xuống.

### Đợt 4: thanh toán và gói

- [x] **B34: Thẻ ảo + cổng giả + `/admin/cards`.** Xong 2026-12-25. Đọc design.md §13.6; [idea-payments.md](ideas/idea-payments.md) (thẻ ảo, dashboard). Interface `Gateway`; 8 thẻ; chi tiết thẻ có lịch sử, nạp thêm, đặt lại số dư.
  Test: đủ 8 kiểu kết quả; sai thông tin thẻ; số dư bằng tổng các dòng; giao dịch lỗi hiện nhưng không trừ.
- [x] **B35: Thanh toán + trang `/pay` + nạp credit.** Xong 2026-12-25. Đọc api.md §19.1, §19.2, §19.5. `GET /v1/store`, `POST` / `GET /v1/payments`, trang web, job thẻ chậm / hết hạn.
  Test: bấm trả tiền hai lần song song chỉ thu và cộng một lần; `requestId` gửi lại; hết hạn; mã sai → 404; trang không chứa scheme / deeplink của app; số thẻ không bắt đầu 9999 bị từ chối; restart giữa lúc `processing` vẫn xong; log không có số thẻ, CVV, mã.
- [x] **B36: Giao dịch + hoàn tiền.** Xong 2026-12-25. Đọc api.md §19.4; design.md §13.7. `GET /v1/me/transactions`; `/admin/transactions` lọc theo user / trạng thái, hoàn tiền hai bước.
  Test: hoàn hai lần chỉ một; không đủ credit thì không hoàn; hoàn tiền tạo dòng mới, không sửa dòng cũ; xóa user vẫn giữ dòng, số dư thẻ vẫn đúng.
  - B37 dùng sẵn: `db.InsertPaymentTransactionTx` (kỳ gói, `order_ref` riêng mỗi kỳ), `GET /v1/me/transactions` và `/admin/transactions` hiện mọi `kind`; hoàn tiền gói = thêm loại vào `payment.RefundBlock` và `Service.takeBack` (cho gói hết hạn ngay).
- [x] **B37: Gói subscription + gia hạn + tài khoản test.** Xong 2026-12-25. Đọc api.md §19.2 (bảng mua gói), §19.3; design.md §13.7. `/admin/subscriptions` (gói, đánh dấu tài khoản test).
  Test (`Clock` giả): **chế độ test: 6 lần gia hạn rồi tự hủy, mỗi kỳ đúng một lần thu**; chạy job song song / restart giữa kỳ không thu trùng; thẻ hết tiền → `past_due` → `expired`; đổi thẻ khi `past_due`; tháng → năm, năm → tháng; hủy / nối lại; ngày neo 31; server nghỉ 3 tháng.
  - B38 dùng sẵn: `payment.Service.CurrentPlan(ctx, userID)` (`""` = không gói; gồm `past_due` trong thời gian chờ và `canceled` chưa hết kỳ) và `payment.PlanEntitlements(planID)`; `quiz.Entitlements`, `rewards.Entitlements` chỉ cần một adapter ở `cmd/server`.
- [x] **B38: Quyền lợi + avatar, khung, giao diện, icon.** Xong 2026-12-25. Đọc api.md §16 (`attemptsLeft`), §18 (`finalPrice`), §20. Nối `Entitlements` thật vào quiz và kho quà; `GET` / `PUT /v1/me/appearance`.
  Test: thử lại 1 / 2 lần, +5 credit, chốt lượt theo gói lúc trả lời đầu; giảm 5% / 10%; hết gói giữa lúc mở giỏ → `price_changed`; `effective` về `null` khi hết gói và trở lại khi mua lại; `plan_required`.

### Đợt 5: CRM mini

- [x] **B39: Hành trình user.** Xong 2026-12-25. Đọc [idea-crm.md](ideas/idea-crm.md) §1–§3; design.md §13.8. `/admin/journeys`: dòng thời gian một user, sơ đồ luồng SVG (5 bước, 5 nhánh, chiều ngược), phễu 2–6 bước + 3 phễu có sẵn, hồ sơ user. Nút tạo dữ liệu giả, chỉ khi `ENV` là `local` hoặc `dev`; user giả có cờ riêng, không bao giờ nhận push.
  Test: gộp màn lặp; "Thoát app"; phễu đúng thứ tự và thời hạn; 50.000 sự kiện trả trang < 2 giây; prod không có nút.
  - B40 dùng sẵn: cột `users.demo` / `events.demo`, index `client_installations(user_id)`, từ vựng bước `journey.Steps()` / `Label`, khoảng ngày giờ VN `journey.Filter`, `journey.Zone`, `events.Screens()`.
- [x] **B40: Nhóm user.** Xong 2026-12-25. idea-crm.md §4. Điều kiện VÀ / HOẶC, đếm ngay số user khớp và số nhận được push. SQL dựng từ danh sách điều kiện cố định, giá trị luôn là tham số.
  Test: từng loại điều kiện; lồng nhau; chuỗi có ký tự SQL.
  - B41 dùng sẵn: `segment.Service.Get` (`Err` = điều kiện không đọc được, đừng gửi), `Members(ctx, def, at, after, limit)` (chỉ tài khoản thật, thứ tự id, giữ nguyên `at` giữa các trang), `IsMember(ctx, def, userID)`, `Count`; `segment.WithUsage` để chặn xóa nhóm đang dùng (nối ở `cmd/server`). B42 bổ sung `pushReachable` (`internal/feature/segment/sql.go`).

- [x] **B44: Làm lại giao diện `/admin`.** Xong 2026-12-26. Chỉ đổi website (design.md §8b): sidebar năm nhóm, header một hàng, form gọn, hộp thoại (`static/admin.js`) thay cho đi sâu vào từng trang, tab cùng tài khoản giữa các trang Money. Không đổi `/v1`, DB, luật nghiệp vụ, CSP.
  - B41–B43 dùng sẵn: trang mới là một dòng trong `internal/admin/nav.go` (nhóm **CRM**, cạnh Segments); danh sách mở / sửa mục bằng `data-dialog` + `data-dialog-content`, thông báo `data-flash data-dialog-also`, link Cancel của bước xem lại có `data-cancel`; có cột Actions.

- [x] **B41: Chiến dịch + in-app.** idea-crm.md §5, §6; api.md §21.1–21.3. Hai kiểu chiến dịch, trạng thái, xem trước, gửi thử, dừng khẩn cấp; job 30 giây; header `X-InApp-Pending`; chế độ test cho tài khoản test.
  Test: không trùng khi job chạy lại; đã đạt đích thì không gửi; `shown` hai lần; hết hạn; `promotions: false`; nhóm đối chứng ổn định; dừng khẩn cấp; biến thiếu giá trị dùng giá trị thay thế.
  - B42 dùng sẵn: thêm kênh vào `campaign_messages` (một dòng mỗi entry + kênh; thêm cột trạng thái gửi), index `(user_id, channel, created_at)` để đếm giới hạn tần suất; luật chặn thêm ở `verdict()` (`internal/feature/campaign/decide.go`), giờ yên lặng có thể dời `due_at`; bật `Definition.Push` + ô trong form; bổ sung `pushReachable`.
  - B43 dùng sẵn: `campaign_entries` (`state`, `reason`, `decided_at`; `control` là nhóm đối chứng), `campaign_messages` (`shown_at`, `clicked_at`, `dismissed_at`), đích = `campaigns.goal_event` tính từ `occurred_at`; bỏ `test = 1`.

- [x] **B42: Push theo user (Android).** api.md §21.4. Đăng ký / gỡ token, FCM theo token (dùng lại `Sender` của B13), giới hạn tần suất, giờ yên lặng.
  Test: đổi user trên cùng máy; token hỏng bị gỡ; xóa phiên thì gỡ token; giờ yên lặng qua nửa đêm; giới hạn 2 / ngày, 5 / tuần; tin quá hạn bị bỏ.
  - Android T56: `PUT` / `DELETE` token và payload `crm_message` theo api.md §21.4 (đọc kỹ các gạch đầu dòng: phiên mới phải `PUT` lại, `push_opened` gửi kèm Bearer).
  - B43 dùng sẵn: `campaign_messages` kênh `push`: `sent_at` (FCM nhận), `clicked_at` (mở), `cancelled_at` + `cancel_reason` (không gửi), `push_error = 'unknown'` (không rõ); `campaign_push_deliveries` theo máy.

- [x] **B43: Báo cáo chiến dịch.** idea-crm.md §7. Đủ điều kiện → bị chặn (lý do) → đã gửi → mở → chuyển đổi 24 giờ, so với nhóm đối chứng, cảnh báo mẫu nhỏ (< 100 mỗi nhóm).
  Test: số liệu với dữ liệu dựng sẵn; chia cho 0; chuyển đổi đúng mốc 24 giờ.

- [x] **B45: Tách `internal/admin` thành thư mục.** Xong 2026-12-26. Chỉ đổi cấu trúc: `auth/`, `ui/`, `pages/<nhóm menu>/<trang>/` (code, template, test ở một chỗ), `tests/`, `testsupport/`; bộ thu số liệu chuyển sang `internal/platform/monitor/`. HTML, URL, header, cookie giữ nguyên (design.md §3).

- [x] **B46: Lịch sử thay đổi đọc được + hai điểm giao diện.** Xong 2026-12-27. Lịch sử và bước xác nhận chỉ ghi cái đã đổi (design.md §8b); bỏ cột Actions chỉ lặp link tên; mở hộp thoại không đưa con trỏ vào ô nhập.

- [x] **B47: Chia `internal/admin/ui` theo loại.** Xong 2026-12-27. Chỉ đổi cấu trúc: root của `ui` còn khung trang, phần dùng chung vào `menu/`, `table/`, `form/`, `widget/`, `format/`, HTML vào `templates/` (design.md §3). Giao diện giữ nguyên.

- [x] **B48: Bỏ cờ `cross_platform_demo`.** Xong 2026-12-27. Màn demo của Android đã xoá (T58), iOS không có màn này; bỏ cờ và tên màn khỏi code và api.md §13, §15.

- [x] **B49: Đổi deeplink `store` thành `me/...`.** Xong 2026-12-27. `store` → `me/credit`, `store/subscription` → `me/subscription` (api.md §22); chiến dịch đã lưu được đổi theo (migration 022); bỏ tên màn `store`. App: Android T60, iOS I37.

- [x] **B50: Gom API thanh toán vào `/v1/payments/`.** Xong 2026-12-27. `products`, `orders`, `transactions`, `subscription` (api.md §19); JSON giữ nguyên. Đường dẫn cũ còn chạy tạm.

- [x] **B52: Tên màn `profile` thành `me`.** Xong 2026-12-27. `screen_viewed` dùng `me` cho khớp tab và deeplink (api.md §15.3). App: Android T63, iOS I40. Ghi quy tắc "đang phát triển, không cần tương thích bản cũ" vào CLAUDE.md.

- [x] **B53: Cờ `inapp` thành `inapp_message`.** Xong 2026-12-27. Migration 023 mang theo cài đặt đã lưu; API, header và tên sự kiện giữ nguyên. App: Android T65, iOS I42.

- [x] **B54: Lọc lịch sử thanh toán theo loại.** Xong 2026-12-27. `GET /v1/payments/transactions?type=topup|subscription` (api.md §19.4) cho hai tab ở app; thêm tên màn `credit`. App: Android T68, iOS I44.

- [x] **B55: Nhóm các tính năng trong `internal/feature`, `chat` thành `chatbot`.** Xong 2026-12-28. Nhóm `user`, `explore`, `money`, `crm`, `release`; `pokemon`, `chatbot` đứng riêng; `structure_test.go` chặn tính năng nằm ngoài nhóm. Đổi tên cả API `/v1/chatbot`, deeplink và tên màn `chatbot`, sự kiện `chatbot_asked`, lý do credit `chatbot_question`, `/admin/chatbot`, `CHATBOT_CREDIT_COST`; migration `024` chuyển dữ liệu đã lưu. App: T71, I46.

- [x] **B56: Chọn thẻ thử trên trang thanh toán.** Xong 2026-12-28. Hộp thoại trên `/pay` liệt kê thẻ ảo, bấm một thẻ thì form tự điền, bước OTP điền sẵn mã; mọi env trừ prod (api.md §19.5). App không đổi.

- [x] **B57: Mỗi user một thanh toán đang mở.** Xong 2026-12-28. Bấm mua lại cùng sản phẩm thì dùng lại thanh toán cũ với hạn mới, sản phẩm khác thì hủy cái cũ, đang `processing` thì trả chính nó (api.md §19.2). App: Android T74, iOS I49 bỏ khối "thanh toán chưa xong".

- [x] **B51: Xoá đường dẫn thanh toán cũ.** Xong 2026-12-28. Chỉ còn `/v1/payments/*`; `/v1/store`, `/v1/me/transactions`, `/v1/me/subscription*` trả `404`.

## Hợp đồng API kiểm tra tự động

Kế hoạch 2026-12-31, **chưa bắt đầu code: chờ user nói làm.** Thiết kế: [contract-testing.md](contract-testing.md). Thứ tự: B58 → B59, rồi tới các app.

- [ ] **B58: Spec OpenAPI + kiểm response, phần nền.** `contract/openapi.yaml`, helper `contracttest`, sinh mẫu (`make contract-examples`), đưa vào `make ci`. Phạm vi: Pokémon, auth, `/v1/me`, phiên, favourite, heartbeat, app-config, features, credit, events, dạng lỗi chung.
  Test: thừa field, thiếu field, sai kiểu, status chưa khai đều đỏ; sinh mẫu hai lần ra cùng nội dung; thư viện OpenAPI không nằm trong binary.
- [ ] **B59: Phần còn lại + đủ endpoint.** Quiz, chatbot (đủ 7 bubble), kho quà, thanh toán, appearance, tin in-app, push token. Kiểm hai chiều route ↔ spec. Rút phần mô tả field trùng lặp trong `api.md`, trỏ sang spec; sửa chỗ `api.md` lệch với server và báo trong PR.
  Test: thêm route `/v1/*` mà quên spec thì đỏ, và ngược lại.

## Phase 2: đủ tính năng tài khoản + vận hành tự động

⏸ **Tạm hoãn, chưa cần làm (user quyết 2026-12-31):** D15, D18, B16, B17, D19 ở mục này và phần còn lại của **D21** (diễn tập trên VPS tạm, Phase 1f). Agent không tự bắt đầu; chỉ làm khi user yêu cầu. Khi làm lại: D18 → B16 → B17; D15, D21, D19 độc lập.

Trong lúc hoãn: đăng nhập chỉ có Google; backup vẫn là `pull-backup.sh` mỗi ngày, nên mất VPS thì mất dữ liệu từ lần backup gần nhất.

- [ ] **D15: Litestream → R2** (deploy.md §10.1). DoD: có replica trên R2; restore thử thành công. Thay `pull-backup.sh` làm nguồn backup chính.
- [ ] **D18: Gmail SMTP** (deploy.md §10.4). DoD: email thử từ VPS tới Gmail / Outlook không vào spam.
- [ ] **B16: Email + mật khẩu + OTP.** Migration email + OTP (số kế tiếp lúc làm); Argon2id; `Mailer` (`log` + SMTP) với template en / vi; `register`, `email/verify`, `login`, `otp/request`, `otp/verify`, `password/reset`, `PUT /v1/me/password`; `reauth` dạng `password` / `emailOtp`; Google login nhánh 3 / 4 (liên kết với tài khoản email, design.md §7.3) thay cho `409 account_conflict`; email thông báo sự kiện bảo mật; job dọn OTP.
  Test: validate email / mật khẩu / displayName; email trùng → vẫn 202 + email "đã có tài khoản"; OTP đúng / sai (`attemptsLeft`) / hết hạn / quá 5 lần / mã cũ bị hủy khi có mã mới / cooldown 60 s / giới hạn theo giờ; login sai email và sai mật khẩu trả cùng lỗi; `email_not_verified` tự gửi OTP; reset mật khẩu xóa mọi session; đổi mật khẩu giữ phiên hiện tại; `reauth` đủ dạng; liên kết Google đủ 5 nhánh; log không chứa mật khẩu / OTP.
- [ ] **B17: 2FA TOTP.** Migration MFA (số kế tiếp lúc làm); mã hóa secret AES-GCM (`DATA_KEY`), `mfa_challenges`, `recovery_codes`, `setup` / `enable` / `DELETE` / `recovery-codes`, `POST /v1/auth/mfa`; mọi luồng đăng nhập (kể cả Google) trả `mfa_required` khi đã bật; `reauth` dạng `totpCode`.
  Test (`Clock` giả): mã đúng / lệch ±1 bước / lệch 2 bước bị từ chối / dùng lại cùng mã bị từ chối; `mfaToken` hết hạn / quá 5 lần; mã khôi phục dùng một lần, `recoveryCodesLeft` giảm; bật 2FA xóa session khác; setup lại khi đã bật → 409; secret trong DB không phải plaintext.
- [ ] **D19 (tùy chọn): Docker** (deploy.md §10.5).
