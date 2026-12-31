# Poke Poke Backend — Tổng quan

> Trạng thái: **Phase 1 xong** (2026-12-09); **Phase 1b (push Pokémon ngẫu nhiên)** xong (2026-12-15, D12); **Phase 1c (heartbeat + dashboard giám sát)** xong (2026-12-15, D13). **Phase 1e (access token JWT + refresh token)** xong (2026-12-22, D06). **Phase 1f** xong phần chính (còn diễn tập D21). Tiếp theo: **Phase 3 (quiz, credit, chatbot, kho quà, thanh toán giả lập, CRM mini)**, làm trước Phase 2. VPS đã dựng xong (D01, [vps-setup.md](archive/vps-setup.md)). Đây là **tài liệu gốc** của backend (chép từ `docs/backend/` của repo app `pokepoke` ngày 2026-12-08; từ nay chỉ sửa ở đây). Quyết định trong lúc làm: [decisions.md](decisions.md).

## Mục tiêu

1. **Wrap PokeAPI**, trả dữ liệu đúng hình dạng client cần:
   - List Pokémon có sẵn `imageUrl` / `thumbnailUrl` / `types` (PokeAPI chỉ trả `name` + `url`, client phải tự dựng URL ảnh).
   - Detail gộp `pokemon` + `pokemon-species` + `evolution-chain` thành **một** response (thay vì 3 request).
   - **Tìm kiếm gần đúng (fuzzy)**: PokeAPI chỉ tìm chính xác theo tên / id.
   - Cache dữ liệu và **ảnh** ở server: client không phụ thuộc PokeAPI / GitHub raw, và PokeAPI không bị gọi lặp (đúng fair-use policy).
2. **Tài khoản**: đăng nhập Google, access token JWT (15 phút) + refresh token, quản lý phiên; sau đó email + mật khẩu, OTP email, 2FA (TOTP + mã khôi phục).
3. **Favourite lưu ở server**: đồng bộ giữa các máy, không mất khi cài lại app.
4. **Học deploy** trên VPS tự quản: Linux, SSH, firewall, reverse proxy, HTTPS, systemd, CI/CD, backup, monitoring.

## Phase

| Phase | Phạm vi | Kết quả |
|---|---|---|
| **1** | Pokémon API (list, detail gộp, search, cache ảnh) · **đăng nhập Google** · session token (Bearer) · `/v1/me`, phiên đăng nhập · favourite · deploy 3 môi trường dev / qa / prod có HTTPS · backup DB prod | App Android dùng được hoàn toàn với backend: **không còn gọi PokeAPI**, đăng nhập Google thật, favourite trên server |
| **1b** | **Push notification**: cứ mỗi khoảng thời gian cấu hình theo môi trường (mặc định 12 tiếng, mốc tính từ 00:00 UTC), gửi một Pokémon ngẫu nhiên tới topic FCM của từng flavor app | App nhận push, bấm vào mở Details của Pokémon đó (chưa đăng nhập thì đăng nhập trước) |
| **1c** | **Giám sát**: client (Android, iOS) gửi heartbeat; **dashboard web** `/admin` của từng môi trường (đăng nhập một tài khoản admin, mật khẩu trong env file): sức khỏe backend + job nền, thiết bị đang hoạt động, lịch sử push, log gần nhất | Mở `https://pokepoke-<env>.duckdns.org/admin`, đăng nhập, thấy đủ 4 phần |
| **1e** | **Access token JWT + refresh token**: Bearer là JWT sống 15 phút, `POST /v1/auth/refresh` đổi refresh token (xoay vòng, sliding 60 ngày) lấy cặp mới; không giữ tương thích session token cũ (app chưa có người dùng) | App (Android / iOS) tích hợp luồng refresh; đăng nhập dùng tiếp được sau 15 phút mà không phải đăng nhập lại |
| **1f** | **Vận hành tự động**: merge `main` → dev tự deploy; bump `VERSION` trên nhánh `release` → qa → user duyệt → prod (GitHub Actions, tự rollback); secret điền sẵn trong file trên Mac, dựng VPS mới từ Ubuntu sạch bằng một lệnh | Deploy không gõ lệnh / mật khẩu; chuyển VPS khoảng 30 phút |
| **2** | Email + mật khẩu, OTP email (SMTP), quên mật khẩu, liên kết Google với tài khoản email · **2FA TOTP** + mã khôi phục · Litestream · giám sát | Đủ tính năng tài khoản theo thiết kế; vận hành tự động |
| **3** | Cờ tính năng, sổ credit, sự kiện (đợt 0) · quiz (1) · chatbot theo mẫu câu (2) · kho quà (3) · thanh toán giả lập, gói, quyền lợi (4) · CRM mini (5). Kế hoạch: [plan.md §13](plan.md#13-phase-3-quiz-credit-chatbot-kho-quà-thanh-toán-crm); ý tưởng gốc: [ideas-261225/](ideas-261225/ideas-overview.md) | Mỗi đợt bật được riêng bằng cờ trên `/admin/features` |

Ngoài phạm vi: Apple / Facebook login, OTP qua SMS, passkey, push trên iOS (cần tài khoản Apple Developer trả phí), phân quyền / nhiều tài khoản admin (Phase 1c chỉ một tài khoản).

Task chi tiết: [tasks.md](tasks.md). Mỗi endpoint trong [api.md](api.md) ghi rõ phase.

## Môi trường

Một VPS, **mỗi môi trường một instance backend riêng** (DB, ảnh, cấu hình riêng; user / favourite không lẫn nhau). Client chỉ khác base URL.

| Môi trường | Base URL | Flavor app dùng |
|---|---|---|
| dev | `https://dev.pokepoke-khang.duckdns.org/` | `dev` |
| qa | `https://qa.pokepoke-khang.duckdns.org/` | `qa`, `stg` (staging backend tạm bỏ cho nhẹ) |
| prod | `https://pokepoke-khang.duckdns.org/` | `prod` |

- Backend local chỉ chạy **unit / integration test** (`go test`, PokeAPI / Google giả). **dev trên VPS là môi trường tích hợp** (Google thật, PokeAPI thật); không chạy backend trên máy cho app gọi.
- Cùng một binary đi qua dev → qa → prod.

## Tài liệu

| File | Nội dung |
|---|---|
| [code-tour.md](code-tour.md) | **Mới đọc code thì bắt đầu ở đây**: sơ đồ kiến trúc, so sánh với Android, thứ tự đọc code, cách chạy, deploy |
| [plan.md](plan.md) | Kiến trúc, tech stack, storage (SQLite), cache / sync PokeAPI, auth, cấu hình, quy ước |
| [api.md](api.md) | Hợp đồng REST API (endpoint, JSON, mã lỗi) + ghi chú cho client |
| [ops/deploy.md](ops/deploy.md) | Tài liệu vận hành chính: VPS, bố cục 3 môi trường, Caddy, systemd, deploy, backup |
| [ops/runbook.md](ops/runbook.md) | Thao tác từng bước: dựng / chuyển VPS, restore, backup tự động ra Mac, secret (khóa JWT, mật khẩu admin), DuckDNS |
| [tasks.md](tasks.md) | Task `Bxx` (backend), `Dxx` (deploy) theo phase |
| [decisions.md](decisions.md) | Quyết định trong lúc làm |
| [archive/](archive/) | Lưu trữ lịch sử, không còn dùng: [vps-setup.md](archive/vps-setup.md) (nhật ký D01–D11), [install.md](archive/install.md), [bootstrap.md](archive/bootstrap.md), [phase1-user-steps.md](archive/phase1-user-steps.md) |

Script và cấu hình nằm ở `deploy/`: `scripts/` (chia theo mục đích, từng script làm gì: [`deploy/scripts/README.md`](../deploy/scripts/README.md)), `config/` (systemd, Caddy, env mẫu, launchd), `test/run.sh` (`make deploy-check`).

## Tóm tắt lựa chọn

| Hạng mục | Chọn | Lý do ngắn |
|---|---|---|
| Ngôn ngữ | **Go** (stdlib `net/http`) | Một file binary, RAM ~20–40 MB, không cần runtime, deploy = copy file + systemd. So sánh với Node.js: [plan.md §2.1](plan.md#21-go-hay-nodejs) |
| Storage | **SQLite** (WAL), driver thuần Go `modernc.org/sqlite` | Không phải chạy DB server, một file, test không cần Docker |
| Truy vấn | `sqlc` (sinh code Go type-safe từ SQL) + `goose` (migration) | Viết SQL thuần, không ORM |
| Fuzzy search | Trong bộ nhớ (~1.300 tên), Levenshtein / Jaro-Winkler | Dữ liệu nhỏ, không cần engine search |
| Ảnh | File trên disk, Caddy phục vụ tĩnh, header cache dài | Không đi qua process Go |
| Auth | Google ID token → access token **JWT** HS256 (15 phút, không đọc DB mỗi request) + refresh token ngẫu nhiên (lưu hash, xoay vòng, sliding 60 ngày) (Phase 1e); Phase 2: Argon2id, OTP email, TOTP | Hạn token rõ ràng cho client, ít đọc DB; đổi lại thu hồi access token trễ tối đa 15 phút. Phase 1 dùng session token mờ, đổi sang JWT ở Phase 1e (decisions.md) |
| Reverse proxy | **Caddy** | HTTPS tự động (Let's Encrypt) cho cả 3 tên miền |
| Tên miền | **Không mua**: DuckDNS (`pokepoke-khang.duckdns.org`; `dev.` / `qa.` là tên con) | [deploy.md §2](ops/deploy.md#2-tên-miền-không-mua-domain) |
| Chạy service | systemd, **một unit template** `pokepoke-backend@<env>` | 3 môi trường cùng một file unit |
| Backup | Phase 1: cron `sqlite3 .backup` DB prod ra ngoài VPS; Phase 2: Litestream → Cloudflare R2 | VPS không có backup / snapshot |
| VPS | VPS Việt Nam, KVM, 1 vCPU / 1 GB / 20 GB, IPv4 riêng, Ubuntu 24.04 | [deploy.md §1](ops/deploy.md#1-vps) |

## Client

API dùng chung cho mọi client (Android hiện tại, sau này iOS / web). Tài liệu backend **không** chứa task của client: mỗi client đọc [api.md](api.md) (đặc biệt §8 "Ghi chú cho client") rồi tự lập task tích hợp trong repo của mình. Gợi ý cho Android ở [api.md §9](api.md#9-gợi-ý-tích-hợp-android-phase-1).

