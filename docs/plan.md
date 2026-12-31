# Poke Poke Backend — Kế hoạch kỹ thuật

> Trạng thái: **Phase 1 xong** (2026-12-09) (phạm vi phase: [README.md](README.md#phase)). API: [api.md](api.md). Deploy: [deploy.md](ops/deploy.md). Task: [tasks.md](tasks.md). Mục / bảng / cột chỉ dùng ở Phase 2 được đánh dấu **(P2)**.

## 1. Kiến trúc

```
                                    VPS 221.121.0.96 (Ubuntu 24.04, 1 GB)
                                    ┌──────────────────────────────────────────────────────────────────┐
dev.pokepoke-khang.duckdns.org ─┐   │ Caddy :443 (3 cert Let's Encrypt)                                │
qa.pokepoke-khang.duckdns.org  ─┼──►│   <host>/images/* → file tĩnh /srv/pokepoke/<env>/images          │
pokepoke-khang.duckdns.org     ─┘   │   <host>/*        → 127.0.0.1:<port của env>                      │
                                    │                                                                  │
                                    │ pokepoke-backend@dev  :8081 ─ /var/lib/pokepoke/dev/pokepoke.db   │
                                    │ pokepoke-backend@qa   :8082 ─ /var/lib/pokepoke/qa/pokepoke.db    │
                                    │ pokepoke-backend@prod :8083 ─ /var/lib/pokepoke/prod/pokepoke.db  │
                                    │   (cùng một binary; mỗi instance: REST /v1, job nền sync / ảnh / dọn)│
                                    │ cron: backup DB prod → ngoài VPS  (P2: Litestream → Cloudflare R2) │
                                    └──────────────────────────────────────────────────────────────────┘
                                               │                         │
                                 PokeAPI + GitHub sprites        Google certs, FCM (push, 1b)  (P2: Gmail SMTP)
```

Nguyên tắc:

1. **Client không gọi PokeAPI trực tiếp**; server là nơi duy nhất nói chuyện với PokeAPI.
2. **Dữ liệu Pokémon là cache** (mất thì sync lại được). **Dữ liệu user** (tài khoản, session, favourite) là dữ liệu thật, phải backup (prod).
3. **Mỗi môi trường một process, một file DB**, hoàn toàn tách biệt (chỉ chung binary và Caddy). Không Redis, không message queue, không Docker bắt buộc.
4. **Ảnh không đi qua process Go**: Go chỉ ghi file, Caddy phục vụ với header cache dài (client tự cache).
5. Chỉ mở port 22 / 80 / 443 (ở cả tường lửa nhà cung cấp lẫn `ufw`). Backend listen `127.0.0.1:<port>`.
6. Code **không biết** có bao nhiêu môi trường: mọi khác biệt nằm ở env file (`ENV`, `ADDR`, `DB_PATH`, `IMAGE_DIR`, `PUBLIC_BASE_URL`, `GOOGLE_CLIENT_IDS`...). Thêm môi trường (vd. stg) = thêm env file + subdomain + khối Caddy.

## 2. Tech stack

| Thành phần | Chọn | Ghi chú |
|---|---|---|
| Ngôn ngữ | Go (bản stable mới nhất lúc làm B01) | Pin trong `go.mod`, ghi vào decisions.md |
| HTTP | `net/http` + `ServeMux` (pattern `GET /v1/pokemon/{id}`) | Middleware tự viết: request id, log, recover, rate limit, auth, giới hạn body |
| JSON | `encoding/json` | |
| Log | `log/slog` JSON ra stdout → journald | |
| SQLite | `modernc.org/sqlite` (thuần Go, không cgo → cross-compile `arm64` dễ) | `journal_mode=WAL`, `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`; 1 connection ghi + pool đọc |
| SQL | `sqlc` sinh code từ `queries/*.sql` | Không ORM |
| Migration | `goose`, file SQL nhúng bằng `embed`, chạy lúc khởi động | Chỉ tiến, không sửa migration đã merge |
| HTTP client | `net/http` + timeout + retry tự viết (3 lần, backoff) | Giới hạn song song bằng channel / `semaphore` |
| Mật khẩu **(P2)** | `golang.org/x/crypto/argon2` (Argon2id, m=19 MiB, t=2, p=1) | Lưu dạng PHC string |
| Access token **(1e)** | `github.com/golang-jwt/jwt/v5`, HS256 | Kiểm bằng `jwt.WithValidMethods(["HS256"])` (chặn `alg=none` / đổi thuật toán), `WithIssuer`, `WithAudience`, `WithExpirationRequired`, `WithLeeway(30s)`, `WithTimeFunc` lấy từ `Clock`; chọn khóa theo header `kid` |
| Google login | `google.golang.org/api/idtoken` (`Validate` ID token) | `Validate` chỉ nhận **một** audience, mà `GOOGLE_CLIENT_IDS` có thể nhiều giá trị: gọi với audience rỗng rồi tự kiểm `aud` thuộc danh sách (đọc source của version đã pin để chắc audience rỗng thì bỏ qua kiểm `aud`; nếu không, gọi lần lượt từng client ID) |
| TOTP **(P2)** | `github.com/pquerna/otp` | RFC 6238, 6 số, 30 s |
| Mã hóa secret TOTP **(P2)** | AES-256-GCM (`crypto/aes`, `crypto/cipher`) | Key từ env `DATA_KEY` |
| Rate limit | `golang.org/x/time/rate`, bucket trong bộ nhớ theo IP / email | Mất khi restart: chấp nhận được |
| Resize ảnh | `golang.org/x/image/draw` (CatmullRom) | Thumbnail PNG 256 px |
| Email **(P2)** | interface `Mailer`: `LogMailer` (local), `SMTPMailer` (prod: Gmail `smtp.gmail.com:587` + App Password) | Thư viện chuẩn `net/smtp` hoặc `wneessen/go-mail` |
| Config | Biến môi trường (`os.Getenv` + validate lúc khởi động) | |
| Test | `testing`, `net/http/httptest`, SQLite file tạm | Không cần Docker / Testcontainers |
| Lint | `golangci-lint`, `go vet`, `govulncheck` | |

Không dùng framework (Gin / Echo / Fiber): stdlib Go từ 1.22 đã có router theo method + path param, nên đủ dùng và ít phải học thêm.

### 2.1. Go hay Node.js?

| Tiêu chí | Go | Node.js (TypeScript + Fastify / Hono) |
|---|---|---|
| RAM khi chạy | ~20–40 MB | ~60–120 MB |
| Deploy | 1 file binary tĩnh, không cài gì trên VPS | Cài Node runtime + `node_modules`; module native (`argon2`, `better-sqlite3`) phải build đúng kiến trúc CPU (x64 / arm64) |
| Cập nhật / bảo trì | Thư viện chuẩn rất đầy đủ, ít dependency, hiếm khi vỡ khi nâng version | Nhiều dependency, hệ sinh thái thay đổi nhanh, `npm audit` thường xuyên có cảnh báo |
| Concurrency | Goroutine; job nền (sync, tải ảnh) chạy song song tự nhiên trong cùng process | Event loop một luồng; CPU nặng (Argon2, resize ảnh) phải dùng worker thread / module native để không chặn request khác |
| Kiểu dữ liệu | Static, compiler bắt lỗi; không null safety như Kotlin | TypeScript tốt, nhưng chỉ kiểm lúc compile; dữ liệu runtime cần thêm thư viện validate (`zod`) |
| Thư viện auth | Đủ: `x/crypto/argon2`, `pquerna/otp`, `api/idtoken` | Nhiều hơn: `otplib`, `google-auth-library`, cả framework auth (Better Auth, Lucia...) |
| Dùng chung code với web | Không (sinh type từ OpenAPI) | Có thể chia sẻ type với web frontend TypeScript |
| Học từ nền Kotlin | Cú pháp khác, đơn giản, ít khái niệm; phải quen xử lý lỗi `if err != nil` | Quen thuộc hơn (lambda, async / await gần coroutine); bẫy `this`, `any`, cấu hình tool (tsconfig, ESM / CJS) |
| Tài liệu / cộng đồng | Nhiều | Nhiều nhất |

**Chọn Go**: VPS nhỏ (1 GB chạy 3 môi trường), deploy một file binary hợp với bài học "deploy từ nền tảng", ít dependency phải bảo trì. Node.js chỉ đáng chọn hơn nếu sau này viết web frontend bằng TypeScript **và** muốn chia sẻ code với backend. Lý do này yếu, vì client nào cũng có thể sinh type từ `openapi.yaml`.

**Phương án nhẹ hơn nữa đã cân nhắc:** PocketBase (Go + SQLite, có sẵn OAuth2, OTP, MFA). Không chọn vì MFA của nó là "hai phương thức đăng nhập" chứ không phải TOTP authenticator app, phải viết hook để wrap PokeAPI, và ít bài học backend hơn. **Kotlin / Ktor** (phương án cũ) cần JVM ~300 MB RAM, VPS phải ≥ 1 GB.

## 3. Cấu trúc repo backend

```
pokepoke-backend/
  cmd/server/                  ← main.go: đọc config, mở DB, migrate, start, graceful shutdown; services / routes / jobs / admin / push.go: nối dependency
  internal/                    ← 3 nhóm, giải thích từng package: internal/README.md
    feature/                   ← phục vụ app: <nhóm>/<tính năng>/ (B55); pokemon/ (nhiều tính năng cùng đọc) và chatbot/ đứng riêng
      pokemon/                 ← handler, service, sync jobs
        pokeapi/               ← PokeAPI client + DTO + mapper; testdata/ là JSON mẫu thật
        search/                ← search index (tìm gần đúng)
        images/                ← Store (ghi file nguyên tử, thumbnail), CacheJob
      user/                    ← auth/ (handler, service, session, google, reauth; (P2) password, otp, totp, recovery, mailer),
                                 appearance/, favourite/, heartbeat/ (1c: handler + service + dọn bản ghi cũ)
      chatbot/                 ← trả lời theo mẫu câu (rules.json); đứng riêng vì sẽ lớn thêm khi dùng AI
      explore/                 ← quiz/, rewards/
      money/                   ← payment/ (nạp, gói, lịch sử, cổng giả), credit/ (sổ credit)
      crm/                     ← events/, segment/, journey/, campaign/, push/ (Sender FCM HTTP v1, RandomPokemonJob)
      release/                 ← flags/, appconfig/ (B23: phiên bản app tối thiểu, middleware 426)
    admin/                     ← (1c) dashboard /admin; admin.go chỉ nối các phần (B45)
      auth/                    ← đăng nhập, phiên, CSRF, giới hạn số lần đăng nhập
      ui/                      ← khung trang: site.go, screen.go, funcs.go (hàm cho template), templates/, static/ (B47)
        menu/                  ← sidebar, đường dẫn các trang, tab Money
        table/                 ← cột, bộ lọc, phân trang
        form/                  ← bước xác nhận, ô chọn, chống gửi hai lần
        widget/                ← nhãn trạng thái, biểu đồ, dòng "cũ → mới"
        format/                ← chữ cho giờ, tiền, dung lượng, email che
      pages/<nhóm>/<trang>/    ← mỗi trang một thư mục = một package: code Go, *.html, test
        monitor/ users/ crm/ features/ money/   ← đúng năm nhóm của menu
      tests/                   ← test nhìn cả dashboard: menu, hộp thoại, file tĩnh, cột, cấu trúc
      testsupport/             ← server/ (dựng dashboard, gửi request), seed/ (dữ liệu mẫu), fakes/; chỉ test được import
    platform/                  ← nền dùng chung, không biết nghiệp vụ
      config/                  ← Config struct + Load() từ env
      server/                  ← router, health, graceful shutdown
      httpx/                   ← middleware, writeJSON, writeError (api.md §7), parse/validate query
      db/                      ← Open(), migrations/*.sql (embed), queries/*.sql, sqlc output (db/sqlc)
      clock/                   ← interface Clock (test được thời gian)
      monitor/                 ← bộ thu số liệu cho dashboard, không import admin / feature
        jobstatus/             ← (1c) registry trạng thái job nền (lần chạy / lỗi gần nhất)
        logbuf/                ← (1c) slog handler giữ N dòng log gần nhất trong RAM
        machine/               ← (B21) bộ nhớ, đĩa, trạng thái backup
        traffic/               ← (B20) middleware đếm request theo route
  deploy/scripts/              ← setup/, secrets/, release/, backup/, ci/, vps/, lib/ (từng script: README.md trong đó)
  deploy/config/               ← caddy/, systemd/, env/<env>.env.example, launchd/; (P2) litestream.yml
  deploy/test/run.sh           ← kiểm script (make deploy-check)
  docs/                        ← README, plan, api, tasks, decisions; ops/ (deploy, runbook); archive/ (lịch sử)
  sqlc.yaml, Makefile, .golangci.yml, .env.example, CLAUDE.md
```

Phân lớp **handler → service → store (sqlc)**. Handler chỉ parse / validate / map lỗi; service chứa nghiệp vụ và nhận interface (store, clock, mailer, pokeapi client) để test bằng fake.

## 4. Storage (SQLite)

```sql
-- 001_pokemon.sql
CREATE TABLE pokemon (
  id           INTEGER PRIMARY KEY,           -- id PokeAPI
  name         TEXT NOT NULL UNIQUE,
  position     INTEGER NOT NULL UNIQUE,       -- thứ tự trong /pokemon của PokeAPI (không sắp theo id: form 10001+ nằm cuối)
  types        TEXT NOT NULL DEFAULT '[]',    -- JSON array key, điền khi có detail
  image_status TEXT NOT NULL DEFAULT 'pending' CHECK (image_status IN ('pending','cached','missing')),
  updated_at   INTEGER NOT NULL               -- epoch millis (toàn bộ thời gian lưu kiểu này)
);
CREATE TABLE pokemon_detail (
  pokemon_id INTEGER PRIMARY KEY REFERENCES pokemon(id) ON DELETE CASCADE,
  payload    TEXT NOT NULL,                   -- JSON đã map sẵn theo api.md §3.2 (không có URL ảnh)
  fetched_at INTEGER NOT NULL
);
CREATE TABLE sync_state (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at INTEGER NOT NULL);

-- 002_auth.sql (Phase 1)
CREATE TABLE users (
  id                TEXT PRIMARY KEY,         -- UUID v7
  email             TEXT NOT NULL UNIQUE COLLATE NOCASE,  -- đã trim + lowercase
  email_verified_at INTEGER,                  -- NULL = chưa xác thực (Phase 1: user Google luôn đã xác thực)
  password_hash     TEXT,                     -- NULL = không có mật khẩu (Phase 1: luôn NULL; P2 mới dùng)
  display_name      TEXT NOT NULL,
  created_at        INTEGER NOT NULL
);
CREATE TABLE user_identities (                -- tài khoản liên kết bên ngoài
  provider   TEXT NOT NULL,                   -- 'google'
  subject    TEXT NOT NULL,                   -- claim `sub` của Google
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  email      TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  PRIMARY KEY (provider, subject)
);
CREATE TABLE sessions (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash   BLOB NOT NULL UNIQUE,          -- SHA-256(token), không lưu token gốc
  device_name  TEXT,                          -- từ header X-Device-Name do client gửi
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER NOT NULL,
  expires_at   INTEGER NOT NULL
);
CREATE INDEX sessions_user ON sessions(user_id);

-- 003_favourite.sql (Phase 1)
CREATE TABLE favourites (
  user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  pokemon_id INTEGER NOT NULL REFERENCES pokemon(id),   -- giữ được vì Phase 1 đã có bảng pokemon (B04)
  added_at   INTEGER NOT NULL,
  PRIMARY KEY (user_id, pokemon_id)
);

-- 004_push.sql (Phase 1b)
CREATE TABLE push_sends (                     -- một hàng = một mốc của một topic đã xử lý (kể cả khi gửi lỗi)
  topic      TEXT NOT NULL,
  slot_at    INTEGER NOT NULL,                -- mốc gửi (epoch millis, 00:00 UTC + k × interval)
  pokemon_id INTEGER NOT NULL,
  status     TEXT NOT NULL CHECK (status IN ('pending','sent','failed')),
  message_id TEXT,                            -- name FCM trả về khi sent
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (topic, slot_at)
);

-- 005_heartbeat.sql (Phase 1c)
CREATE TABLE client_installations (           -- một hàng = một bản cài app (api.md §11)
  installation_id TEXT PRIMARY KEY,           -- UUID client tự sinh
  platform        TEXT NOT NULL CHECK (platform IN ('android','ios')),
  flavor          TEXT NOT NULL,
  app_version     TEXT NOT NULL,
  build_number    INTEGER NOT NULL,
  os_version      TEXT NOT NULL,
  device_model    TEXT NOT NULL,
  locale          TEXT NOT NULL,
  push_enabled    INTEGER NOT NULL,           -- 0 / 1
  user_id         TEXT REFERENCES users(id) ON DELETE SET NULL,  -- NULL = chưa đăng nhập
  first_seen_at   INTEGER NOT NULL,
  last_seen_at    INTEGER NOT NULL
);
CREATE INDEX client_installations_last_seen ON client_installations(last_seen_at);

-- 006_session_rotation.sql (Phase 1e): refresh token xoay vòng (§7.1). sessions.token_hash từ nay là hash của refresh token hiện tại
ALTER TABLE sessions ADD COLUMN prev_token_hash BLOB;    -- hash refresh token ngay trước lần xoay gần nhất
ALTER TABLE sessions ADD COLUMN rotated_at      INTEGER; -- lúc xoay gần nhất (epoch millis); NULL = chưa xoay
CREATE INDEX sessions_prev_token ON sessions(prev_token_hash);

-- (P2) email + OTP: migration lấy số kế tiếp lúc làm (007 đã là app_config, B24)
CREATE TABLE otp_codes (
  id          TEXT PRIMARY KEY,
  email       TEXT NOT NULL COLLATE NOCASE,
  purpose     TEXT NOT NULL CHECK (purpose IN ('verify_email','login','reset_password')),
  code_hash   BLOB NOT NULL,                  -- HMAC-SHA256(OTP_KEY, code)
  attempts    INTEGER NOT NULL DEFAULT 0,
  expires_at  INTEGER NOT NULL,
  consumed_at INTEGER,
  created_at  INTEGER NOT NULL
);
CREATE INDEX otp_email_purpose ON otp_codes(email, purpose, created_at);

-- (P2) MFA: migration lấy số kế tiếp lúc làm
ALTER TABLE users ADD COLUMN totp_secret_enc BLOB;     -- AES-GCM; có khi đang setup hoặc đã bật
ALTER TABLE users ADD COLUMN totp_enabled_at INTEGER;  -- NULL = chưa bật 2FA
ALTER TABLE users ADD COLUMN totp_last_step  INTEGER;  -- chống dùng lại cùng một mã TOTP
CREATE TABLE mfa_challenges (                 -- bước 2 của đăng nhập khi đã bật 2FA
  id          TEXT PRIMARY KEY,
  user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  token_hash  BLOB NOT NULL UNIQUE,
  attempts    INTEGER NOT NULL DEFAULT 0,
  expires_at  INTEGER NOT NULL,
  consumed_at INTEGER
);
CREATE TABLE recovery_codes (
  user_id   TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  code_hash BLOB NOT NULL,                    -- SHA-256 (mã đủ dài ngẫu nhiên, không cần Argon2)
  used_at   INTEGER,
  PRIMARY KEY (user_id, code_hash)
);
```

- Migration **chỉ tiến**, không sửa file đã merge: Phase 1 chỉ tạo bảng cần dùng; Phase 2 thêm bảng / cột bằng migration mới (`ALTER TABLE ... ADD COLUMN` nullable, tương thích ngược). Số thứ tự file thực tế theo thứ tự merge.

- URL ảnh **không lưu trong DB**, dựng từ `PUBLIC_IMAGE_BASE_URL` khi trả response.
- Ghi DB qua **một** `*sql.DB` có `SetMaxOpenConns(1)` (SQLite chỉ một writer); đọc qua pool riêng. Tránh lỗi `SQLITE_BUSY`.
- Giới hạn của SQLite: chỉ chạy được trên **một máy**. Nếu sau này cần nhiều instance thì chuyển Postgres; schema trên viết SQL chuẩn nên chuyển dễ.

## 5. Cache & đồng bộ PokeAPI

### 5.1. Catalog

- `CatalogSync`: `GET /pokemon?offset=0&limit=100000` (1 request, ~1.300 item) → upsert `pokemon(id, name, position)`. Id tách từ `url` (`.../pokemon/25/` → 25).
- Chạy lúc khởi động nếu bảng rỗng, sau đó mỗi 24 h (goroutine + `time.Ticker`, dừng theo `context` khi shutdown).
- Item biến mất khỏi PokeAPI: không xóa (favourite có thể trỏ tới), đặt `position` âm để ẩn khỏi list.

### 5.2. Detail

- **Read-through**: có trong `pokemon_detail` và chưa quá 30 ngày → trả. Chưa có → gọi `pokemon` → `pokemon-species` → `evolution-chain` (species id lấy từ `pokemon.species.url`, chain id lấy từ `species.evolution_chain.url`) → map → lưu → trả. Quá hạn → trả bản cũ, làm mới ở nền.
- **Chống gọi trùng**: `golang.org/x/sync/singleflight` theo id.
- **Warmup**: sau catalog sync, lấy detail cho mọi id chưa có, tối đa 4 request song song. Lỗi thì bỏ qua và để lần sau. Sau warmup, `pokemon.types` đầy đủ.
- PokeAPI lỗi: có bản cũ → trả bản cũ; không có → `502 upstream_unavailable`.

### 5.3. Ảnh

- Nguồn: `https://raw.githubusercontent.com/PokeAPI/sprites/master/sprites/pokemon/other/official-artwork/{id}.png`.
- `ImageCacheJob`: tải các ảnh `pending` **theo thứ tự `position`** (trang đầu có ảnh sớm nhất), 2 tải song song. Ghi `artwork/{id}.png` và `thumb/{id}.png` (256 px) vào `IMAGE_DIR`, ghi file tạm rồi `os.Rename`. HTTP 404 → `missing`.
- Response **luôn trỏ về server**, không bao giờ trả URL bên ngoài (client chỉ làm việc với API của mình):
  - `cached` → `{PUBLIC_IMAGE_BASE_URL}/artwork/{id}.png`, `/thumb/{id}.png`.
  - `pending` (chưa tải xong) hoặc `missing` (nguồn không có ảnh) → `{PUBLIC_IMAGE_BASE_URL}/placeholder.png` cho cả `imageUrl` lẫn `thumbnailUrl`. Không trả `null`.
- `placeholder.png` nằm trong repo backend (nhúng bằng `embed`), được ghi vào `IMAGE_DIR` lúc khởi động nếu chưa có.
- Khi ảnh tải xong, URL trong response đổi từ placeholder sang URL thật. Client tải ảnh mới vì URL khác (list có `max-age=300`, nên chậm nhất 5 phút sau sẽ thấy). Ảnh thật và placeholder đều không bao giờ đổi nội dung, nên giữ được header `immutable`.
- Dung lượng ≈ 200–400 MB (artwork) + ~50 MB (thumbnail).
- Caddy phục vụ `/images/*` với `Cache-Control: public, max-age=31536000, immutable`. Local: `SERVE_IMAGES=true` để Go tự phục vụ bằng `http.FileServer`.

## 6. Search (fuzzy, trong bộ nhớ)

- Danh sách `(id, name, position)` giữ trong bộ nhớ (`atomic.Pointer`), dựng lại sau mỗi lần catalog sync. ~1.300 phần tử nên duyệt hết mỗi request vẫn < 1 ms.
- `q` chuẩn hóa: trim, lowercase, chỉ giữ `[a-z0-9-]`, 1..50 ký tự.
- `q` là số → khớp `id` đứng đầu.
- Điểm: khớp chính xác (1.0) > tiền tố (0.9) > chứa chuỗi con (0.8) > Jaro-Winkler ≥ 0.85, hoặc Levenshtein ≤ 2 khi `len(q) ≥ 4`. Bằng điểm thì xếp theo `position`.
- Trả cùng hình dạng item của list (có ảnh và types, lấy từ DB theo danh sách id).

## 7. Auth

### 7.0. Phạm vi theo phase

| Phase 1 | Phase 2 (P2) |
|---|---|
| Đăng nhập Google (§7.3, nhánh 2 · 5 · 6) | Đăng ký / đăng nhập email + mật khẩu (§7.2, §7.3), OTP email (§7.4), quên mật khẩu (§7.5) |
| Session, middleware Bearer, logout, `/v1/me`, phiên đăng nhập (§7.1); **(1e)** access token JWT + refresh token xoay vòng | Liên kết Google với tài khoản email có sẵn (§7.3 nhánh 3 · 4) |
| Xác minh lại bằng Google ID token (§7.6a) | 2FA TOTP (§7.6), `mfa_required` |
| Rate limit, giới hạn body, không log bí mật, job dọn session (§7.7) | Email thông báo sự kiện bảo mật |

Thiết kế Phase 1 **không chặn** Phase 2: `LoginResult` đã có trường `status` (Phase 1 luôn `authenticated`), `users.email` UNIQUE và `password_hash` nullable có sẵn, nên Phase 2 chỉ thêm bảng / cột / endpoint, không đổi hợp đồng cũ.

### 7.1. Khái niệm

- **Danh tính = email** (không còn username). Một user có thể có mật khẩu, liên kết Google, hoặc cả hai (Phase 1: chỉ Google).
- **Token (Phase 1e)**: đăng nhập tạo một **session** (một hàng `sessions`, một thiết bị) và trả một cặp token:
  - **Access token**: JWT HS256, sống `ACCESS_TOKEN_TTL` (mặc định **15 phút**), gửi qua `Authorization: Bearer <accessToken>`. Header `kid`; claims `iss` = `PUBLIC_BASE_URL`, `aud` = `pokepoke-api`, `sub` = user id, `sid` = session id, `iat`, `exp`. Ký bằng khóa đầu tiên của `JWT_SIGNING_KEYS`, kiểm bằng khóa có `kid` tương ứng (xoay khóa: thêm khóa mới lên đầu, giữ khóa cũ ít nhất `ACCESS_TOKEN_TTL` rồi bỏ). Middleware **chỉ kiểm chữ ký + claims, không đọc DB**; token không phải JWT hợp lệ → `401 unauthorized`, JWT hết hạn → `401 token_expired`.
  - **Refresh token**: 32 byte ngẫu nhiên (`crypto/rand`), base64url; server chỉ lưu SHA-256 (`sessions.token_hash`). Hết hạn sau **60 ngày không refresh** (sliding: mỗi lần refresh đặt `expires_at` = now + 60 ngày, cập nhật `last_used_at`). Chỉ dùng ở `POST /v1/auth/refresh` và `POST /v1/auth/logout`, không dùng làm Bearer.
  - **Xoay vòng**: mỗi lần refresh phát refresh token **mới** (`prev_token_hash` := hash cũ, `rotated_at` := now). Refresh token cũ gửi lại trong **60 giây** sau lần xoay (response trước bị mất mạng, client gửi lại) → vẫn hợp lệ, xoay tiếp. Gửi lại **sau 60 giây** → coi như bị lộ: xóa session, `401`. Client phải refresh **một luồng một lúc** (api.md §8).
  - **Thu hồi**: logout / xóa phiên / xóa tài khoản / (P2) đổi mật khẩu, tắt 2FA xóa hàng `sessions` → refresh token chết ngay; access token đã phát **còn dùng được tối đa `ACCESS_TOKEN_TTL`** (chấp nhận, đổi lấy việc không đọc DB mỗi request). Riêng user đã bị xóa: endpoint cần dữ liệu user trả `401` (không `500`).
  - `last_used_at` của phiên chỉ cập nhật khi refresh (chính xác đến ~15 phút).
- **Kết quả đăng nhập** (mọi cách đăng nhập đều trả một trong ba, api.md §4; Phase 1 chỉ có `authenticated` hoặc lỗi):
  - `authenticated` + `session` (token).
  - `mfa_required` + `mfaToken` (sống 5 phút, tối đa 5 lần nhập sai) khi user đã bật 2FA.
  - Lỗi (vd. `email_not_verified`).

### 7.2. Đăng ký email + mật khẩu (P2)

1. `POST /v1/auth/register {email, password, displayName}` → tạo user chưa xác thực, gửi OTP `verify_email` → `202`. Email đã tồn tại thì **vẫn trả 202** (không lộ email đã đăng ký) và gửi email "bạn đã có tài khoản" thay vì OTP.
2. `POST /v1/auth/email/verify {email, code}` → đặt `email_verified_at` → trả kết quả đăng nhập (đăng nhập luôn).
- Mật khẩu 8–128 ký tự, không trim, không bắt buộc loại ký tự (NIST 800-63B). Có thể chặn top 10k mật khẩu phổ biến (file nhúng).

### 7.3. Đăng nhập

- **Mật khẩu (P2)** `POST /v1/auth/login {email, password}`: sai email **hoặc** mật khẩu → cùng lỗi `invalid_credentials`. Email không tồn tại vẫn chạy hash giả để thời gian phản hồi như nhau. Chưa xác thực email → `403 email_not_verified` và tự gửi OTP mới (có cooldown).
- **OTP email, không mật khẩu (P2)**: `POST /v1/auth/otp/request {email, purpose: "login"}` → luôn `202`. Nếu email có tài khoản đã xác thực thì gửi mã. `POST /v1/auth/otp/verify {email, purpose: "login", code}` → kết quả đăng nhập.
- **Google**: client dùng SDK Google của nền tảng để lấy **ID token** → `POST /v1/auth/google {idToken}`. Server:
  1. `idtoken.Validate` (kiểm chữ ký, `iss`, `exp`), `aud` phải thuộc `GOOGLE_CLIENT_IDS` của **môi trường đó** (Android và web dùng Web client ID, iOS dùng iOS client ID; xem deploy.md §6); yêu cầu `email_verified = true`.
  2. Có `user_identities(google, sub)` → user đó.
  3. **(P2)** Không có, nhưng có user cùng email **đã xác thực** → liên kết identity vào user đó (cả hai phía đều đã xác thực email nên an toàn).
  4. **(P2)** Có user cùng email **chưa xác thực** → user đó chưa chứng minh sở hữu email: xóa `password_hash` của bản chưa xác thực, đánh dấu đã xác thực, rồi liên kết. Tránh trường hợp kẻ xấu đăng ký trước bằng email người khác.
  5. Không có gì → tạo user mới (đã xác thực, không mật khẩu, `display_name` = `name` của Google).
  6. Trả kết quả đăng nhập. **(P2)** **2FA vẫn áp dụng** cho đăng nhập Google.
  - Phase 1 chưa có tài khoản email, nên nhánh 3 / 4 không xảy ra; nếu vẫn gặp user cùng email mà không có identity Google (không nên có) → trả `409 account_conflict`, ghi log để điều tra, không tự liên kết.

### 7.4. OTP email (P2) (dùng chung cho `verify_email`, `login`, `reset_password`)

- 6 chữ số từ `crypto/rand`, sống **10 phút**, tối đa **5 lần nhập sai** (quá thì mã bị hủy). Mã mới tạo ra thì các mã cũ cùng `purpose` hết hiệu lực.
- Lưu `HMAC-SHA256(OTP_KEY, email|purpose|code)`, so sánh bằng `hmac.Equal`.
- Gửi lại: cooldown 60 s; tối đa 5 mã / giờ / email và 20 / giờ / IP.
- Email gửi bằng 2 ngôn ngữ theo header `Accept-Language` của client (`en`, `vi`; mặc định `en`). Template nằm ở backend.

### 7.5. Quên mật khẩu (P2)

`otp/request {purpose: "reset_password"}` → `POST /v1/auth/password/reset {email, code, newPassword}` → đổi hash, **xóa mọi session**, đánh dấu email đã xác thực → trả kết quả đăng nhập (nếu có 2FA thì vẫn `mfa_required`).

### 7.6. 2FA TOTP (P2)

- **Bật**: `POST /v1/me/2fa/totp/setup` → tạo secret, lưu mã hóa (chưa bật) → trả `secret` + `otpauthUri` (`otpauth://totp/PokePoke:<email>?secret=...&issuer=PokePoke`). Client hiển thị QR / nút mở app authenticator / cho copy secret. `POST /v1/me/2fa/totp/enable {code}` → đúng mã thì đặt `totp_enabled_at`, sinh **10 mã khôi phục** (dạng `xxxx-xxxx`), trả về **một lần duy nhất**, và xóa mọi session khác.
- **Xác minh khi đăng nhập**: `POST /v1/auth/mfa {mfaToken, code}` hoặc `{mfaToken, recoveryCode}`. TOTP chấp nhận lệch ±1 bước (±30 s), từ chối mã có step ≤ `totp_last_step` (chống dùng lại). Mã khôi phục dùng một lần.
- **Tắt**: `DELETE /v1/me/2fa/totp` với `{code}` hoặc `{recoveryCode}` → xóa secret và mã khôi phục.
- **Sinh lại mã khôi phục**: `POST /v1/me/2fa/recovery-codes {code}`.
- Hành động nhạy cảm (đổi mật khẩu, tắt 2FA, xóa tài khoản) yêu cầu xác minh lại (§7.6a).

### 7.6a. Xác minh lại (`reauth`)

Hành động nhạy cảm gửi kèm `reauth` (api.md §5), một trong:

| Dạng | Phase | Dùng khi |
|---|---|---|
| `{ "googleIdToken": "..." }` | **1** | User có liên kết Google: client gọi lại Google Sign-In để lấy ID token **mới**. Server kiểm như §7.3 bước 1, thêm: `sub` phải là identity Google **của chính user đang đăng nhập**, và token phát hành (`iat`) không quá 5 phút |
| `{ "password": "..." }` | P2 | User có mật khẩu |
| `{ "totpCode": "..." }` | P2 | User đã bật 2FA |
| `{ "emailOtp": "..." }` | P2 | User không có mật khẩu (OTP `purpose: "login"`) |

Phase 1 chỉ `DELETE /v1/me` cần `reauth`. Không cần SMTP ở Phase 1 nhờ dạng `googleIdToken`.

### 7.7. Bảo vệ chung

- (1c) Dashboard `/admin`: đăng nhập riêng, 5 lần / phút / IP (§8b).
- Rate limit theo IP: IP thật lấy từ `X-Forwarded-For` (Caddy tự thêm) **chỉ khi** kết nối đến từ `127.0.0.1` và `TRUSTED_PROXY=true`; ngược lại dùng địa chỉ kết nối. Không có Cloudflare nên không dùng `CF-Connecting-IP`. Giới hạn: `/v1/auth/*` (cả `refresh`) 10 / phút; còn lại 120 / phút. (P2) Thêm giới hạn theo email ở login (10 lần sai / 15 phút → `429`).
- Body tối đa 16 KB.
- Log **không bao giờ** ghi mật khẩu, OTP, token (access / refresh / session), khóa ký JWT, secret TOTP, ID token, header `Authorization`.
- Job dọn dẹp hằng ngày: session hết hạn; (P2) OTP / mfa challenge hết hạn.
- (P2) Email gửi khi có sự kiện bảo mật: bật / tắt 2FA, đổi mật khẩu, liên kết Google.

### 7.8. CORS (cho web client sau này)

- `CORS_ALLOWED_ORIGINS` rỗng (mặc định) → không trả header CORS; app native không cần CORS.
- Có giá trị → middleware CORS chỉ cho phép đúng các origin đó, cho phép header `Authorization`, `Content-Type`, `Accept-Language`, `X-Device-Name`.
- Web client cũng dùng `Authorization: Bearer` như mobile. Nếu muốn lưu token bằng cookie `HttpOnly` thay vì JS storage thì đó là thay đổi API, làm sau (thêm `/v2` hoặc endpoint riêng).

## 8. Favourite

- Server là nguồn sự thật; client có thể cache cục bộ để hiển thị offline.
- `PUT /v1/me/favourites/{pokemonId}` / `DELETE ...` là **idempotent**; `PUT` lần hai không đổi `added_at`.
- `GET /v1/me/favourites` trả item đầy đủ (id, tên, ảnh, types, `addedAt`), mới nhất trước.
- Giới hạn 2.000 / user. `pokemonId` không tồn tại → `404 pokemon_not_found`.
- Vì PUT / DELETE idempotent nên client có thể cập nhật lạc quan rồi retry an toàn.

## 8a. Push: Pokémon ngẫu nhiên (Phase 1b)

Hợp đồng tin (topic, lịch, payload): [api.md §10](api.md#10-push-notification-pokémon-ngẫu-nhiên-phase-1b).

- **Gửi theo topic**, không lưu FCM token: không cần bảng thiết bị, không cần API đăng ký, người chưa đăng nhập vẫn nhận. Gửi theo user (vd. "Pokémon trong favourite của bạn") để phase sau.
- **`push.Sender`** (interface `Send(ctx, Message) (messageID string, err error)`): bản thật gọi `POST https://fcm.googleapis.com/v1/projects/<FCM_PROJECT_ID>/messages:send` qua `google.golang.org/api/fcm/v1` (đã có module `google.golang.org/api`, không thêm dependency), xác thực bằng service account (scope `https://www.googleapis.com/auth/firebase.messaging`). Test dùng fake. Lỗi 4xx (sai topic / payload) không retry; 5xx / 429 / mạng retry 3 lần backoff (≤ thời gian còn lại của mốc).
- **`RandomPokemonJob`** (một goroutine, dừng theo `context` như các job khác; mỗi topic trong `PUSH_TOPICS` một lịch riêng):
  1. Mốc hiện tại `slot = floor((now - 00:00 UTC hôm nay) / interval) × interval` (dùng `Clock`); ngủ tới mốc kế tiếp.
  2. Tới mốc: `INSERT INTO push_sends (topic, slot_at, pokemon_id, status='pending')`; trùng khóa → mốc này đã xử lý (instance trước, trước khi restart) → bỏ qua. **Ghi trước rồi mới gửi**: crash giữa chừng thì lần sau thấy hàng `pending` và không gửi lại (thà mất một tin còn hơn gửi trùng).
  3. Chọn Pokémon: ngẫu nhiên trong `pokemon` có `position >= 0`, trừ `pokemon_id` của 50 hàng mới nhất của topic đó; catalog chưa sync (rỗng) → bỏ mốc, log warn, không ghi hàng.
  4. Gửi; cập nhật `status = 'sent'` + `message_id`, hoặc `'failed'` (log lỗi, không gửi lại ở mốc này).
  5. Khởi động: mốc hiện tại chưa có hàng và `now - slot <= min(interval / 2, 15 phút)` → gửi ngay (restart / deploy ngay sau mốc không làm mất tin); quá hạn → chờ mốc sau.
- Dọn `push_sends` cũ hơn 30 ngày (chung job dọn hiện có hoặc trong job này).
- Log mỗi lần gửi: topic, slot, pokemon id, message id hoặc lỗi. Không log nội dung credential.

## 8b. Giám sát: heartbeat + dashboard (Phase 1c)

Mỗi môi trường có dashboard riêng ở `https://<tên miền của env>/admin` ([deploy.md §2](ops/deploy.md#2-tên-miền-không-mua-domain)), chạy **trong cùng binary** (không thêm service, không thêm tên miền DuckDNS, Caddy không đổi vì mọi path đã proxy về backend). Mỗi dashboard chỉ thấy dữ liệu của môi trường đó.

**Heartbeat client** (`internal/feature/user/heartbeat`, hợp đồng api.md §11): validate → upsert `client_installations` theo `installation_id` (giữ `first_seen_at`); Bearer hợp lệ → gắn `user_id`, sai → bỏ qua (không 401). Job dọn hằng ngày xóa hàng có `last_seen_at` cũ hơn 90 ngày.

**Heartbeat backend** (`internal/platform/monitor/jobstatus`): mỗi job nền (catalog sync, warmup, image cache, push theo từng topic, dọn dẹp) báo `Start` / `Finish(err)` vào một registry trong RAM; dashboard hiện lần chạy gần nhất, thời lượng, lỗi gần nhất, lần chạy kế (nếu job biết). Không lưu DB (restart thì reset, có ghi thời điểm khởi động).

**Log gần nhất** (`internal/platform/monitor/logbuf`): `slog.Handler` bọc handler JSON hiện có, ghi thêm mỗi record vào ring buffer **2.000 dòng** trong RAM (mất khi restart; lịch sử đầy đủ vẫn ở `journalctl`). Lý do không đọc journald: user `pokepoke` không có quyền đọc journal, cấp quyền thì đọc được log của cả máy. Log vốn không chứa secret (§7.7) nên hiển thị được nguyên văn. (B19) Request `/admin` và `/admin/*` có status < 400 **không** ghi log `request` (trang Tổng quan tự tải lại 30 s sẽ đẩy log thật khỏi buffer); 4xx / 5xx và log sự kiện của dashboard vẫn ghi, Caddy access log vẫn có mọi request.

**Đăng nhập** (`internal/admin/auth`):
- Một tài khoản: `ADMIN_USERNAME` (mặc định `admin`) + `ADMIN_PASSWORD_HASH` (bcrypt, tạo bằng `deploy/scripts/secrets/secrets.sh gen-admin <env>` trên Mac, deploy.md §6b). `ADMIN_PASSWORD_HASH` rỗng → mọi path `/admin*` trả 404 (tắt dashboard). Chưa có phân quyền.
- `GET /admin/login` (form) · `POST /admin/login` (form `username`, `password`; so sánh bằng `bcrypt.CompareHashAndPassword`, username so sánh hằng thời gian; sai → cùng thông báo cho sai username / mật khẩu) · `POST /admin/logout`.
- Phiên: token ngẫu nhiên 32 byte trong cookie `pp_admin` (`HttpOnly`, `Secure`, `SameSite=Strict`, `Path=/admin`), lưu **trong RAM** (map token-hash → hạn), hạn 12 giờ tuyệt đối. Restart = đăng xuất hết (chấp nhận được với một admin).
- Rate limit `POST /admin/login`: 5 / phút / IP (cùng cách lấy IP §7.7) → `429`. Log mỗi lần đăng nhập thành công / thất bại (không log mật khẩu).
- Mọi trang `/admin*` (trừ login): chưa đăng nhập → 303 về `/admin/login`. Header: `Cache-Control: no-store` (riêng `/admin/static/*`: `public, max-age=31536000, immutable`, trang liên kết bằng `?v=<version>`), `X-Frame-Options: DENY`, `Content-Security-Policy: default-src 'self'; style-src 'self' 'unsafe-inline'`, `Referrer-Policy: same-origin`. Form POST chỉ nhận khi `Origin` (nếu có) trùng `PUBLIC_BASE_URL`, hoặc `Origin: null` kèm `Sec-Fetch-Site: same-origin` (chống CSRF thêm cho `SameSite`).

**Trang** (HTML render ở server bằng `html/template`, CSS nhúng, một script nhỏ tự viết, không thư viện JS; bảng có phân trang đơn giản bằng query `?page=`):

**Trình bày** (B18, B44): chữ trên giao diện bằng tiếng Anh, CSS thuần + `<details>` + `title`, một script nhỏ tự viết (`ui/static/admin.js`, không thư viện), hỗ trợ dark mode (`prefers-color-scheme`). Làm cho **desktop trước** (1280–1920 px); cửa sổ hẹp chỉ cần không vỡ. **Mỗi chỉ số** có một dòng mô tả luôn hiện dưới giá trị (đo cái gì, cửa sổ thời gian, nguồn, khi nào là có vấn đề); mỗi mục có câu giới thiệu; **mỗi cột** của mọi bảng có giải thích (`title` trên `<th>` + khối "What do these columns mean?" dưới bảng, chữ giải thích nằm ở `columns.go` của từng trang (`internal/admin/pages/<nhóm>/<trang>`)). Thời gian hiện dạng tương đối ("3 min ago", "in 12 min", tính theo `Clock`) kèm UTC tuyệt đối. Màu nhấn theo env: dev xanh dương, qa hổ phách, prod đỏ.

**Lịch sử thay đổi** (B46): chỉ ghi cái gì đã đổi, mỗi trường một dòng, chữ như trên form (`Rollout 0% → 100%`, `iOS minimum version 1.6.0 → 1.7.0`, `Feature off → on`; `0.0.0` đọc là "any version"), giá trị cũ mờ, mới đậm; lần lưu đầu của một flag là một câu "First set up: …"; trạng thái đầy đủ sau khi đổi nằm trong `<details>`. Dùng chung template `ui/templates/changes.html` (flag, phiên bản app, segment). Dòng cũ trong DB giữ nguyên định dạng, dòng không đọc được thì hiện nguyên văn.

Danh sách mà hành động duy nhất của một dòng là mở đúng thứ link tên đã mở thì **không có cột Actions** (B46): flags, quizzes, rewards, test cards, transactions, subscriptions.

**Menu** (B44): sidebar trái cố định, năm nhóm, khai một chỗ ở `internal/admin/ui/menu/menu.go`; URL không đổi. Trang mới = một thư mục `pages/<nhóm>/<trang>/` + một dòng menu + một dòng ở `admin.go`; test `tests/structure_test.go` báo lỗi khi thư mục và menu lệch nhau hoặc một trang import trang khác (B45):

| Nhóm | Trang |
|---|---|
| Monitor (chỉ backend) | Overview, Traffic, Log, Push |
| Users | Users, Devices |
| CRM | Events, Journeys, Segments (chiến dịch B41–B43 vào đây) |
| Features | Feature flags, App versions, Quizzes, Chatbot, Rewards |
| Money | Credit, Transactions, Subscriptions, Test cards |

Header một hàng mảnh (tên, nhãn env, Log out) với dải màu env. Ba trang Credit / Transactions / Subscriptions có tab sang cùng tài khoản khi đã chọn một user (URL chỉ mang id).

**Hộp thoại** (B44, `ui/static/admin.js`): mở và sửa một mục ngay trên danh sách, không rời trang. Một cơ chế chung, không có code riêng cho trang nào:

- `data-dialog` trên link / form: trang đích (URL vẫn như cũ) được `fetch`, phần `data-dialog-content` hiện trong `<dialog>`; lỗi và thông báo (`data-dialog-also`) hiện phía trên.
- Trong hộp thoại mọi form gửi bằng `fetch`: lỗi nhập, bước xem lại và kết quả đều ở trong hộp. POST được server trả redirect = đã đổi xong: đóng hộp, đọc lại trang bên dưới tại chỗ (giữ vị trí cuộn, bộ lọc), giữ thông báo (`data-flash`) trên màn hình.
- Hết phiên → chuyển hẳn sang trang đăng nhập; lỗi mạng / 5xx → báo trong hộp, không mất gì; khóa nút khi đang gửi; Esc và nút × đóng; bấm ra ngoài không đóng hộp đã gõ dở.
- **Không có script thì mọi link và form chạy như trang thường** (server không đổi route). CSP không nới: script là file của chính dashboard. CSP của **trang bên dưới** quyết định ảnh trong hộp, nên trang danh sách phải cho phép nguồn ảnh của mục nó mở.
- Mở hộp thoại **không đưa con trỏ vào ô nhập** (B46): focus nằm ở chính hộp (không viền), Esc / Tab / trình đọc màn hình dùng từ đó; chỉ form bị từ chối mới focus ô sai đầu tiên; đóng hộp trả focus về chỗ đã mở. Trang đăng nhập vẫn autofocus.
- Không đặt hộp thoại trên trang tự tải lại (Overview).
- Vẫn là trang: trình soạn nhóm (Count / Add / Remove / Review and save), sơ đồ Journeys, thử câu Chatbot, tìm tài khoản bằng email.

| Path | Nội dung |
|---|---|
| `/admin` | **Tổng quan**: env, version (commit), thời điểm khởi động / uptime, DB (kích thước file, `/health/ready`), catalog (số Pokémon, lần sync cuối), ảnh (cached / pending / missing), bảng job nền (jobstatus), số thiết bị hoạt động 24 giờ / 7 ngày, push 24 giờ (sent / failed). (B23) Mục **App versions**: phiên bản tối thiểu / mới nhất / link cập nhật của từng nền tảng (sửa ở `/admin/app`, B24). (B21) Mục **Machine**: bộ nhớ máy (`/proc/meminfo`, cảnh báo khi available < 15 %), đĩa chứa DB (`statfs`, cảnh báo < 15 %, nghiêm trọng < 5 %), bản backup gần nhất (đọc `BACKUP_STATUS_FILE`; cảnh báo > 26 giờ, lỗi > 50 giờ hoặc file thiếu / hỏng / integrity khác `ok`), process (RSS, heap, Go `Sys`, goroutine, GC); không đọc được → "unknown". Tự làm mới mỗi 30 giây (`<meta http-equiv="refresh">`) |
| `/admin/devices` | **Thiết bị** (heartbeat client): đếm theo nền tảng × flavor × phiên bản trong 24 giờ / 7 ngày / 30 ngày; bảng các bản cài (lọc `platform`, `flavor`; sắp theo `last_seen_at`): model, OS, phiên bản, ngôn ngữ, push bật / tắt, đã đăng nhập (chỉ hiện có / không, không hiện email), lần đầu / gần nhất; (B23) bản cài có phiên bản thấp hơn mức tối thiểu mang nhãn "below min" |
| `/admin/users` | **Users** (B22, tab riêng để Tổng quan không quá dài): tổng user, user mới 24 giờ / 7 ngày / 30 ngày, phiên còn hạn và user đang đăng nhập (`sessions.expires_at`), tổng favourite, user có ≥ 1 favourite, trung bình mỗi user; top 10 Pokémon được thích (id, tên, số user); biểu đồ 30 ngày (ngày UTC) user mới (`users.created_at`) và bản cài mới (`client_installations.first_seen_at`). Không hiện tên / email. Không có lịch sử thiết bị hoạt động theo ngày (chỉ lưu `last_seen_at`), không thêm bảng / migration |
| `/admin/push` | **Push**: mỗi topic trong `PUSH_TOPICS` (interval, mốc kế tiếp, kết quả mốc gần nhất); bảng `push_sends` gần nhất (topic, mốc, Pokémon, trạng thái, `message_id`), lọc theo topic / trạng thái; đếm sent / failed 7 ngày |
| `/admin/traffic` | **Traffic** (B20): request 24 giờ gần nhất (giờ UTC hiện tại + 23 giờ trước), đếm trong RAM bởi `internal/platform/monitor/traffic` (middleware), gom theo **mẫu route** của `ServeMux` (không theo path thô; không khớp route → `(unmatched)`), bỏ `/admin*`, tính cả `/health/*`: tổng 24 giờ / 60 phút, tỉ lệ 4xx / 5xx, p95; biểu đồ cột theo giờ (CSS); bảng theo route (4xx, 5xx, % lỗi = 5xx / request, p50, p95 = cận trên của bucket histogram 5–5000 ms) |
| `/admin/app` | **App** (B24, sửa dữ liệu): mỗi nền tảng hiện giá trị đang dùng, form sửa min / latest / update URL (`MAJOR.MINOR.PATCH`, min ≤ latest, URL `https://` ≤ 512 ký tự) và cảnh báo số thiết bị hoạt động 30 ngày thấp hơn mức tối thiểu. Lưu hai bước: `POST /admin/app` hiện tóm tắt (diff cũ → mới, số thiết bị sẽ bị chặn), `POST /admin/app/apply` mới ghi. Cả hai cần token CSRF của phiên (HMAC, so hằng thời gian) cộng kiểm `Origin` / `Sec-Fetch-Site` sẵn có → 403. Dưới form: 10 thay đổi gần nhất |
| `/admin/features` | **Features** (B25): mọi cờ khai báo trong code (bật chung, Android / iOS + phiên bản tối thiểu, tỉ lệ mở, số user bật riêng); cờ bật mà chưa ai thấy (0% và không có user riêng, hoặc tắt cả hai nền tảng) thì cảnh báo; `?key=` để sửa một cờ, thêm user bằng email chính xác (gửi qua POST), gỡ user; 20 thay đổi gần nhất. Mọi lần ghi hai bước + CSRF, email hiện dạng che. Cờ giữ trong RAM (`flags.Service`, một process mỗi env nên không nạp lại định kỳ: sửa tay DB thì phải restart); bảng ở migration `008` |
| `/admin/credit` | **Credit** (B26): tìm tài khoản bằng email chính xác (POST), số dư + lịch sử (50 dòng mỗi trang, `?user=&before=`), cộng / trừ 1–10.000 kèm ghi chú bắt buộc; lưu hai bước + CSRF, form xác nhận mang mã dùng một lần (`admin:<nonce>`) nên gửi hai lần chỉ ghi một lần. Xem trang không tạo tài khoản credit; bảng ở migration `009` |
| `/admin/events` | **Events** (B27, chỉ đọc): số sự kiện theo tên + nguồn trong 24 giờ / 7 ngày (theo giờ xảy ra), 100 sự kiện mới nhất, lọc `?name=&source=` (chỉ nhận giá trị trong danh sách); user hiện email dạng che, ID bản cài / phiên rút còn 8 ký tự. Bảng ở migration `010` |
| `/admin/journeys` | **Journeys** (B39, §13.8): sơ đồ luồng SVG, phễu, dòng thời gian + hồ sơ một user (tìm bằng email đúng qua POST); bộ lọc ngày (giờ VN, tối đa 30), nền tảng, dữ liệu thật / giả; chỉ đọc. Riêng `ENV` `local` / `dev`: tạo / xóa dữ liệu giả (hai bước + CSRF + mã dùng một lần; qa / prod không có route). Migration `018` |
| `/admin/segments` | **Segments** (B40, §13.8): nhóm user theo điều kiện VÀ / HOẶC; tạo, sửa, nhân bản, xóa (hai bước + CSRF + mã dùng một lần), đếm ngay không cần lưu (số tài khoản thật, số nhận được push, số giả), 20 tài khoản mẫu (email đã che), lịch sử thay đổi. Migration `019` |
| `/admin/campaigns` | **Campaigns** (B41, §13.8): danh sách chiến dịch (trạng thái, số chờ / gửi / đối chứng / bị chặn / hiện / bấm), dừng khẩn cấp ở đầu trang; **Report** (B43); tạo, sửa, xem trước, gửi thử, chạy / tạm dừng / kết thúc trong hộp thoại (hai bước + CSRF + mã dùng một lần); giờ VN. Migration `020`, `021` |
| `/admin/quizzes` | **Quizzes** (B29): tạo một quiz (tên hoặc số Pokédex, 3 tên sai được gợi ý, sửa được), tạo hàng loạt tối đa 50 (ngẫu nhiên hoặc theo danh sách, luôn ở trạng thái tắt, báo Pokémon bị bỏ qua), bảng có bóng đen cạnh đáp án và 4 lựa chọn, lọc theo trạng thái (chờ duyệt / bật / tắt), 50 quiz mỗi trang (`?state=&before=`), bật / tắt nhiều quiz một lúc, tỉ lệ trả lời đúng. Không sửa được quiz. Mọi lần ghi hai bước + CSRF, form tạo mang mã dùng một lần (giữ trong RAM). CSP của trang thêm `img-src` theo origin của `PUBLIC_IMAGE_BASE_URL` |
| `/admin/chatbot` | **Chatbot** (B31, không sửa dữ liệu): thử một câu bằng đúng bộ máy của app (form POST + CSRF nên câu không nằm trong URL; không trừ credit, không lưu, không log; hiện intent, giá, bubble, gợi ý, cách hiểu; câu sau nối tiếp câu trước), số tin theo intent 24 giờ / 7 ngày (từ sự kiện `chatbot_asked`), bảng mẫu câu từ `rules.json` |
| `/admin/rewards` | **Rewards** (B32): tìm thẻ trên TCGdex (server gọi), thêm làm quà (tên, độ hiếm gợi ý sẵn, giá, số lượng; tạo ở trạng thái tắt), sửa tên / độ hiếm / giá, **cộng / bớt** kho 1..10.000 (một câu `UPDATE` có điều kiện, không xuống dưới 0, không ghi đè), bật / tắt, 50 đơn đã đổi mới nhất (email che). Mọi lần ghi hai bước + CSRF; thêm quà và đổi kho mang mã dùng một lần (RAM). CSP thêm `img-src` theo origin ảnh của server, và **chỉ** ở màn kết quả tìm / thêm quà thêm `https://assets.tcgdex.net` |
| `/admin/cards` | **Cards** (B34, thanh toán giả lập): 8 thẻ ảo với số thẻ, tên, hạn, CVV, mã OTP, số dư, kiểu kết quả; `?id=&before=` chi tiết một thẻ và lịch sử (50 dòng mỗi trang, email che, giao dịch bị từ chối hiện mà không trừ); nạp thêm 1..100.000.000đ (số dư tối đa 1 tỷ) và đặt lại số dư ban đầu bằng một dòng mới. Hai bước + CSRF, form xác nhận mang mã dùng một lần (`admin:<nonce>`). Bảng ở migration `014` |
| `/admin/transactions` | **Transactions** (B36): mọi lần thu và hoàn, mới nhất trước, 50 dòng mỗi trang (`?before=`), lọc trạng thái, lọc một tài khoản bằng email đúng (POST, URL chỉ có `?user=<id>`), link giữ bộ lọc và vị trí; `?id=` chi tiết một giao dịch; hoàn tiền hai bước (CSRF + nonce). Email che |
| `/admin/logs` | **Log**: ring buffer mới nhất trước, lọc theo mức (`INFO` / `WARN` / `ERROR`), theo `requestId`, theo chuỗi con; xem JSON đầy đủ của một dòng |

## 9. Quy ước API chung

- Prefix `/v1`. JSON `camelCase`, thời gian ISO-8601 UTC, id user là UUID string.
- Lỗi: `{ "error": { "code": "...", "message": "...", "requestId": "..." } }`. `code` là hợp đồng ổn định để client map sang text đã dịch của mình; `message` chỉ để debug (tiếng Anh), client **không** hiển thị.
- Header `X-Request-Id` ở mọi response, cũng có trong log.
- Phân trang offset / limit, `limit` mặc định 20, tối đa 100.
- `/v1/pokemon*`: `Cache-Control: public, max-age=300` + `ETag`. `/v1/me/*`, `/v1/payments/*` và `/v1/auth/*`: `no-store`.
- Tài liệu OpenAPI viết tay `openapi.yaml` trong repo backend (nguồn: api.md).

- Cổng phiên bản app (B23, `internal/feature/release/appconfig`, api.md §12): middleware chạy sau request id / log / rate limit, trước xác thực; `GET /v1/app-config`.
- (B24) Giá trị của cổng **không phải biến môi trường** mà là dữ liệu vận hành trong DB: bảng `app_config` (mỗi nền tảng một hàng; không có hàng = `0.0.0`, không có `latestVersion` / `updateUrl`) và `app_config_history` (giá trị cũ / mới, thời điểm, người sửa, request id), migration `007`. `appconfig.Service` giữ bản chụp trong RAM, nạp lúc khởi động và thay ngay sau mỗi lần lưu; mỗi env một process và chỉ nó ghi nên không nạp lại định kỳ (sửa tay DB thì phải restart).

## 10. Cấu hình (biến môi trường)

Mỗi môi trường một env file (`/etc/pokepoke/<env>.env`, deploy.md §5). Cột "dev / qa / prod" là giá trị trên VPS.

| Biến | dev / qa / prod | Bí mật | Phase |
|---|---|---|---|
| `ENV` | `dev` / `qa` / `prod` (`local` khi chạy test / máy dev) | | 1 |
| `ADDR` | `127.0.0.1:8081` / `:8082` / `:8083` | | 1 |
| `DB_PATH` | `/var/lib/pokepoke/<env>/pokepoke.db` | | 1 |
| `IMAGE_DIR` | `/srv/pokepoke/<env>/images` | | 1 |
| `PUBLIC_BASE_URL` | `https://<tên miền của env>` (deploy.md §2) | | 1 |
| `PUBLIC_IMAGE_BASE_URL` | `https://<tên miền của env>/images` | | 1 |
| `POKEAPI_BASE_URL` | `https://pokeapi.co/api/v2/` | | 1 |
| `SYNC_ENABLED` / `SERVE_IMAGES` / `TRUSTED_PROXY` | `true` / `false` / `true` | | 1 |
| `GOOGLE_CLIENT_IDS` | dev, qa: Web client ID của Firebase project `pokepoke2026`; prod: Web client ID của `pokepoke2026-prod` (phân tách bằng dấu phẩy nếu nhiều) | | 1 |
| `CORS_ALLOWED_ORIGINS` | rỗng | | 1 |
| `JWT_SIGNING_KEYS` | `kid:base64(32 byte)`, nhiều khóa ngăn cách bằng dấu phẩy, khóa đầu dùng để ký (vd. `k2026a:3q2+7w…=`). **Bắt buộc**, **mỗi môi trường một khóa** (sinh: `openssl rand -base64 32`). Mỗi khóa ≥ 32 byte sau giải mã, `kid` `[A-Za-z0-9_-]{1,32}` không trùng | ✅ | 1e |
| `ACCESS_TOKEN_TTL` | rỗng = `15m` (Go duration, 1m–60m) | | 1e |
| `CREDIT_WELCOME` | rỗng = `20` (0–1000000): credit tặng ở lần dùng đầu (§13.4) | | 3 |
| `QUIZ_DAILY_LIMIT` / `QUIZ_CREDIT` / `QUIZ_RETRY_CREDIT` | rỗng = `10` (0–1000) / `10` / `5` (0–1000000) (§13.4) | | 3 |
| `FCM_PROJECT_ID` | dev, qa: `pokepoke2026`; prod: `pokepoke2026-prod` (bắt buộc khi `PUSH_TOPICS` khác rỗng) | | 1b |
| `FCM_CREDENTIALS_FILE` | rỗng = `$CREDENTIALS_DIRECTORY/fcm.json` (systemd `LoadCredential`, deploy.md §6a); local / test: đường dẫn file JSON | (file là bí mật) | 1b |
| `ADMIN_USERNAME` | `admin` (mặc định khi rỗng) | | 1c |
| `ADMIN_PASSWORD_HASH` | bcrypt (`$2a$…` / `$2b$…`), **mỗi môi trường một mật khẩu**; đặt trong dấu nháy đơn trong env file (hash có ký tự `$`). Rỗng = tắt dashboard | ✅ | 1c |
| `BACKUP_STATUS_FILE` | prod: `/var/lib/pokepoke/backup-status.json`; dev, qa: rỗng. File trạng thái do `deploy/scripts/vps/backup-prod.sh` ghi, dashboard đọc; rỗng = "not configured" | | 1c |
| `PUSH_TOPICS` | `topic=interval`, ngăn cách bằng dấu phẩy. dev: `random-pokemon-dev=12h` (thử: `=5m`); qa: `random-pokemon-qa=12h,random-pokemon-stg=12h`; prod: `random-pokemon-prod=12h`. Rỗng = tắt push | | 1b |
| `DATA_KEY` | 32 byte base64 (mã hóa secret TOTP), **mỗi môi trường một key** | ✅ | 2 |
| `OTP_KEY` | 32 byte base64 (HMAC OTP), mỗi môi trường một key | ✅ | 2 |
| `MAIL_PROVIDER` | `log` / `smtp` | | 2 |
| `SMTP_HOST` / `SMTP_PORT` / `SMTP_USER` | `smtp.gmail.com` / `587` / `<gmail>` | | 2 |
| `SMTP_PASSWORD` | App Password 16 ký tự của Gmail | ✅ | 2 |
| `MAIL_FROM` | `PokePoke <your.name@gmail.com>` (phải trùng tài khoản Gmail) | | 2 |

- Biến nào thiếu / sai định dạng → backend thoát ngay lúc khởi động với thông báo rõ (không chạy với cấu hình nửa vời). Biến Phase 2 chỉ bắt buộc khi tính năng Phase 2 được bật.
- Local: `.env` (gitignore) + `.env.example`. VPS: `/etc/pokepoke/<env>.env` quyền `600`, owner `root` (systemd đọc bằng root trước khi hạ quyền). Mẫu không có bí mật: `deploy/config/env/<env>.env.example` (commit).
- `PUSH_TOPICS`: interval dạng Go duration (`5m`, `6h`), ≥ 1 phút và **chia hết 24 tiếng** (để mốc luôn bắt đầu từ 00:00 UTC mỗi ngày); topic theo luật tên topic của FCM (`[a-zA-Z0-9-_.~%]+`), không trùng nhau. Sai → thoát lúc khởi động.
- Phase 1e: `JWT_SIGNING_KEYS` là bí mật **trong env file** (lưu thêm một bản trong password manager). Lộ khóa → ai cũng ký được access token: thay khóa mới (bỏ khóa cũ ngay) và restart. Mất khóa → đặt khóa mới: access token đang có chết (client tự refresh), refresh token vẫn dùng được nên không ai bị đăng xuất.
- Phase 1 **không có biến bí mật nào** (Web client ID không phải bí mật). Phase 1b: key JSON của service account FCM là bí mật, nhưng **không** nằm trong env file (systemd nạp riêng, deploy.md §6a). Phase 2: **mất `DATA_KEY` thì mọi user bật 2FA không đăng nhập được** → backup key riêng, an toàn (password manager), không để chung chỗ với backup DB.

## 11. Testing

| Loại | Cách | Phạm vi |
|---|---|---|
| Unit | `testing`, table-driven | Mapper PokeAPI, chuẩn hóa / chấm điểm search, token (JWT, refresh, xoay vòng), Google login (nhánh §7.3), reauth Google với `Clock` giả; (P2) validate email / mật khẩu, OTP, TOTP, recovery code |
| PokeAPI client | `httptest.Server` trả JSON mẫu thật | Retry, timeout, 404 |
| Store | SQLite file tạm (`t.TempDir()`), chạy migration thật | Mọi query sqlc, cascade |
| HTTP | `httptest` + server dựng đủ với fake Google verifier (P2: fake mailer) | Mọi endpoint của phase hiện tại trong api.md: thành công, validate, 401 / 403 / 404 / 429 |
| Token (1e) | `Clock` giả, SQLite tạm, `httptest` | JWT hợp lệ → vào được; hết hạn → `401 token_expired` (lệch ≤ 30 s vẫn nhận); sai chữ ký / `alg=none` / `alg` khác HS256 / sai `iss` / sai `aud` / `kid` lạ / chuỗi không phải JWT / refresh token dùng làm Bearer → `401 unauthorized`; khóa cũ còn trong danh sách vẫn kiểm được, khóa đã bỏ → 401; login trả đủ 4 field; refresh xoay vòng (token mới khác, `expires_at` + 60 ngày, `last_used_at` cập nhật); token cũ trong 60 s → vẫn cấp, ngoài 60 s → 401 + session bị xóa (token mới nhất cũng chết); refresh token hết hạn / sau logout / sau xóa phiên → 401; logout token lạ → 204; `GET /v1/me/sessions` đánh dấu `current` theo `sid`; xóa user → access token còn hạn gọi `/v1/me`, favourite → 401 (không 500); heartbeat với JWT hết hạn vẫn 204 không gắn user; validate `JWT_SIGNING_KEYS` / `ACCESS_TOKEN_TTL` sai → thoát; log không chứa token / khóa |
| Phiên bản app (B23) | `httptest`, table-driven | So sánh phiên bản (hậu tố, sai định dạng); `/v1/app-config` (nền tảng đúng / thiếu / sai, mặc định, `Cache-Control`); middleware dưới / bằng / trên mức tối thiểu, thiếu / sai header, path ngoại lệ, cả hai nền tảng; (B24) mặc định khi chưa có hàng, lưu + lịch sử, bảng validate, cache đổi ngay sau khi lưu, `426` không cần restart, migration chạy được với binary cũ; tab App: render, CSRF thiếu / sai → 403, bước xác nhận hiện số thiết bị, áp dụng, lỗi validate, chưa đăng nhập → 303; dashboard hiện mức cấu hình + đánh dấu bản cài cũ |
| Push (1b) | Fake `Sender`, `Clock` giả, SQLite tạm | Tính mốc (12h, 5m, qua nửa đêm UTC); restart trước / sau hạn `min(interval/2, 15m)`; không gửi trùng khi đã có hàng `pending` / `sent`; không lặp 50 Pokémon gần nhất; bỏ item ẩn; catalog rỗng; payload đúng api.md §10.3 (`ttl` = interval); 4xx không retry, 5xx retry; validate `PUSH_TOPICS` |
| Heartbeat (1c) | `httptest` + SQLite tạm, `Clock` giả | Hợp lệ → 204 + upsert (giữ `first_seen_at`, cập nhật phần còn lại); từng field sai / thiếu / quá dài → 400 `invalid_body` + `fields`; Bearer hợp lệ gắn `user_id`, sai / hết hạn vẫn 204 không gắn; xóa user → `user_id` NULL; dọn > 90 ngày |
| Dashboard (1c) | `httptest`, `Clock` giả | Hash rỗng → `/admin*` 404; chưa đăng nhập → 303; sai username / mật khẩu → cùng lỗi; đúng → cookie đủ cờ; hết 12 giờ → 303; logout xóa phiên; quá 5 lần / phút → 429; `Origin` lạ → 403; header bảo mật có mặt; mỗi trang render với dữ liệu mẫu; ring buffer giữ đúng N dòng mới nhất + lọc; log không chứa mật khẩu |
| Smoke | `deploy/scripts/release/smoke.sh <base-url>` chạy **sau mỗi lần deploy** lên VPS | Health, list, detail, search, ảnh, `/v1/me` không token → 401; (1e) `POST /v1/auth/refresh` token rác → 401; (1c) `/admin` → 303 hoặc 404 (không bao giờ 200 khi chưa đăng nhập) |

- Local **chỉ** chạy test (`go test`), không cần mạng / Google / PokeAPI thật. Tích hợp thật (Google, PokeAPI, app Android) kiểm trên môi trường **dev** của VPS.

- Coverage tối thiểu 80% (`go test -cover`), không tính `cmd/`.
- Google verifier là interface (`VerifyIDToken(ctx, token) (Claims, error)`), test dùng fake. Không gọi Google / PokeAPI / email thật trong test.
- Chạy `go test -race ./...`.

## 12. Tài nguyên

VPS: 1 vCPU, 1 GB RAM (954 MiB dùng được), 20 GB disk, swap 1 GB.

| Process | RAM |
|---|---|
| OS + sshd + fail2ban (đo thực tế khi VPS rảnh) | ~280 MB (gồm cache) |
| pokepoke-backend × 3 (dev / qa / prod) | 3 × ~20–60 MB (cache SQLite `cache_size=-16000` ≈ 16 MB mỗi instance); `MemoryMax=200M` mỗi instance |
| Caddy | ~30 MB |
| (P2) Litestream | ~20 MB |

| Disk | |
|---|---|
| Hệ điều hành + gói | ~3 GB |
| Ảnh: 3 môi trường × (~200–400 MB artwork + ~50 MB thumbnail) | ~1–1.5 GB |
| DB, log (journald giới hạn 200 MB), release cũ | < 1 GB |

- Lần đầu bật một môi trường, job sync tải ~1.300 detail + ảnh → CPU / RAM cao trong vài chục phút. **Bật lần lượt** từng môi trường (dev trước, xong mới qa, rồi prod), không cả ba cùng lúc.
- Build bằng `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build` ở máy / CI, **không build trên VPS**.

## 13. Phase 3: quiz, credit, chatbot, kho quà, thanh toán, CRM

Ý tưởng và lý do: [ideas-261225/](ideas-261225/ideas-overview.md). Hợp đồng với client: api.md §13–§22. Khi mâu thuẫn: api.md > mục này > các file idea.

### 13.1. Đợt và cách chạy song song

| Đợt | Nội dung | Backend | Android | iOS |
|---|---|---|---|---|
| 0 | Cờ tính năng, sổ credit, sự kiện | B25–B27 | T36a–T38, T40 (T39: thử CMP) | I22–I26 |
| 1 | Tab Explore, quiz | B28, B29 | T40a, T41, T42 | I26a, I27 |
| 2 | Chatbot | B30, B31 | T43–T45 | I28 |
| 3 | Kho quà; 3b: bộ sưu tập | B32, B33 | T46–T48 | I29, I30 |
| 4 | Thanh toán, gói, quyền lợi | B34–B38 | T49–T54 | I31–I34 |
| 5 | CRM mini | B39–B43 | T55–T57 | I35 |

- **Ba luồng cùng lúc: backend, Android, iOS.** Trong một repo vẫn làm từng task một. Hợp đồng đã đủ cả 6 đợt nên Android không chờ backend: làm với mock (JSON của api.md), rồi có một task "ghép" ở cuối mỗi đợt.
- Android có thể chạy trước backend nhiều nhất một đợt, để hợp đồng sai thì phát hiện sớm.
- iOS đi sau backend từng task: mỗi task bắt đầu khi API của nó đã có trên dev, nên không cần mock hay bước ghép, và không chờ Android. Thứ tự task backend vì vậy quyết định nhịp của iOS.
- Trang CMP / Flutter ở repo `pokepoke-crossplatform` (`docs/tasks.md`, `docs/host-api.md` của repo đó). Chỉ đợt 3 phụ thuộc repo này.
- Mọi tính năng merge lên `main` khi cờ còn tắt; bật bằng `/admin/features`. Vì vậy phát hành được giữa chừng một đợt.

### 13.2. Package và migration

| Package (`internal/feature/<nhóm>/`) | Đợt | Bảng (migration lấy **số kế tiếp lúc làm**, hiện bắt đầu từ 008) |
|---|---|---|
| `flags` | 0 | `feature_flags`, `feature_flag_users`, `feature_flag_history` |
| `credit` | 0 | `credit_accounts` (`CHECK (balance >= 0)`), `credit_entries` (`amount <> 0`, duy nhất (user, `idempotency_key`)) |
| `events` | 0 | `events`: id, user có thể NULL, bản cài, phiên, seq, tên, nguồn, thuộc tính JSON, giờ xảy ra, giờ nhận; index (tên, giờ), (nguồn, giờ), (giờ), (user, giờ), (phiên, bản cài); `auth` ghi sự kiện qua interface `auth.ActivityLog` (nối ở `cmd/server`, `events` import `auth` nên chiều ngược lại sẽ vòng) |
| `quiz` | 1 | `quizzes` (Pokémon, tên file bóng đen duy nhất, bật/tắt), `quiz_options` (thêm theo thứ tự trộn ngẫu nhiên, đúng một đáp án), `quiz_answers` (duy nhất (user, quiz): lựa chọn đã thử, số lượt được cấp, kết quả, credit, ngày VN của lần đầu). Hàm cho người vận hành (`/admin/quizzes`): `Create`, `CreateBulk`, `Catalog` / `Suggest`, `SetEnabled`, `Get`, `Quizzes`. Job `quiz silhouettes` (lúc khởi động, rồi 10 phút) vẽ lại file thiếu; thiếu cả ảnh gốc thì đặt `image_status` về `pending` để tải lại. Lượt thử lại lấy qua `quiz.Entitlements` (`payment.Service`; đọc bằng `QuizRetriesTx` trong transaction của lần trả lời đầu) |
| `chatbot` | 2 | `chatbot_replies` (duy nhất (user, `message_id`): response JSON, giữ 24 giờ; mọi câu đã trả lời, kể cả miễn phí, trừ `insufficient_credit`; không có câu hỏi). `chatbot.Service` (B31): tính câu trả lời ngoài transaction, rồi một transaction: xem đã trả lời chưa → credit → lưu → `chatbot_asked` / `credit_depleted`. Bộ máy mẫu câu (B30): `chatbot.Engine` chỉ đọc (`Answer`, `Intro`, `Rules`), giữ chỉ mục Pokémon trong RAM và kiểm dữ liệu đổi 30 giây một lần khi có request; rule sai cấu trúc thì server không khởi động |
| `rewards` | 3 | Migration `013` (B32 tạo cả bốn bảng): `rewards` (`CHECK (stock >= 0)`, mã thẻ TCGdex duy nhất, địa chỉ ảnh ở TCGdex, tên file ảnh, bật/tắt; không bao giờ xóa), `cart_items`, `reward_orders` (duy nhất (user, `checkout_id`), giữ `total` và số dư sau khi đổi), `reward_order_items` (duy nhất (user, quà)). Package con `rewards/tcgdex`: client TCGdex, chỉ `https` tới `api.tcgdex.net` và `assets.tcgdex.net`, chuyển hướng sang host khác bị từ chối, JSON ≤ 1 MiB, ảnh `high.png` ≤ 4 MiB và phải giải mã được, mỗi lần thử 8 s, tối đa 3 lần (lỗi mạng, 429, 5xx). Giảm giá qua `rewards.Entitlements` (`payment.Service`). `rewards.Service` (B33) lo cả giỏ, checkout, bộ sưu tập; checkout là một transaction: mở tài khoản credit → đơn của `checkoutId` đã có thì trả lại → đọc giảm giá của gói trong `tx` → kiểm từng món → trừ kho có điều kiện → đơn → credit (`order:<id>`) → bỏ khỏi giỏ → `reward_redeemed` |
| `payment` | 4 | Migration `014` (B34): `virtual_cards` (`CHECK (balance >= 0)`, số thẻ phải bắt đầu 9999), `virtual_card_entries` (không sửa dòng; duy nhất `idempotency_key`; mỗi đơn `order_ref` thu thành công một lần và hoàn một lần; `user_id` xóa user thì NULL). Migration `015` (B35): `payments` (duy nhất (user, `request_id`), SHA-256 của mã trang, `failures`, dữ liệu của lần thu chậm; `ON DELETE CASCADE`), `payment_transactions` (một dòng mỗi lần thu, kể cả thất bại; `seq` làm cursor; duy nhất (`order_ref`, `kind`) khi thành công; `user_id` thành NULL khi xóa user). `payment.Gateway` (`Verify`, `Charge`, `Refund`), bản giả lập `payment.Fake`; `payment.Service` (vòng đời thanh toán, `RunOnce` của job), `payment.Handler` (API), `payment.Page` (trang `/pay`). B36: `payment.Service.History` (`GET /v1/payments/transactions`), `Transactions`, `Transaction`, `Refund`; không thêm migration |
| (gói: trong `payment`, không tách package) | 4 | Migration `016` (B37): `subscriptions` (mỗi user một dòng), `subscription_periods` (duy nhất (gói, số kỳ) và `order_ref`: chặn thu trùng), `test_accounts`; `ON DELETE CASCADE`. `payment.Service`: mua / hủy / nối lại / đổi gói, `RenewSubscriptions` (job), `CurrentPlan(ctx, userID)` và `PlanEntitlements` cho B38; `periodEdge` là hàm tính kỳ duy nhất |
| `appearance` | 4 | Migration `017` (B38): `user_appearance` (mỗi user một dòng, `ON DELETE CASCADE`). Danh sách id và gói mở khóa: `appearance/catalog.go` (có test đếm khớp bảng quyền lợi `GET /v1/payments/products`). `effective` tính lúc đọc từ gói hiện tại. Quyền lợi: `quiz`, `rewards`, `appearance` khai interface riêng, `*payment.Service` cài đặt (`entitlements.go`); quyết định trong transaction dùng bản `...Tx` |
| `segment`, `campaign` | 5 | `segments` (B40); `campaigns`, `campaign_entries` (duy nhất (chiến dịch, user, lần kích hoạt)), `campaign_messages` (duy nhất (entry, kênh)), `message_preferences`, `crm_state` (B41, migration `020`); `device_tokens`, `campaign_push_deliveries` và cột push của `campaign_messages` (B42, migration `021`) |

Gói, gói nạp, quyền lợi, danh sách khung / giao diện / icon là **hằng số trong Go**, không phải bảng: ít thay đổi, có test, đổi giá áp dụng từ kỳ sau.

### 13.3. Luật chung

- **Transaction dùng chung.** Hàm nghiệp vụ được đợt sau gộp lại nhận `*sql.Tx` có sẵn: `credit.Apply(ctx, tx, ...)`, `events.Record(ctx, tx, ...)`. Service mở transaction, truyền xuống, commit một lần. Quiz, chatbot, đổi quà, nạp tiền đều là: thao tác + credit + sự kiện trong một transaction.
- **Bẫy:** pool ghi có đúng **một** kết nối. Trong transaction mà gọi `d.WriteQ` hoặc mở transaction ghi thứ hai là **tự khóa vĩnh viễn**. Trong `tx` chỉ dùng query gắn với `tx`; đọc dữ liệu vừa ghi cũng qua `tx`. Không gọi mạng khi đang giữ transaction.
- **Chống trùng** luôn dựa vào ràng buộc duy nhất trong DB, không dựa vào kiểm trước khi ghi. Mã của credit: `welcome`, `quiz:<quiz>`, `chatbot:<messageId>` (cùng mã gửi lại sau khi câu đã lưu hết hạn: `chatbot:<messageId>:<millis>`), `order:<id>`, `payment:<id>`, `refund:<id>`, `admin:<nonce form>`.
- **Thiếu credit** không ghi gì và không để lại dòng nào trong sổ.
- **Xóa user:** mọi bảng của user `ON DELETE CASCADE`, trừ `payment_transactions` và `virtual_card_entries`: `user_id` thành NULL, để số dư thẻ ảo vẫn bằng tổng các dòng.
- **Ảnh** bóng đen ở `IMAGE_DIR/quiz/`, thẻ bài ở `IMAGE_DIR/cards/`, tên file ngẫu nhiên. Caddy phục vụ sẵn `/images/*`, không đổi cấu hình; cập nhật danh sách đường dẫn cho phép của `images.Register` (chạy local). Backup DB không gồm ảnh: job lúc khởi động tạo lại file còn thiếu từ DB.
- **Giờ Việt Nam** dùng `time.FixedZone("ICT", 7*3600)`, không dùng `time.LoadLocation` (binary không kèm tzdata).
- **Log** không chứa thuộc tính sự kiện, câu chatbot, số thẻ, CVV, OTP, mã `/pay/`, email. Câu chatbot không khớp mẫu **không** được lưu (khác bước 6 trong `chat-rules.json`): chỉ đếm theo `intent`.
- **Trang `/admin`** theo B18 / B24 / B44: tiếng Anh, có mô tả từng cột (`help.go`), sửa dữ liệu qua hai bước + CSRF, nằm trong một nhóm menu và dùng hộp thoại chung (§8b); không có script vẫn chạy. Trang mới được hiện tên và email **đã che** (`a***@example.com`); tìm user bằng email chính xác qua POST, không đưa email vào URL.

### 13.4. Cấu hình thêm

| Biến | Mặc định | Đợt |
|---|---|---|
| `CREDIT_WELCOME` | `20` | 0 |
| `QUIZ_DAILY_LIMIT` / `QUIZ_CREDIT` / `QUIZ_RETRY_CREDIT` | `10` / `10` / `5` | 1 |
| `CHATBOT_CREDIT_COST` | `1` | 2 |

Đều có mặc định, không biến nào là bí mật: **không phải sửa gì trên VPS**. `checkoutUrl` dựng từ `PUBLIC_BASE_URL` có sẵn.

### 13.5. Job nền

| Job | Chu kỳ | Đợt |
|---|---|---|
| Quiz: vẽ lại bóng đen thiếu file | 10 phút (và lúc khởi động) | 1 |
| Kho quà: tải lại ảnh thẻ thiếu file (`reward images`) | 10 phút (và lúc khởi động) | 3 |
| Dọn sự kiện > 90 ngày, `chatbot_replies` > 24 giờ | Gộp vào job dọn hằng ngày | 0, 2 |
| Thanh toán (`payments`): hoàn tất thẻ chậm, hết hạn sau 15 phút | 5 giây | 4 |
| Gia hạn gói | 10 giây | 4 |
| CRM: tìm người đủ điều kiện, gửi tin | 30 giây | 5 |

Trạng thái nằm trong DB nên restart giữa chừng thì chạy tiếp, không lặp. Mọi job báo vào `jobstatus`.

### 13.6. Trang thanh toán `/pay/{mã}`

- `html/template` + CSS nhúng, responsive, tiếng Việt / Anh theo `Accept-Language`. DB chỉ lưu SHA-256 của mã.
- Các bước: nhập thẻ → (OTP) → đang xử lý (`meta refresh` 3 giây) → kết quả kèm lời nhắc đóng trang. Trang không chứa deeplink hay thông tin nào về app (api.md §19.2).
- Luôn hiện "Mô phỏng, không nhập thẻ thật". Ô số thẻ có `pattern` bắt đầu bằng 9999 để trình duyệt chặn trước khi gửi; server kiểm lại và từ chối mà không log.
- Header như `/admin`, thêm `Referrer-Policy: no-referrer`. CSRF gắn với mã. Thử sai quá 10 lần → `canceled`.
- Mã của trang = HMAC-SHA256(khóa suy từ khóa JWT đầu tiên, id thanh toán): gửi lại cùng `requestId` ra cùng link mà DB vẫn chỉ có hash. Đổi khóa thì lần gửi lại `requestId` cấp link mới.
- Trang: CSP `default-src 'none'` + hash của CSS nhúng, `form-action 'self'`, `frame-ancestors 'none'`; `X-Robots-Tag: noindex`; `no-store`. CSRF = HMAC(mã, "pay-csrf") cộng kiểm `Sec-Fetch-Site` / `Origin`. Gửi form tối đa 30 lần / phút / IP (thêm vào giới hạn chung 120). Mọi POST trả `303 Location: ?` (không nhắc lại mã). Không ô nào được điền lại thứ người dùng đã gõ.
- Chọn thẻ thử (B56, `testcards.go`): hộp thoại dùng thuộc tính `popover` của HTML nên vẫn không có JavaScript; bấm một thẻ mở `?card=<id>`, server vẽ lại form đã điền. `cmd/server` chỉ đưa danh sách thẻ cho trang khi `ENV` khác `prod`; không có danh sách thì `?card=` bị bỏ qua.
- Log: `httpx.LogPath` đổi mọi thứ sau `/pay/` thành `***`; Caddy lọc `uri`, `Location`, `Referer` trong log truy cập và `handle_errors` để không ghi log lỗi (kèm URI) vào journald.
- Thu tiền, đổi trạng thái, `payment_transactions`, credit, sự kiện: một transaction, đọc lại thanh toán trong đó. `failures` đánh số lần thử (`payment:<id>:<failures+1>`) và form cũ mang số cũ bị bỏ qua. Job `payments` 5 giây: đóng `pending` quá hạn, gọi lại `Charge` cho `processing` tới `ReadyAt`.
- Cổng thanh toán giả đứng sau interface `Gateway` (`internal/feature/money/payment`):
  - `Verify` (kiểm thông tin thẻ, chỉ đọc, gọi ngoài transaction) trả `Card{ID, Last4}`; nơi gọi chỉ giữ hai giá trị này.
  - `Charge(tx, ...)`, `Refund(tx, order)` chạy trọn trong transaction của nơi gọi. Bị từ chối là kết quả, không phải lỗi: commit thì dòng lịch sử mới được giữ.
  - `Order` (`payment:<id>`, mỗi kỳ gói một mã) thu tối đa một lần; `Key` là một lần thử (`payment:<id>:<lần>`), gửi lại trả kết quả cũ.
  - Thẻ OTP / chậm trả `otp_required` / `processing`, không ghi gì; gọi lại kèm mã / sau `ReadyAt` (giữ `SubmittedAt`). `Renewal: true` (B37) không hỏi OTP, không chậm.
- 8 thẻ ảo tạo bằng migration, đúng bảng trong [idea-payments.md](ideas-261225/idea-payments.md); CVV và ngày hết hạn là dữ liệu giả, được commit.

### 13.7. Gói

- Kỳ tháng tính theo **ngày neo**: 31/01 → 28/02 → 31/03. Kỳ thứ n = ngày neo + n tháng, không cộng dồn từ kỳ trước.
- Gia hạn lỗi → `past_due`; cuối thời gian chờ (3 ngày) thử lại một lần, vẫn lỗi thì `expired`.
- Server nghỉ lâu: mỗi lượt job chỉ thu **một** kỳ cho mỗi gói; kỳ đã trôi qua hẳn thì không thu bù, neo lại từ lúc thu.
- Hoàn tiền nạp: trừ lại credit, số dư không đủ thì không cho hoàn. Hoàn tiền kỳ đang chạy của gói: gói hết hạn ngay; kỳ cũ: chỉ trả tiền.
- Mỗi kỳ là một `order` của cổng (`payment:<id>` cho kỳ đầu, `subscription:<id>:<số kỳ>` cho kỳ sau; số kỳ chỉ tăng). Thu, đổi gói, ghi kỳ, dòng lịch sử, sự kiện trong một transaction, đọc lại gói trong đó; mua gói được quyết định lúc thu.
- Job `subscriptions` 10 giây: tối đa 100 gói đến hạn (`due_at`) mỗi lượt, mỗi gói một transaction; gói lỗi được hoãn 1 phút để không chặn gói khác.
- Hoàn tiền (B36, `payment.Service.Refund`): một transaction gồm thu lại thứ đã bán, `Gateway.Refund(tx, order_ref)` và dòng `refund` số âm; mỗi đơn hoàn tối đa một lần, luôn hoàn toàn bộ. Tài khoản đã xóa: không hoàn (không còn gì để thu lại).

### 13.8. CRM

- Nhóm user và phễu tính từ `events`; khoảng xem tối đa 30 ngày; kết quả giữ trong RAM 5 phút.
- **Nhóm user** (`internal/feature/crm/segment`, B40): là **luật**, không phải danh sách; ai thuộc nhóm tính lại mỗi lần hỏi.
  - Lưu JSON `{"version":1,"root":{...}}`: nhóm `match` = `all` (VÀ) / `any` (HOẶC) + `items`; tối đa 3 tầng nhóm, 8 nhóm, 20 điều kiện, nhóm rỗng bị từ chối. Kiểm khi lưu **và khi đọc**; phiên bản / loại / trường lạ → không chạy.
  - Điều kiện: gói (`is` / `is_not`: `none`, `monthly`, `yearly`), số credit (chưa có sổ credit thì không khớp), nền tảng / phiên bản app / ngôn ngữ (theo **bản cài dùng gần nhất**), ngày đăng ký (ngày giờ VN hoặc N ngày), đã làm bước X ≥ N lần (1–1000) trong D ngày, chưa làm X trong D ngày. D = 1–90 (sự kiện giữ 90 ngày), tính lùi D × 24 giờ. Bước = `journey.Steps()`.
  - SQL ghép từ mảnh cố định, mọi giá trị là tham số; đọc bằng pool đọc, một lần đếm một lúc, tối đa 5 giây. Index `events(user_id, name, occurred_at)`.
  - **Nhận được push** (`pushReachable`, một chỗ): tài khoản thật có bản cài Android đang bật thông báo. (B42) và đã đăng ký token (`device_tokens`). Tài khoản giả đếm riêng, không bao giờ là thành viên của `Members` / `IsMember`, không nhận push.
  - Từ phễu: "make segment" ở bước có người rớt → form điền sẵn (đã làm các bước trước, chưa làm bước đó, N ngày); không xét thứ tự / thời hạn.
- **Hành trình** (`internal/feature/crm/journey`, B39): đọc bằng pool đọc, một phân tích một lúc, tối đa 100.000 sự kiện mới nhất (quá thì trang báo; unit có `MemoryMax=200M`), tính trong Go.
  - **Ngày** là ngày giờ VN (UTC+7), tính cả hai đầu; mặc định 7 ngày, tối đa 30.
  - **Bước** = tên sự kiện; `screen_viewed` tách theo màn (`screen:home`); sự kiện thanh toán chọn thêm được theo `kind`.
  - **Lượt dùng** = cùng `sessionId` + cùng bản cài (ranh giới 30 phút do app quyết định, api.md §15.2); sự kiện server không có phiên không thuộc lượt nào. Thứ tự: giờ xảy ra, rồi `seq`.
  - **Luồng:** chỉ xét sự kiện trong khoảng ngày; mỗi lượt một đường, từ **lần đầu** gặp bước đã chọn, đi xuôi hoặc ngược; bước giống nhau liền nhau gộp làm một; 5 cột (bước chọn + 4); mỗi cột 5 nhánh nhiều nhất + "Other"; "Left the app" (Thoát app) = lượt không còn bước nào nữa (kể cả lượt đang dùng), chiều ngược là "Visit started".
  - **Phễu:** đếm người (user; sự kiện chưa có user thì tính theo bản cài, không đoán nối với user); 2–6 bước đúng thứ tự, được xen sự kiện khác, một sự kiện chỉ tính một bước; bước 1 trong khoảng ngày, bước cuối cách bước 1 không quá thời hạn (1 giờ / 1 / 7 / 30 ngày; có thể rơi sau khoảng ngày). Lọc nền tảng: người có ít nhất một sự kiện của các bước đó từ nền tảng ấy. Thời gian giữa hai bước: trung vị, tính từ lần gần nhất của bước trước.
  - **Dòng thời gian:** 200 sự kiện một trang, lọc nền tảng theo lượt; màn lặp liền nhau gộp "×n"; thời gian ở màn = đến màn kế tiếp của lượt (màn cuối không có).
  - **Tài khoản đã xóa:** sự kiện bị xóa theo (cascade) nên biến khỏi mọi số.
  - **Dữ liệu giả** (`local` / `dev`): 100 / 300 / 1.000 tài khoản, cố định theo số lượng và giờ tạo; ghi từng gói ~1.000 sự kiện một transaction; đã có thì không tạo thêm. Cột `demo` ở `users`, `events`, `client_installations`: trang Users / Devices / Events / Overview không tính; trigger chặn tạo session / identity; push tắt, không có token. **B42 và chiến dịch phải lọc `users.demo = 0`.** Backup chỉ chạy ở prod (không có dữ liệu giả); đừng restore DB dev vào qa / prod.
- Chiến dịch có nội dung vi (bắt buộc) và en (tùy chọn); chọn theo `locale` của bản cài gần nhất.
- Ngay trước khi gửi luôn kiểm lại: còn đủ điều kiện, chưa đạt đích, bật nhận tin, giới hạn tần suất (2 push / ngày, 5 / tuần), giờ yên lặng 22:00–8:00 giờ VN.
- Nhóm đối chứng 10%: `SHA-256("<campaign>:<user>") % 100 < 10`.
- Tin `service` bỏ qua giới hạn tần suất và nhóm đối chứng.
- `X-InApp-Pending` do middleware gắn từ một tập user có tin chờ trong RAM (nạp từ DB lúc khởi động, sau mỗi thay đổi và mỗi lượt job), không truy vấn DB mỗi request.
- **Chiến dịch** (`internal/feature/crm/campaign`, B41): hai loại `once` (nhóm + giờ) và `behaviour` (sự kiện A, chờ T, chưa có B); trạng thái `draft` → `running` ⇄ `paused` → `ended`. Bước A / B = `journey.Steps()` trừ `inapp_*`. Đang `paused` sửa được chữ, ảnh, link, template, hạn; không sửa được loại, nhóm, giờ, A, T, B, category. Tối đa 200 chiến dịch; không xóa (kết thúc là xong, số liệu giữ cho báo cáo).
  - **Hai bước:** ghi danh vào `campaign_entries` (`waiting`, `due_at`) rồi quyết định khi đến hạn (`sent` / `control` / `blocked` + lý do) trong một transaction ngắn mỗi entry. Mỗi lượt giới hạn: 4 × 250 thành viên, 2 × 500 sự kiện, 500 entry đến hạn mỗi chiến dịch. Con trỏ (`member_cursor`, `scanned_until`) ghi cùng transaction với entry, nên khởi động lại hay chạy chồng không tạo trùng.
  - **Sự kiện đến muộn:** quét theo `received_at` (con trỏ lùi 1 phút); `due_at` = `occurred_at` + T; hạn = `due_at` + hạn của chiến dịch, quá thì `blocked expired`. Sự kiện xảy ra trước lần Start đầu tiên bỏ qua.
  - **A lặp lại:** chờ tính lại từ lần A mới nhất (entry cũ `superseded`); mỗi user tối đa một tin chưa hiện mỗi chiến dịch (`already_waiting`).
  - **Kiểm lại ngay trước khi tạo tin:** dừng khẩn cấp, trạng thái, hạn, tài khoản (đã xóa / giả), còn trong nhóm (`IsMember`), đã đạt đích, tắt `promotions`. Nhóm không đọc được → không gửi, entry giữ `waiting`. Kiểm lại đích và `promotions` thêm một lần khi app lấy tin.
  - **Tạm dừng** giữ tin và entry; **kết thúc** hủy; **dừng khẩn cấp** hủy hẳn tin đang chờ, job không làm gì, không gửi thử được.
  - **Tài khoản test** (`test_accounts`): T ngắn đi 60 lần, không vào nhóm đối chứng. **Gửi thử:** entry + tin `test = 1`, không tính vào số, không xét trạng thái / đích / `promotions`.
  - **Biến** `{ten}`, `{so_credit}`, `{ten_qua}` (quà mới nhất trong giỏ), bắt buộc có chữ thay thế; điền lúc app lấy tin.
- **Push theo user** (B42, api.md §21.4): chiến dịch chọn in-app, push hoặc cả hai; mỗi entry một dòng `campaign_messages` mỗi kênh. Chỉ push mà không có máy → `blocked no_device` (xét trước nhóm đối chứng).
  - Job riêng `campaign push` (30 giây, tối đa 200 tin một lượt). Ngay trước mỗi lần gọi FCM xét lại: dừng khẩn cấp, hạn, trạng thái (tạm dừng thì giữ), tài khoản, đích, `promotions`, giờ yên lặng, giới hạn. Không transaction nào mở khi gọi mạng.
  - **Một ngày / một tuần** = 24 giờ / 7 × 24 giờ trượt, tính tin `promotion` đã hoặc có thể đã gửi (đúng 24 giờ trước thì không còn tính). Quá giới hạn thì **bỏ** (`frequency_limit`), không xếp hàng.
  - **Giờ yên lặng** 22:00 ≤ giờ VN < 08:00, mọi tin push; 08:00 không kịp hạn thì bỏ. Tài khoản test không bị.
  - **Nhiều nhất một lần mỗi máy:** ghi `sending` vào `campaign_push_deliveries` trước khi gọi FCM. Chỉ gửi lại khi chắc chắn chưa gửi (429, 503, không kết nối được; chờ 30 giây, gấp đôi, tối đa 30 phút, tới khi hết hạn). Kết quả không rõ (500, đứt kết nối, restart giữa chừng) → `unknown`, không gửi lại.
  - **Token hỏng** (`UNREGISTERED`, không phải token) → xóa. **Lỗi cấu hình** (4xx khác) → giữ tin và token, thử lại mỗi 5 phút, job báo lỗi ở Overview.
  - Không có `FCM_PROJECT_ID` / khóa (local, CI): chỉ ghi log (`PUSH_TOPICS` có đặt thì thiếu khóa vẫn dừng lúc khởi động).
- **Báo cáo chiến dịch** (`campaign/report.go`, `platform/db/campaign_report.go`, B43): hộp thoại **Report** ở `/admin/campaigns` (mọi chiến dịch trừ `draft`), chỉ đọc, một câu SELECT trên pool đọc.
  - Đơn vị là **người**: vào nhiều lần tính một lần, theo lần `sent` / `control` đầu tiên; chưa lần nào thì `waiting`, còn lại `blocked` theo lý do của lần mới nhất. Đủ điều kiện = gửi + đối chứng + chờ + bị chặn.
  - Giao tin (chỉ nhóm gửi), mỗi kênh: có tin → hiện trong app / FCM nhận → bấm / mở → làm đích; tin không tới theo lý do; push không rõ kết quả đếm riêng.
  - **Chuyển đổi** = sự kiện đích trong `[decided_at, decided_at + 24 giờ]` (tính cả hai đầu), cùng mốc cho hai nhóm. So **mọi người được chọn gửi** với đối chứng (intention to treat), vì đối chứng được rút trước giờ yên lặng, giới hạn và tin bị bỏ.
  - Chỉ đo người đã qua 24 giờ và còn đủ sự kiện (`decided_at` trong 90 ngày); số bị để ngoài ghi trên báo cáo. Cảnh báo khi một nhóm có dưới 100 người **được đo**. Tin dịch vụ không có đối chứng; không chọn đích thì không tính chuyển đổi.
  - Bỏ `test = 1`, tài khoản test (đang đánh dấu) và tài khoản giả.
