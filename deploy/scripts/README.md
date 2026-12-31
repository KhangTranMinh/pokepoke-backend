# deploy/scripts

Script vận hành, chia theo mục đích. Trừ khi ghi khác, chạy trên Mac từ gốc repo. Hướng dẫn từng bước: [`docs/ops/runbook.md`](../../docs/ops/runbook.md).

## Muốn làm gì thì chạy gì

| Việc | Lệnh |
|---|---|
| Dựng VPS mới / đồng bộ VPS | `deploy/scripts/setup/provision.sh <ip\|alias>` |
| Sửa secret rồi đưa lên VPS | `deploy/scripts/secrets/secrets.sh check`, rồi `... install <host>` |
| Deploy tay khi CI hỏng | `deploy/scripts/release/deploy.sh <dev\|qa\|prod>` |
| Rollback | `deploy/scripts/release/deploy.sh <env> --rollback` |
| Kiểm server còn chạy đúng | `deploy/scripts/release/smoke.sh <url>` |
| Kéo backup prod về Mac ngay | `deploy/scripts/backup/pull-backup.sh` |
| Restore DB | `deploy/scripts/backup/restore.sh <host> <env> <file.db.gz>` |

## Từng thư mục

| Thư mục | Script | Làm gì |
|---|---|---|
| `setup/` | `provision.sh` | Một lệnh dựng / đồng bộ cả VPS, gọi các script khác theo thứ tự |
| | `duckdns.sh` | Trỏ tên miền DuckDNS về một IP |
| `secrets/` | `secrets.sh` | Tạo, kiểm, cài secret từ Mac lên VPS |
| | `secrets-env.py` | Phần đọc / kiểm file, do `secrets.sh` và `duckdns.sh` gọi |
| `release/` | `deploy.sh` | Deploy tay, rollback |
| | `smoke.sh` | Gọi thử các endpoint sau khi deploy |
| `backup/` | `pull-backup.sh` | Kéo backup DB prod về Mac |
| | `launchd-install.sh` | Cài lịch chạy `pull-backup.sh` mỗi ngày trên Mac |
| | `restore.sh` | Restore DB một env từ file backup, có `--undo` |
| `ci/` | `ci-deploy.sh` | Deploy từ GitHub Actions (chạy trên runner) |
| | `release-plan.sh` | Luật `VERSION` / PR release (chạy trên runner) |
| | `ci-keys.sh` | Tạo và cài khóa SSH cho CI |
| | `github-setup.sh` | Cấu hình nhánh, Environment, ruleset trên GitHub (một lần) |
| `vps/` | `bootstrap.sh` | Dựng hệ thống trên VPS; `provision.sh` chép lên và chạy |
| | `pokepoke-release` | Kích hoạt / rollback một bản trên VPS |
| | `pokepoke-ci-gate` | Cổng duy nhất mà khóa SSH của CI được gọi |
| | `backup-prod.sh` | Backup DB prod mỗi ngày (cron) |
| | `vps-health.sh` | Kiểm sức khỏe VPS (timer 15 phút) |
| `lib/` | `env-url.sh` | URL của từng env, nơi duy nhất khai tên miền |
| | `lib-ping.sh`, `lib-sudo.sh` | Hàm dùng chung, không chạy trực tiếp |

Script trong `vps/` chạy **trên VPS**, do `provision.sh` cài vào `/usr/local/bin`: sửa ở đây thì phải chạy lại `provision.sh` mới có hiệu lực.
