# Poke Poke Backend

Backend của app Poke Poke: danh sách và thông tin Pokémon, tài khoản, yêu thích, quiz, chatbot, kho quà, thanh toán giả lập và CRM nhỏ. Viết bằng Go và SQLite, chạy ba môi trường trên một VPS 1 GB.

App dùng backend này: [`pokepoke-android`](https://github.com/KhangTranMinh/pokepoke-android), [`pokepoke-ios`](https://github.com/KhangTranMinh/pokepoke-ios).

## Tính năng

- **Pokémon**: danh sách, chi tiết gộp, tìm gần đúng (gõ sai vẫn ra), cache dữ liệu và ảnh từ [PokeAPI](https://pokeapi.co).
- **Tài khoản**: đăng nhập Google, access token JWT và refresh token xoay vòng, quản lý phiên, yêu thích lưu trên server.
- **Credit**: kiếm bằng quiz đoán Pokémon, tiêu ở chatbot theo mẫu câu và kho quà.
- **Thanh toán giả lập**: nạp credit và mua gói bằng thẻ ảo. Không có tiền thật.
- **CRM**: ghi sự kiện, hành trình và nhóm user, chiến dịch in-app và push, báo cáo có nhóm đối chứng.
- **Dashboard `/admin`**: sức khỏe server, log, bật tắt tính năng, quản lý mọi phần trên.

## Chạy trên máy

Cần Go (phiên bản trong [`go.mod`](go.mod)). Không cần Docker hay cài database.

```sh
cp .env.example .env    # chạy được ngay, không cần secret thật
make run                # http://127.0.0.1:8080, Ctrl+C để dừng
curl 'localhost:8080/v1/pokemon?limit=3'
```

Lần đầu mất vài giây để tải danh sách Pokémon, sau đó server tải dần ảnh (khoảng 200–400 MB) vào `data/images/`. Cách tắt tải ảnh và mở `/admin` ở local: [docs/code-tour.md §8](docs/code-tour.md#8-chạy-trên-máy).

| Việc | Lệnh |
|---|---|
| Chạy test | `make test` |
| Kiểm tra đầy đủ, bắt buộc trước khi push | `make ci` (cần thêm `shellcheck`, `sqlite3`) |
| Sinh lại code SQL sau khi sửa query hoặc migration | `make sqlc` |
| Build cho VPS | `make build-linux` |

## Cấu trúc

```
cmd/server/      điểm vào: đọc cấu hình, nối các phần, chạy HTTP server và job nền
internal/
  feature/       API và nghiệp vụ phục vụ app
  admin/         trang web /admin
  platform/      nền dùng chung: database, HTTP, cấu hình, giám sát
deploy/          script và cấu hình VPS, CI/CD
docs/            tài liệu
data/            database và ảnh khi chạy local (không commit)
```

Chi tiết: [từng package](internal/README.md), [từng script deploy](deploy/scripts/README.md).

## Môi trường

Mỗi môi trường một process, database, ảnh và secret riêng, dùng chung một binary.

| Môi trường | Base URL | Bản app dùng | Deploy khi |
|---|---|---|---|
| dev | `https://dev.pokepoke-khang.duckdns.org/` | `dev` | merge vào `main` |
| qa | `https://qa.pokepoke-khang.duckdns.org/` | `qa`, `stg` | merge PR tăng `VERSION` vào `release` |
| prod | `https://pokepoke-khang.duckdns.org/` | `prod` | sau qa, khi được duyệt |

Thử app với backend thì dùng dev, không trỏ app vào máy local. Các bước release và rollback: [docs/ops/runbook.md §6](docs/ops/runbook.md#6-cicd-cài-lần-đầu-release-deploy-lại--rollback-xoay-khóa-ci).

## Tài liệu

| Bạn muốn | Đọc |
|---|---|
| Hiểu code lần đầu | [docs/code-tour.md](docs/code-tour.md) |
| Gọi API từ app | [docs/api.md](docs/api.md) |
| Biết vì sao thiết kế như vậy | [docs/design.md](docs/design.md) |
| Vận hành server | [docs/ops/runbook.md](docs/ops/runbook.md) |
| Xem việc đã làm và sắp làm | [docs/tasks.md](docs/tasks.md) |

Mục lục đầy đủ: [docs/README.md](docs/README.md). Quy trình làm việc cho agent: [CLAUDE.md](CLAUDE.md).
