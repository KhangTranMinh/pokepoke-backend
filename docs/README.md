# Tài liệu

Giới thiệu project, cách chạy, địa chỉ các môi trường: [README ở gốc repo](../README.md).

## Mới vào

| File | Nội dung |
|---|---|
| [code-tour.md](code-tour.md) | Đọc code lần đầu: sơ đồ, so sánh với Android, thứ tự đọc, cách chạy |
| [../internal/README.md](../internal/README.md) | Từng package làm gì, code mới đặt ở đâu |

## Thiết kế và API

| File | Nội dung |
|---|---|
| [api.md](api.md) | Hợp đồng REST API: endpoint, JSON, mã lỗi, ghi chú cho client |
| [design.md](design.md) | Thiết kế kỹ thuật: kiến trúc, database, auth, dashboard, cấu hình, job nền, Phase 3 |
| [contract-testing.md](contract-testing.md) | Kế hoạch kiểm hợp đồng API tự động (chưa code) |

## Vận hành

| File | Nội dung |
|---|---|
| [ops/runbook.md](ops/runbook.md) | **Làm thế nào**: từng bước dựng VPS, restore, backup, secret, release, giám sát, dùng `/admin` |
| [ops/deploy.md](ops/deploy.md) | **Vì sao**: thiết kế VPS, Caddy, systemd, CI/CD, bảo mật |
| [../deploy/scripts/README.md](../deploy/scripts/README.md) | Từng script làm gì, chạy ở đâu |

## Kế hoạch và lịch sử

| File | Nội dung |
|---|---|
| [tasks.md](tasks.md) | Các phase, task đã làm và chưa làm |
| [decisions.md](decisions.md) | Nhật ký quyết định, mới nhất ở cuối |
| [ideas/](ideas/README.md) | Ý tưởng ban đầu của Phase 3 |
| [archive/](archive/) | Bản cũ, chỉ để tra lại: nhật ký dựng VPS bằng tay ([vps-setup.md](archive/vps-setup.md), giải thích từng lệnh), hợp đồng và task nháp của Phase 3 đợt 0 |

Mâu thuẫn thì theo thứ tự: `api.md` > `design.md` > `ops/deploy.md` > `tasks.md`.
