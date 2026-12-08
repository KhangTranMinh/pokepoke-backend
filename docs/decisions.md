# Quyết định

> Ghi mọi chỗ tài liệu chưa nói rõ mà đã chọn một phương án, và mọi chỗ lệch khỏi tài liệu (version, API thư viện khác thực tế). Mới nhất ở cuối. Mỗi dòng: ngày · task · quyết định · lý do ngắn.

| Ngày | Task | Quyết định | Lý do |
|---|---|---|---|
| 2026-12-08 | – | Thiết kế ban đầu chép từ `docs/backend/` của repo app `pokepoke` (PR #45); từ nay tài liệu gốc ở `docs/` của repo này | Backend là repo riêng |
| 2026-12-08 | – | Go + SQLite + Caddy + systemd trên một VPS; không Docker bắt buộc | README.md §Tóm tắt lựa chọn, plan.md §2.1 |
| 2026-12-08 | – | Phase 1 = Pokémon API + Google login + session + `/v1/me` + favourite + deploy + backup prod; MFA, email / mật khẩu / OTP sang Phase 2 | App Android dùng được sớm nhất; Phase 1 không cần SMTP |
| 2026-12-08 | – | 3 môi trường dev / qa / prod trên cùng VPS, mỗi env một instance; staging tạm bỏ (app `stg` gọi qa) | Chỉ khác base URL; VPS 1 GB đủ cho 3 instance |
| 2026-12-08 | D01 | VPS Việt Nam KVM 1 GB / 20 GB, IPv4 riêng `221.121.0.96`, không backup / snapshot; DuckDNS `pokepoke-{dev,qa,prod}` | vps-setup.md |
| 2026-12-08 | – | Repo `pokepoke-backend` **public** | Không chứa bí mật (IP / tên miền tra được qua DNS); GitHub Actions miễn phí không giới hạn phút. Không bao giờ commit `configs/credentials/`, env file thật, khóa |
| 2026-12-08 | B01 | Go `1.27.4` (bản stable mới nhất lúc làm B01) pin trong `go.mod`; CI dùng `go-version-file: go.mod` | plan.md §2 |
| 2026-12-08 | B01 | Module path `github.com/KhangTranMinh/pokepoke-backend` | Khớp remote GitHub |
| 2026-12-08 | B01 | `golangci-lint` (v2.15.0) và `govulncheck` pin bằng `tool` directive trong `go.mod`, chạy qua `go tool ...`; Makefile và CI dùng cùng cách | Đúng CLAUDE.md, không phụ thuộc bản cài global; go.mod dài hơn (nhiều indirect) nhưng chỉ là metadata |
| 2026-12-08 | B01 | `ci.yml` chưa có `sqlc diff`; thêm khi có sqlc (B02) cùng lúc thêm vào `make ci` | deploy.md §10.2 liệt kê `sqlc diff` nhưng sqlc chưa tồn tại ở B01 |
| 2026-12-08 | B01 | Config B01 chỉ gồm `ENV` + `ADDR` (cả hai bắt buộc; `ADDR` phải là `host:port`); `Load` gom mọi lỗi rồi báo một lần, `main` in ra stderr và thoát mã 1. Biến khác (`DB_PATH`, `IMAGE_DIR`...) thêm ở task cần chúng | plan.md §10 'bắt buộc theo tính năng'; tránh biến chưa dùng |
| 2026-12-08 | B01 | `httpx.WriteJSON` / `WriteError` / `DecodeJSON` viết hoa (exported) | Các package handler sau này cần gọi; task ghi `writeJSON` / `writeError` là tên khái niệm |
| 2026-12-08 | B01 | Request id: server luôn tự sinh (16 byte hex), không tin `X-Request-Id` của client; có trong mọi response (kể cả 404 / 413 / 500) và trong log | Tránh log injection / giả mạo id |
| 2026-12-08 | B01 | Log request chỉ gồm `requestId`, method, path (không query), status, durationMs; không log header / body | CLAUDE.md: không log token / secret |
| 2026-12-08 | B01 | Body limit 16 KB: middleware chặn sớm nếu `Content-Length` > 16 KB, còn lại bọc `http.MaxBytesReader`; handler đọc body qua `httpx.DecodeJSON` để lỗi vượt giới hạn thành 413 `payload_too_large` (JSON sai → 400 `invalid_body`) | Đọc body qua helper chung để map lỗi đúng api.md §7 |
| 2026-12-08 | B01 | Route không khớp trả 404 `not_found` đúng định dạng api.md §7 (catch-all `/`); sai method (vd. `POST /health/live`) cũng ra 404 vì catch-all, không thêm mã `method_not_allowed` ngoài bảng §7 | Giữ đúng bảng mã lỗi api.md |
| 2026-12-08 | B01 | Graceful shutdown: `SIGTERM` / `SIGINT` → `http.Server.Shutdown` timeout 10 s; server có `ReadHeaderTimeout` 5 s, `ReadTimeout` 15 s, `WriteTimeout` 30 s, `IdleTimeout` 60 s; logic ở `internal/server` (test được), `cmd/server` chỉ wiring | Chống slowloris; coverage không tính `cmd/` |
| 2026-12-08 | B01 | `make build-linux` build `linux/amd64` (`GOARCH` ghi đè được), `VERSION` mặc định `git describe` | deploy.md §6 build cho x86-64 |
| 2026-12-08 | B01 | `make ci` = `lint` (vet + golangci-lint) + `test` + `vuln` (govulncheck); linter bật thêm `bodyclose`, `errorlint`, `gosec`, `misspell`, `noctx` (trừ test), `revive`... trong `.golangci.yml` (v2) | Đồng bộ với CI |
