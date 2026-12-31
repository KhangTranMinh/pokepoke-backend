# CLAUDE.md

Backend của app Poke Poke (Go + SQLite, chạy trên VPS). Giới thiệu, cách chạy: [`README.md`](README.md); mục lục tài liệu: [`docs/README.md`](docs/README.md). App Android ở repo riêng `KhangTranMinh/pokepoke-android` (thư mục local `../pokepoke-android`), app iOS ở `KhangTranMinh/pokepoke-ios` (`../pokepoke-ios`).

## Git / GitHub authentication (BẮT BUỘC)

- Remote: `https://github.com/KhangTranMinh/pokepoke-backend.git` (branch chính: `main`). Repo **public**: không bao giờ commit bí mật.
- **`main` và `release` được bảo vệ (ruleset, không có bypass):** chỉ merge qua PR khi check xanh, chỉ **Create a merge commit**, cấm push thẳng / force push / xoá. **Chỉ user merge PR.** Ruleset, workflow, cách merge: `docs/ops/deploy.md` §9a.1, không cần mở GitHub.
- **Không bao giờ xoá branch `release` (và `release/*` nếu có)**, ở local lẫn remote, kể cả khi đã merge, đã phát hành, hoặc khi được nhờ dọn branch cũ / branch đã merge (khi dọn thì bỏ qua các branch này).
- **Chỉ được dùng token trong `configs/credentials/.env` (biến `GITHUB_TOKEN`)** cho mọi thao tác với GitHub của project này. KHÔNG dùng token/credential global (osxkeychain, `gh auth`, `GITHUB_TOKEN`/`GH_TOKEN` có sẵn trong shell, ...).
- `git push/pull/fetch`: repo đã được cấu hình credential helper local (`git config --local credential.helper`) đọc token từ `configs/credentials/.env` và đã tắt helper global. Không sửa / không thêm helper khác; không nhúng token vào remote URL.
- `gh` CLI / GitHub API: luôn truyền token từ file, ví dụ:
  ```sh
  GH_TOKEN=$(grep '^GITHUB_TOKEN=' configs/credentials/.env | cut -d= -f2-) gh pr create ...
  ```
- Không bao giờ in token ra output, commit file `.env`, hay ghi token vào file nào khác. `configs/credentials/` đã nằm trong `.gitignore`.
- Không commit: env file thật (`*.env`, chỉ commit `*.env.example`), khóa SSH, file DB (`*.db`), backup.

## VPS (BẮT BUỘC)

- VPS `221.121.0.96`, SSH alias `pokepoke` (user `deploy`) trên máy user. Bố cục, môi trường: `docs/ops/deploy.md`; thao tác từng bước: `docs/ops/runbook.md`; lịch sử dựng: `docs/archive/vps-setup.md`.
- **Agent không thay đổi gì trên VPS.** Chỉ được kiểm tra chỉ-đọc, không cần sudo, ví dụ `ssh -o BatchMode=yes pokepoke 'systemctl is-active pokepoke-backend@dev'`, `curl https://dev.pokepoke-khang.duckdns.org/health/live`. Cài đặt, sửa cấu hình, tạo secret, deploy: **user** chạy (agent viết script / hướng dẫn trong `deploy/`).
- Không bao giờ đọc / in nội dung `/etc/pokepoke/*.env` hay bất kỳ secret nào trên VPS.

## Implement project (dành cho agent)

- **Bắt đầu từ [`docs/tasks.md`](docs/tasks.md)**: làm task chưa tick theo bảng **Trạng thái** ở đầu file (không theo số task; mục ghi ⏸ hoặc "chờ user" thì không tự bắt đầu), đủ DoD rồi mới sang task sau.
- **Mỗi lần chỉ làm 1 task** (bắt buộc), mỗi task một branch + một PR:
  1. Bắt đầu: các task làm nối tiếp, không chờ merge. `git switch -c task/Bxx-<slug>` hoặc `task/Dxx-<slug>` (vd. `task/B01-skeleton`) từ branch của task trước nếu PR của nó chưa merge; đã merge thì từ `main` mới nhất (`git switch main && git pull --ff-only`). Commit docs-only: branch `docs/<slug>`.
  2. Implement → DoD xanh ở local (lệnh "Giống CI" bên dưới) → tick `[x]` trong `docs/tasks.md` → commit (quy tắc bên dưới).
  3. **Opus review** commit trước khi mở PR; sửa theo review (quy tắc fixup bên dưới). Sau đó `git push -u origin <branch>` → tạo PR vào `main` bằng `gh pr create` (token theo mục trên). Tiêu đề PR = dòng đầu commit; body: tóm tắt, kết quả DoD, quyết định đã ghi vào `docs/decisions.md`, việc user cần làm trên VPS (nếu có), cuối body có dòng attribution theo quy định của harness.
  4. Chờ CI (khi đã có `ci.yml`, từ B01): `gh pr checks <số PR> --watch`. ⏸ CI cho `main` đang **tạm tắt** (`CI_SKIP` trong `ci.yml`): check `ci` xanh ngay nên **bắt buộc** chạy `make ci` ở local trước khi push và ghi kết quả vào body PR. Nhánh `release` vẫn kiểm đầy đủ. CI đỏ → sửa trên branch đó (quy tắc fixup bên dưới), push lại, chờ tới khi xanh.
  5. Báo user link PR + tóm tắt + kết quả DoD / CI + quyết định + việc user cần làm, rồi làm task tiếp theo luôn. **Không merge: chỉ user merge**, theo đúng thứ tự task. Lỗi phát hiện sau khi PR đã merge → sửa bằng PR riêng.
- Task `Dxx`: agent viết file trong `deploy/` + hướng dẫn, chạy thử được phần nào ở local (`caddy validate`, `shellcheck`, `systemd-analyze verify` nếu có công cụ); DoD trên VPS do user xác nhận. Ghi rõ trong PR các lệnh user cần chạy.
- **Mỗi task = đúng 1 commit** (bắt buộc):
  - Chỉ commit khi DoD đã xanh; không commit dở dang, không gộp 2 task vào 1 commit, không tách 1 task thành nhiều commit.
  - Commit chứa trọn task: code, test, `testdata/`, dấu `[x]` trong `docs/tasks.md`, dòng mới trong `docs/decisions.md` (nếu có), cập nhật `docs/*` nếu hợp đồng thay đổi.
  - Message: dòng đầu `Bxx: <tóm tắt>` / `Dxx: <tóm tắt>` (2 chữ số); body liệt kê ý chính và các quyết định đã ghi vào `decisions.md`; cuối message có dòng `Co-Authored-By` theo quy định của harness.
  - Phát hiện lỗi của task trước khi đang làm task sau: sửa luôn trong commit của task hiện tại, ghi `Fix Byy: <mô tả>` trong body.
  - **Không bao giờ** amend / rebase / force push commit đã nằm trên `main`. Riêng branch task **chưa merge**: sửa sau review / CI đỏ bằng `git commit --fixup=<commit task>` → `GIT_SEQUENCE_EDITOR=: git rebase -i --autosquash main` → `git push --force-with-lease`, để PR vẫn đúng 1 commit. `main` đổi trong lúc chờ → `git rebase main` rồi `--force-with-lease`.
- **Release (từ D16, `docs/ops/deploy.md` §9a.1)**: merge `main` → CI tự deploy dev. qa / prod **chỉ** deploy khi merge **PR bump** vào `release`: branch `bump/vX.Y.Z` từ `release`, diff **chỉ có file `VERSION`** (tăng so với tag `v*` mới nhất), tiêu đề `Release vX.Y.Z`. Không bao giờ sửa `VERSION` trong PR vào `main` hay trộn với code; không tạo PR bump / tag / nhánh `release` trừ khi user yêu cầu; prod luôn chờ user Approve.
- Tài liệu (thứ tự ưu tiên khi mâu thuẫn): `docs/api.md` > `docs/design.md` > `docs/ops/deploy.md` > `docs/tasks.md` > `docs/README.md`. Chỉ làm phạm vi **phase hiện tại**; mục đánh dấu **(P2)** để sau.
- **Không dừng lại để hỏi.** Chỗ tài liệu chưa nói rõ: chọn phương án đơn giản nhất, nhất quán với tài liệu, rồi ghi vào `docs/decisions.md`. Lệch khỏi tài liệu (version, API thư viện khác thực tế) cũng phải ghi.
- Thư viện: chỉ dùng thư viện đã nêu trong `docs/design.md` §2; cần thêm thư viện khác thì ghi lý do vào `decisions.md`. Pin version trong `go.mod`; công cụ (`sqlc`, `goose`, `golangci-lint`) pin version trong `Makefile` / `go.mod` (`tool` directive), không phụ thuộc bản cài global.
- API thư viện không chắc (vd. `idtoken.Validate`, `goose` nhúng, `sqlc` config): đọc source / doc của version đã pin trong module cache (`go env GOMODCACHE`), không đoán.

## Quy ước code

- Cấu trúc theo `docs/design.md` §3: `cmd/server` (chỉ wiring), `internal/feature/<nhóm>/<module>` (phục vụ app; nhóm `user`, `explore`, `money`, `crm`, `release`, riêng `pokemon`, `chatbot` không nhóm), `internal/admin` (trang `/admin`: mỗi trang một thư mục `pages/<nhóm menu>/<trang>/`, design.md §3), `internal/platform` (nền dùng chung); chọn nhóm và chiều import theo `internal/README.md`. Phân lớp **handler → service → store (sqlc)**: handler chỉ parse / validate / map lỗi sang api.md §7; service chứa nghiệp vụ, nhận **interface** (store, `Clock`, `GoogleVerifier`, PokeAPI client) để test bằng fake; store là code sqlc sinh ra.
- Lỗi: trả `error`, bọc ngữ cảnh bằng `fmt.Errorf("...: %w", err)`; lỗi nghiệp vụ là giá trị / sentinel (`errors.Is` / `errors.As`), handler map sang `code` của api.md §7. Không `panic` cho lỗi thường (middleware recover chỉ là lưới an toàn). Không bỏ qua `error` (trừ khi ghi chú lý do).
- `context.Context` là tham số đầu cho mọi hàm có I/O; job nền dừng theo `context` khi shutdown. Không goroutine "mồ côi": mọi goroutine có cách dừng.
- Thời gian: luôn qua interface `Clock` (không gọi `time.Now()` trực tiếp trong service); lưu epoch millis UTC; JSON ISO-8601 UTC.
- Cấu hình chỉ từ biến môi trường (`internal/platform/config`, `docs/design.md` §10); không hardcode URL / port / đường dẫn theo môi trường. Code không biết có bao nhiêu môi trường.
- Log: `log/slog` JSON, có `requestId`. **Không bao giờ** log token, ID token, header `Authorization`, mật khẩu, OTP, secret.
- SQL: viết trong `internal/platform/db/queries/*.sql`, sinh bằng `sqlc`; migration `goose` **chỉ thêm file mới**, không sửa migration đã merge, luôn tương thích ngược (rollback binary không vỡ DB).
- **Đang trong giai đoạn phát triển, chưa có người dùng:** không cần quan tâm tương thích với app bản cũ hay chuyển đổi dữ liệu đã lưu (deeplink, đường dẫn API, tên sự kiện, chiến dịch...). Đổi thẳng, không giữ tên cũ song song. Schema vẫn đổi bằng file migration mới như dòng trên, vì server tự chạy migration khi deploy. Bỏ quy tắc này khi phát hành prod lần đầu.
- Test: `testing` table-driven, `httptest`, SQLite file tạm (`t.TempDir()`); không gọi mạng thật (PokeAPI, Google). Tên test mô tả hành vi: `TestSession_ExpiredTokenReturns401` hoặc subtest `t.Run("expired token returns 401", ...)`. Coverage ≥ 80% (không tính `cmd/`).
- `gofmt` / `goimports`; tên package ngắn, chữ thường; exported chỉ khi package khác cần.

## Lệnh

Có từ B01 (`Makefile`); cập nhật bảng này khi thêm lệnh.

| Mục đích | Lệnh |
|---|---|
| Chạy local (đọc `.env` nếu có, mẫu `.env.example`) | `make run` |
| Chạy test | `make test` (`go test -race -cover ./...`) |
| Fuzz ngắn (10 giây) câu hỏi của chatbot | `make fuzz` (nằm trong `make ci`) |
| Lint | `make lint` (`go vet ./...` + `go tool golangci-lint run`) |
| Quét lỗ hổng | `make vuln` (`go tool govulncheck ./...`) |
| **Giống CI** (bắt buộc trước khi push) | `make ci` (= `lint` + `sqlc-check` + `test` + `fuzz` + `vuln` + `deploy-check`) |
| Build binary Linux cho VPS | `make build-linux` (→ `dist/pokepoke-backend`, `linux/amd64`) |
| Sinh code SQL | `make sqlc` (từ B02); `make sqlc-check` (= `sqlc diff`) kiểm code sinh ra còn khớp |
| Deploy tay (user) | `deploy/scripts/release/deploy.sh <dev\|qa\|prod> [<version>]` (từ D03); rollback: `deploy/scripts/release/deploy.sh <env> --rollback` |
| Deploy tự động (từ D16) | merge `main` → dev; release: PR bump `VERSION` vào `release` (`docs/ops/runbook.md` §6.2); deploy lại / rollback: workflow `redeploy` |
| Khóa SSH của CI (user, D16) | `deploy/scripts/ci/ci-keys.sh <host> [--github] [--rotate] [--dry-run]` |
| Nhánh `release`, Environment, ruleset, cách merge (user, một lần, D16) | `deploy/scripts/ci/github-setup.sh [--dry-run]` |
| Kiểm script `deploy/` (D14; cần `shellcheck`, `sqlite3`) | `make deploy-check` (= `deploy/test/run.sh`; nằm trong `make ci`) |
| Dựng / đồng bộ VPS một lệnh (user, D21) | `deploy/scripts/setup/provision.sh <ip\|alias> [--restore <file>] [--from <bước>] [--to <bước>] [--dry-run]`; trang chính: `docs/ops/runbook.md` |
| Secret: file trên Mac → VPS (user, D21) | `deploy/scripts/secrets/secrets.sh <init\|gen-jwt\|gen-admin\|check\|install\|pull\|migrate> ...`; nguồn gốc `configs/credentials/pokepoke/` (`<env>/backend.env`, `<env>/fcm.json`); hướng dẫn: `docs/ops/runbook.md` §5 |
| Kiểm sức khỏe VPS + ping healthchecks.io (user, D17) | trên VPS `sudo pokepoke-vps-health [--simulate-fail]` (`deploy/scripts/vps/vps-health.sh`, timer 15 phút); hướng dẫn: `docs/ops/runbook.md` §8 |
| URL của từng env (D22; nơi duy nhất khai tên miền) | `deploy/scripts/lib/env-url.sh <dev\|qa\|prod> [--host]`; sửa URL trong secret trên Mac: `deploy/scripts/secrets/secrets.sh set-urls [env...]` |
| Trỏ DuckDNS (user, D21) | `deploy/scripts/setup/duckdns.sh <ip> [--no-wait] [--dry-run]` |
| Restore DB (user, D14) | `deploy/scripts/backup/restore.sh <host> <env> <file.db.gz>`; quay lại: `deploy/scripts/backup/restore.sh <host> <env> --undo` |
| Backup prod tự động ra Mac (user, D14) | `deploy/scripts/backup/launchd-install.sh [--status\|--uninstall]` (chạy `deploy/scripts/backup/pull-backup.sh` mỗi ngày) |
