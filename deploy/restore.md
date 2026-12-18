# Restore DB từ backup (docs/deploy.md §9)

Backup prod nằm ở `/var/backups/pokepoke/prod-YYYY-MM-DD.db.gz` trên VPS (giữ 14 ngày) và ở `~/pokepoke-backups/` trên Mac (`deploy/pull-backup.sh`). Mỗi file là một bản chép nhất quán của SQLite (`.backup`), đã qua `integrity_check`, nén bằng gzip.

**Luôn diễn tập trên `dev` trước**, vì restore thay cả DB. Dữ liệu Pokémon và ảnh không nằm trong luồng này (tự sync / tải lại sau restore).

## 0. Cách nhanh (D14): `deploy/restore.sh`

Từ D14, mục 1–2 và 4 dưới đây có script làm trọn (chạy trên **Mac**, một phiên `ssh -t`, sudo hỏi mật khẩu một lần):

```sh
# restore file backup vào env (kiểm integrity_check trước, dừng env, giữ pokepoke.db.before-restore, xóa WAL/SHM, đặt DB 600 owner pokepoke, start, smoke)
# `prod` bắt buộc gõ lại chữ "prod" để xác nhận
deploy/restore.sh pokepoke dev ~/pokepoke-backups/prod-YYYY-MM-DD.db.gz
# quay về DB trước lần restore gần nhất (mục 4)
deploy/restore.sh pokepoke dev --undo
```

Hướng dẫn đầy đủ, xử lý sự cố, kiểm dữ liệu: [migrate.md kịch bản C](migrate.md#3-kịch-bản-c-chỉ-restore-db). Các mục dưới đây là **bản lệnh tay tương đương** (dùng khi không có Mac / script, hoặc để hiểu từng bước).

## 1. Kiểm bản backup (Mac hoặc VPS, không đụng gì; `restore.sh` tự làm bước này trên VPS)

```sh
# giải nén ra thư mục tạm, không đụng file gốc
tmp=$(mktemp -d) && gunzip -c ~/pokepoke-backups/prod-YYYY-MM-DD.db.gz > "$tmp/check.db"
# toàn vẹn: phải in "ok"
sqlite3 "$tmp/check.db" 'PRAGMA integrity_check;'
# dữ liệu có thật: số user, số session, số favourite
sqlite3 "$tmp/check.db" 'SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM sessions), (SELECT count(*) FROM favourites);'
rm -rf "$tmp"
```

## 2. Restore vào một env (ví dụ dev; thay `dev` bằng `prod` khi thật sự cần)

Trên VPS (`ssh pokepoke`), `ENV=dev`, file backup đã nằm ở `/tmp/restore.db.gz` (đưa lên bằng `scp ~/pokepoke-backups/prod-YYYY-MM-DD.db.gz pokepoke:/tmp/restore.db.gz` từ Mac):

```sh
ENV=dev
# 1. giải nén và kiểm trước khi đụng vào DB đang chạy (phải in "ok")
gunzip -c /tmp/restore.db.gz > /tmp/restore.db
sqlite3 /tmp/restore.db 'PRAGMA integrity_check;'
# 2. dừng backend của env đó (không còn ai ghi vào DB)
sudo systemctl stop pokepoke-backend@$ENV
# 3. giữ DB hiện tại làm bản dự phòng (để quay lại được), xóa file WAL / SHM cũ vì không còn khớp với DB mới
sudo mv /var/lib/pokepoke/$ENV/pokepoke.db /var/lib/pokepoke/$ENV/pokepoke.db.before-restore
sudo rm -f /var/lib/pokepoke/$ENV/pokepoke.db-wal /var/lib/pokepoke/$ENV/pokepoke.db-shm
# 4. đặt DB mới, owner pokepoke, quyền 600 như DB thường
sudo install -m 600 -o pokepoke -g pokepoke /tmp/restore.db /var/lib/pokepoke/$ENV/pokepoke.db
rm -f /tmp/restore.db /tmp/restore.db.gz
# 5. chạy lại; migration mới (nếu bản code mới hơn backup) tự chạy khi khởi động
sudo systemctl start pokepoke-backend@$ENV
# 6. kiểm trạng thái và log khởi động (không được có lỗi)
systemctl is-active pokepoke-backend@$ENV
sudo journalctl -u pokepoke-backend@$ENV -n 20 --no-pager
```

Từ Mac: `deploy/smoke.sh https://pokepoke-$ENV.duckdns.org` phải xanh.

## 3. Kiểm dữ liệu đã quay lại

- Đăng nhập Google bằng app (flavor trỏ vào env vừa restore) bằng **cùng tài khoản Google** đã dùng ở prod: identity `(google, sub)` nằm trong DB đã restore nên vào đúng user cũ (không tạo user mới), tab favourite còn đủ danh sách.
- Hoặc trên VPS: `sudo -u pokepoke sqlite3 /var/lib/pokepoke/$ENV/pokepoke.db 'SELECT count(*) FROM users; SELECT count(*) FROM favourites;'` khớp với bước 1.

## 4. Quay lại bản trước khi restore

```sh
sudo systemctl stop pokepoke-backend@$ENV
sudo rm -f /var/lib/pokepoke/$ENV/pokepoke.db-wal /var/lib/pokepoke/$ENV/pokepoke.db-shm
sudo mv /var/lib/pokepoke/$ENV/pokepoke.db.before-restore /var/lib/pokepoke/$ENV/pokepoke.db
sudo systemctl start pokepoke-backend@$ENV
```

Xóa `pokepoke.db.before-restore` khi chắc chắn không cần nữa (nó chứa dữ liệu thật nếu env là prod).

## Lưu ý

- Restore **prod**: chỉ làm khi DB prod hỏng / mất; dừng backend trước (bước 2), nhớ rằng mọi thứ ghi sau thời điểm backup (tối đa 24 h) sẽ mất, và phiên đăng nhập của user quay về trạng thái lúc backup. Litestream (D06, Phase 2) thu hẹp khoảng mất dữ liệu còn vài giây.
- Không bao giờ chép file `.db` đang chạy bằng `cp` (có thể hỏng vì WAL); luôn dùng `sqlite3 ... ".backup"` như `deploy/backup-prod.sh`.
