# Runbook vận hành: dựng / chuyển VPS, restore, backup, secret, release

> Mỗi thao tác một mục, đọc từ đầu đến cuối mục là làm được: **(A) chuyển sang VPS mới khi VPS cũ còn sống**, **(B) dựng lại khi VPS cũ đã chết**, **(C) restore DB** (vào dev / qa / prod), **(D) backup prod tự kéo về Mac mỗi ngày** bằng launchd, **(E) secret trên Mac** (chuyển lần đầu, khóa JWT, mật khẩu `/admin`), **(F) CI/CD và release**, **(G) DuckDNS**, **(H) giám sát**, **(I) user riêng cho từng env**. Cuối trang: giải thích cách hoạt động, bảng sự cố. Bố cục VPS và thiết kế: [deploy.md](deploy.md).
>
> Mọi bước gắn nhãn **[MAC]** (gõ trong Terminal trên Mac, ở thư mục repo `pokepoke-backend`), **[VPS]** (gõ trên VPS qua `ssh`), **[TRÌNH DUYỆT]** (làm trên web). Dòng bắt đầu bằng `#` là chú thích: nó nói lệnh bên dưới làm gì và vì sao. **Agent không chạy gì trên VPS**: toàn bộ do bạn chạy. Không có bước nào bắt bạn copy output từ terminal: lệnh nào cần kiểm thì ghi sẵn "mong đợi".

## Mục lục

0. [Trước khi bắt đầu](#0-trước-khi-bắt-đầu) (checklist chung, secret, thời gian)
1. [Kịch bản A: chuyển VPS, VPS cũ còn sống](#1-kịch-bản-a-chuyển-vps-vps-cũ-còn-sống)
2. [Kịch bản B: VPS cũ đã chết (hoặc dựng VPS mới)](#2-kịch-bản-b-vps-cũ-đã-chết-hoặc-dựng-vps-mới)
3. [Kịch bản C: chỉ restore DB](#3-kịch-bản-c-chỉ-restore-db)
4. [Backup tự động ra Mac (launchd)](#4-backup-tự-động-ra-mac-launchd)
5. [Secret trên Mac](#5-secret-trên-mac) (chuyển lần đầu, khóa JWT, mật khẩu `/admin`)
6. [CI/CD: cài lần đầu, release, deploy lại / rollback, xoay khóa CI](#6-cicd-cài-lần-đầu-release-deploy-lại--rollback-xoay-khóa-ci)
7. [DuckDNS](#7-duckdns)
8. [Giám sát](#8-giám-sát)
9. [Mỗi env một user (D23)](#9-mỗi-env-một-user-d23)
10. [Giải thích cách hoạt động](#giải-thích-cách-hoạt-động)
11. [Xử lý sự cố](#xử-lý-sự-cố)

---

## 0. Trước khi bắt đầu

### 0.1. Thời gian dự kiến

| Việc | Thời gian | Có gián đoạn không |
|---|---|---|
| A: chuyển VPS (còn sống) | khoảng 30 phút | prod ngưng khoảng 10–20 phút, từ lúc "đóng băng" đến lúc restore xong |
| B: dựng lại / VPS mới | khoảng 30 phút | prod đã ngưng sẵn; mất dữ liệu tối đa 24 giờ (từ bản backup mới nhất) |
| C: restore DB | 5–10 phút / env | env được restore ngưng khoảng 1 phút |
| D: cài launchd | 5 phút | không |

### 0.2. Danh sách phải có sẵn (checklist)

- [ ] Thư mục secret trên Mac đầy đủ: `deploy/scripts/secrets/secrets.sh check` xanh ([mục 5](#5-secret-trên-mac)). Mất Mac: chép lại thư mục từ password manager.
- [ ] VPS Ubuntu LTS (22.04 / 24.04) mới, IPv4 riêng, ≥ 1 GB RAM, ≥ 15 GB đĩa ([deploy.md §1.2](deploy.md#12-yêu-cầu-khi-chọn-vps-dùng-lại-khi-đổi-nhà-cung-cấp)). **Khi tạo VPS, chọn SSH key của bạn** (nội dung `~/.ssh/pokepoke_vps.pub`) để `root` vào được bằng key, không cần mật khẩu root.
- [ ] **Tường lửa của nhà cung cấp** (trang quản lý VPS, không phải `ufw`): mở **22, 80, 443** (TCP). Cổng 80 bắt buộc để Let's Encrypt cấp chứng chỉ.
- [ ] Khóa SSH dùng được không hỏi passphrase: `ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps`.
- [ ] Khóa CI có trong `configs/credentials/pokepoke/ci/` (chưa có: `deploy/scripts/ci/ci-keys.sh pokepoke`).
- [ ] Repo trên `main` mới nhất, working tree sạch: `git switch main && git pull --ff-only && git status`.
- [ ] App `hanzi` (nếu còn chạy trên VPS): **dựng theo repo riêng của nó** ([`KhangTranMinh/hanzi-writing-sheet`](https://github.com/KhangTranMinh/hanzi-writing-sheet), xem [vps-setup.md §10c](../archive/vps-setup.md#10c-ứng-dụng-thứ-hai-trên-cùng-vps-hanzi)) sau khi pokepoke chạy. `bootstrap.sh` **không bao giờ** sửa / xóa file site của app khác trong `/etc/caddy/sites/`.

### 0.3. Secret nằm ở đâu

**Nguồn gốc là thư mục trên Mac** `configs/credentials/pokepoke/` (gitignore, thư mục 700, file 600). VPS chỉ là bản cài (`/etc/pokepoke/`, root 600).

| File trên Mac | Là gì |
|---|---|
| `dev/backend.env`, `qa/backend.env`, `prod/backend.env` | cấu hình + secret từng env (`JWT_SIGNING_KEYS`, `ADMIN_PASSWORD_HASH`, `GOOGLE_CLIENT_IDS`...) |
| `dev/fcm.json`, `qa/fcm.json`, `prod/fcm.json` | key FCM service account |
| `duckdns.env` | token DuckDNS + danh sách tên miền |
| `monitoring.env` | URL ping healthchecks.io (tùy chọn, mục 8) |
| `ci/` | khóa SSH của CI (mục 6) |

Trên VPS các file này tên là `/etc/pokepoke/<env>.env` và `<env>-fcm.json`; output của `install` dùng tên trên VPS. Không có folder `stg`: app `stg` dùng backend qa.

Còn file kiểu cũ (`dev.env`, `dev-fcm.json`... nằm ngay trong `pokepoke/`, vd. chép lại từ bản cũ trong password manager): chạy một lần

```sh
# [MAC] xem trước, rồi chuyển vào folder từng env (không ghi đè, không in secret), rồi kiểm
deploy/scripts/secrets/secrets.sh migrate --dry-run
deploy/scripts/secrets/secrets.sh migrate
deploy/scripts/secrets/secrets.sh check
```

**Cất một bản cả thư mục vào password manager** (đính kèm file), cập nhật mỗi lần đổi secret; Mac nên bật FileVault. Ngoài ra cần lưu: mật khẩu sudo của `deploy`, mật khẩu `/admin`, khóa SSH `~/.ssh/pokepoke_vps`, tài khoản DuckDNS / GitHub / Google Cloud / Firebase. Sau này (Phase 2) `DATA_KEY`, `OTP_KEY` cũng ở env file: **không sinh khóa mới** nếu còn dữ liệu cũ.

---

## 1. Kịch bản A: chuyển VPS, VPS cũ còn sống

Ý tưởng: dựng + cài secret lên máy mới **trước** (VPS cũ vẫn phục vụ), rồi "đóng băng" prod cũ, lấy backup cuối, sau đó một lệnh đổi DNS, deploy, restore.

### A.1. [TRÌNH DUYỆT] Tạo VPS mới

Ubuntu 24.04 LTS, **chọn SSH key của bạn** trong form, mở cổng 22 / 80 / 443. Ghi lại IP mới.

### A.2. [MAC] Dựng máy mới, chưa đổi DNS

```sh
# bootstrap (gói, user deploy, ufw, sshd, Caddy, unit, cron) -> cài secret từ Mac -> cài khóa CI. Dừng TRƯỚC khi đổi DNS (--to ci-keys).
# Hỏi đúng một việc: đặt mật khẩu sudo cho user deploy (gõ 2 lần; lưu vào password manager). Mong đợi: "provision xong".
deploy/scripts/setup/provision.sh <IP-MỚI> --full-upgrade --to ci-keys
```

Lỗi ở bước nào thì script in sẵn lệnh chạy lại đúng bước đó (`--from <bước>`).

### A.3. [MAC] "Đóng băng" VPS cũ và lấy backup cuối

Từ đây **app prod ngưng** tới hết A.4.

```sh
# dừng cả 3 backend trên VPS CŨ: không còn ghi vào DB prod, không còn gửi push trùng với máy mới
ssh -t pokepoke 'sudo systemctl stop pokepoke-backend@dev pokepoke-backend@qa pokepoke-backend@prod'
# backup ngay (như cron 03:00). Mong đợi: "backup: wrote ..."
ssh -t pokepoke 'sudo /usr/local/bin/pokepoke-backup'
# kéo về Mac và kiểm. Mong đợi: "latest prod-<hôm nay>.db.gz OK (integrity_check ok, users: N)"
deploy/scripts/backup/pull-backup.sh
```

### A.4. [MAC] Đổi DNS, deploy, restore (một lệnh)

```sh
# dns (DuckDNS -> IP mới, chờ DNS) -> chờ chứng chỉ -> deploy dev (main), qa + prod (tag vX.Y.Z mới nhất) + smoke
# -> restore DB prod (gõ lại "prod") -> cập nhật SSH_KNOWN_HOSTS / SSH_HOST trên GitHub. Hỏi mật khẩu sudo một lần.
deploy/scripts/setup/provision.sh <IP-MỚI> --from dns --restore ~/pokepoke-backups/prod-<hôm nay>.db.gz
```

Mong đợi: 3 lần `smoke OK`, `restored prod`, dòng cuối `provision xong` kèm tóm tắt. Nếu báo chưa cập nhật được GitHub: làm theo file nó mở (chỉ có tên mục và lệnh `pbcopy`, không có giá trị).

Quay lại VPS cũ khi cần: `deploy/scripts/setup/duckdns.sh <IP-CŨ>`, rồi `ssh -t pokepoke 'sudo systemctl start pokepoke-backend@dev pokepoke-backend@qa pokepoke-backend@prod'`.

### A.5. [TRÌNH DUYỆT / điện thoại] Kiểm app

- App flavor `prod`: vẫn đăng nhập, favourite còn.
- `https://pokepoke-khang.duckdns.org/admin`: đăng nhập bằng mật khẩu cũ.
- dev / qa: DB mới, backend tự sync lại catalog (muốn dữ liệu: [kịch bản C](#3-kịch-bản-c-chỉ-restore-db)).

### A.6. [MAC] Dọn dẹp

```sh
# sửa HostName của khối "Host pokepoke" (và pokepoke-root nếu có) thành <IP-MỚI>
open -e ~/.ssh/config
# xóa dấu vân tay VPS cũ
ssh-keygen -R <IP-CŨ>
# mong đợi "ok"
ssh pokepoke 'echo ok'
```

Giữ VPS cũ khoảng 1 tuần (backend đã dừng) rồi hủy. Cập nhật IP trong [deploy.md §1.1](deploy.md#11-đã-chọn).

---

## 2. Kịch bản B: VPS cũ đã chết (hoặc dựng VPS mới)

Chỉ cần: repo, thư mục secret trên Mac (hoặc bản trong password manager), và bản backup trong `~/pokepoke-backups/`.

### B.1. [MAC] Kiểm đủ nguyên liệu

```sh
# mong đợi "check OK: dev, qa, prod, duckdns". Mất thư mục: tạo lại từ password manager (600) rồi chạy lại
deploy/scripts/secrets/secrets.sh check
# bản backup mới nhất
ls -1 ~/pokepoke-backups/prod-*.db.gz | tail -n 1
```

### B.2. [TRÌNH DUYỆT] Tạo VPS

Như [A.1](#a1-trình-duyệt-tạo-vps-mới).

### B.3. [MAC] Một lệnh

```sh
# bootstrap -> secret -> khóa CI -> DNS -> chứng chỉ -> deploy 3 env -> restore prod (gõ "prod") -> GitHub.
# Hỏi đặt mật khẩu cho deploy (2 lần) và chữ "prod". Bỏ --restore nếu không có dữ liệu cần khôi phục.
deploy/scripts/setup/provision.sh <IP-MỚI> --full-upgrade --restore "$(ls -1 ~/pokepoke-backups/prod-*.db.gz | tail -n 1)"
```

Rồi làm [A.5](#a5-trình-duyệt--điện-thoại-kiểm-app) và [A.6](#a6-mac-dọn-dẹp).

**Mất cả khóa JWT**: `deploy/scripts/secrets/secrets.sh gen-jwt <env>` (xóa giá trị cũ / đặt `JWT_SIGNING_KEYS=CHANGE_ME` trước) rồi chạy lại. Access token cũ chết, app tự refresh, không ai bị đăng xuất.

---

## 3. Kịch bản C: chỉ restore DB

Dùng khi DB một env hỏng / mất, hoặc muốn nạp dữ liệu prod vào dev để thử. VPS đang chạy bình thường. Phạm vi: chỉ DB SQLite (Pokémon và ảnh tự sync lại). Bóng đen quiz cũng không nằm trong backup: job `quiz silhouettes` tự vẽ lại (bảng job ở `/admin`; thiếu ảnh gốc thì lượt sau mới vẽ được). Ảnh thẻ của kho quà cũng vậy: job `reward images` tải lại từ TCGdex, giữ nguyên tên file (cần mạng ra ngoài; TCGdex lỗi thì 10 phút sau thử lại).

### C.1. [MAC] Chọn bản backup

```sh
# xem các bản đang có trên Mac (cũ → mới); lấy tên file muốn dùng
ls -1 ~/pokepoke-backups/
# (tùy chọn) kéo bản mới từ VPS về trước
deploy/scripts/backup/pull-backup.sh
```

### C.2. [MAC] Restore vào một env (khuyên: dev trước)

```sh
# restore.sh <host> <env> <file>: kiểm integrity_check TRƯỚC khi đụng gì, dừng env, giữ DB hiện tại thành pokepoke.db.before-restore,
# xóa WAL/SHM, đặt DB mới (600, owner pokepoke-<env>), start, chạy smoke. Hỏi mật khẩu sudo một lần.
# Mong đợi: "backup OK: users=N" ... "restored dev" ... "smoke OK: https://dev.pokepoke-khang.duckdns.org"
deploy/scripts/backup/restore.sh pokepoke dev ~/pokepoke-backups/prod-<ngày>.db.gz
```

- `prod` thì script hỏi gõ lại chữ `prod`; mọi thứ ghi sau thời điểm backup sẽ mất.
- Dừng nếu: `integrity_check của file backup: ...` (backup hỏng; **chưa đụng gì**: thử bản khác), hoặc `smoke FAILED` (làm C.4).

### C.3. [TRÌNH DUYỆT / điện thoại] Kiểm dữ liệu

Mở app flavor của env vừa restore, đăng nhập **cùng tài khoản Google** đã dùng ở prod: vào đúng user cũ, tab favourite còn đủ. (Nếu restore bản prod vào dev: tài khoản Google phải là Test user của project Google Cloud dev.)

### C.4. [MAC] Quay lại bản trước khi restore (khi cần)

```sh
# đặt lại DB trước lần restore gần nhất (pokepoke.db.before-restore), start, smoke. Lệnh đối xứng của C.2 (prod cũng hỏi xác nhận)
deploy/scripts/backup/restore.sh pokepoke dev --undo
```

Lưu ý: `.before-restore` chỉ giữ **một** bản (ngay trước lần restore gần nhất); restore lần hai ghi đè nó. Xóa khi chắc không cần (nó chứa dữ liệu thật nếu env là prod): `ssh -t pokepoke 'sudo rm -f /var/lib/pokepoke/dev/pokepoke.db.before-restore'`.

### C.5. Bản lệnh tay tương đương (không có Mac / script, hoặc để hiểu từng bước)

Backup prod nằm ở `/var/backups/pokepoke/prod-YYYY-MM-DD.db.gz` trên VPS (giữ 14 ngày) và ở `~/pokepoke-backups/` trên Mac (`deploy/scripts/backup/pull-backup.sh`). Mỗi file là một bản chép nhất quán của SQLite (`.backup`), đã qua `integrity_check`, nén bằng gzip.

**Luôn diễn tập trên `dev` trước**, vì restore thay cả DB. Dữ liệu Pokémon và ảnh không nằm trong luồng này (tự sync / tải lại sau restore).

#### C.5.1. Kiểm bản backup (Mac hoặc VPS, không đụng gì; `restore.sh` tự làm bước này trên VPS)

```sh
# giải nén ra thư mục tạm, không đụng file gốc
tmp=$(mktemp -d) && gunzip -c ~/pokepoke-backups/prod-YYYY-MM-DD.db.gz > "$tmp/check.db"
# toàn vẹn: phải in "ok"
sqlite3 "$tmp/check.db" 'PRAGMA integrity_check;'
# dữ liệu có thật: số user, số session, số favourite
sqlite3 "$tmp/check.db" 'SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM sessions), (SELECT count(*) FROM favourites);'
rm -rf "$tmp"
```

#### C.5.2. Restore vào một env (ví dụ dev; thay `dev` bằng `prod` khi thật sự cần)

**[VPS]** (`ssh pokepoke`), `ENV=dev`, file backup đã nằm ở `/tmp/restore.db.gz` (đưa lên bằng `scp ~/pokepoke-backups/prod-YYYY-MM-DD.db.gz pokepoke:/tmp/restore.db.gz` từ Mac):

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
# 4. đặt DB mới, owner pokepoke-<env>, quyền 600 như DB thường
sudo install -m 600 -o pokepoke-$ENV -g pokepoke-$ENV /tmp/restore.db /var/lib/pokepoke/$ENV/pokepoke.db
rm -f /tmp/restore.db /tmp/restore.db.gz
# 5. chạy lại; migration mới (nếu bản code mới hơn backup) tự chạy khi khởi động
sudo systemctl start pokepoke-backend@$ENV
# 6. kiểm trạng thái và log khởi động (không được có lỗi)
systemctl is-active pokepoke-backend@$ENV
sudo journalctl -u pokepoke-backend@$ENV -n 20 --no-pager
```

**[MAC]** `deploy/scripts/release/smoke.sh "$(deploy/scripts/lib/env-url.sh $ENV)"` phải xanh.

#### C.5.3. Kiểm dữ liệu đã quay lại

- Đăng nhập Google bằng app (flavor trỏ vào env vừa restore) bằng **cùng tài khoản Google** đã dùng ở prod: identity `(google, sub)` nằm trong DB đã restore nên vào đúng user cũ (không tạo user mới), tab favourite còn đủ danh sách.
- Hoặc trên VPS: `sudo -u pokepoke-$ENV sqlite3 /var/lib/pokepoke/$ENV/pokepoke.db 'SELECT count(*) FROM users; SELECT count(*) FROM favourites;'` khớp với C.5.1.

#### C.5.4. Quay lại bản trước khi restore

```sh
sudo systemctl stop pokepoke-backend@$ENV
sudo rm -f /var/lib/pokepoke/$ENV/pokepoke.db-wal /var/lib/pokepoke/$ENV/pokepoke.db-shm
sudo mv /var/lib/pokepoke/$ENV/pokepoke.db.before-restore /var/lib/pokepoke/$ENV/pokepoke.db
sudo chown pokepoke-$ENV:pokepoke-$ENV /var/lib/pokepoke/$ENV/pokepoke.db
sudo systemctl start pokepoke-backend@$ENV
```

Xóa `pokepoke.db.before-restore` khi chắc chắn không cần nữa (nó chứa dữ liệu thật nếu env là prod).

#### C.5.5. Lưu ý

- Restore **prod**: chỉ làm khi DB prod hỏng / mất; dừng backend trước (bước 2), nhớ rằng mọi thứ ghi sau thời điểm backup (tối đa 24 h) sẽ mất, và phiên đăng nhập của user quay về trạng thái lúc backup. Litestream (D15, Phase 2) thu hẹp khoảng mất dữ liệu còn vài giây.
- Không bao giờ chép file `.db` đang chạy bằng `cp` (có thể hỏng vì WAL); luôn dùng `sqlite3 ... ".backup"` như `deploy/scripts/vps/backup-prod.sh`.

---

## 4. Backup tự động ra Mac (launchd)

VPS backup prod mỗi ngày 03:00 UTC (cron, đã cài bởi `bootstrap.sh`), giữ 14 ngày. Để có bản **ngoài VPS** (VPS không có snapshot), Mac tự chạy `deploy/scripts/backup/pull-backup.sh` mỗi ngày bằng **launchd** (bộ lập lịch của macOS, thay cho cron).

### 4.1. [MAC] Điều kiện

```sh
# khóa SSH phải dùng được KHÔNG hỏi gì khi chạy nền: mong đợi in "ok" ngay, không hỏi passphrase
ssh -o BatchMode=yes pokepoke 'echo ok'
# nếu hỏi passphrase / báo lỗi: nạp khóa vào keychain một lần rồi thử lại (cần ~/.ssh/config có "AddKeysToAgent yes" và "UseKeychain yes")
ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps
# kéo thử bằng tay một lần: mong đợi "latest prod-<ngày>.db.gz OK (integrity_check ok, users: N)"
deploy/scripts/backup/pull-backup.sh
```

### 4.2. [MAC] Cài

```sh
# thay đường dẫn trong mẫu plist (deploy/config/launchd/com.pokepoke.pull-backup.plist) bằng đường dẫn repo + HOME của bạn, chép vào ~/Library/LaunchAgents,
# nạp vào launchd (launchctl bootstrap) và chạy thử ngay một lần (launchctl kickstart). Mong đợi: "đã cài."
deploy/scripts/backup/launchd-install.sh
# sau ~1 phút: job đã nạp, "last exit code = 0", và 10 dòng cuối log có "pull-backup: latest ... OK"
deploy/scripts/backup/launchd-install.sh --status
```

Chạy lúc nào: **mỗi ngày 12:00 giờ máy** (= 05:00 UTC nếu Mac ở giờ Việt Nam, sau khi VPS backup lúc 03:00 UTC); thêm một lần ngay khi Mac **đăng nhập** (`RunAtLoad`). Log: `~/Library/Logs/pokepoke-pull-backup.log`. Bản backup: `~/pokepoke-backups/` (quyền 700).

Lỗi (không kéo được, file hỏng, hoặc bản mới nhất cũ hơn 2 ngày = cron VPS hỏng) → script thoát mã ≠ 0 và macOS hiện **thông báo** "Poke Poke backup: pull-backup lỗi"; chi tiết trong log.

### 4.3. [MAC] Gỡ / kiểm tra / cài lại

```sh
# gỡ job (bản backup đã kéo về được giữ nguyên)
deploy/scripts/backup/launchd-install.sh --uninstall
# xem trạng thái + log
deploy/scripts/backup/launchd-install.sh --status
# cài lại (sau khi đổi vị trí repo, hoặc cập nhật mẫu plist): chạy lại lệnh cài ở 4.2
deploy/scripts/backup/launchd-install.sh
# chạy ngay không đợi lịch (job đã cài)
launchctl kickstart -k gui/$(id -u)/com.pokepoke.pull-backup
```

Lưu ý: nếu repo nằm trong `~/Documents`, `~/Desktop` hay `~/Downloads`, macOS có thể chặn job nền đọc script ("Operation not permitted" trong log). Cách xử lý: để repo ở thư mục khác (repo hiện ở `~/qualgo-macbook/...` thì ổn), hoặc cấp quyền **Full Disk Access** cho `/bin/bash` trong System Settings → Privacy & Security.

---

## 5. Secret trên Mac

Script: [`deploy/scripts/secrets/secrets.sh`](../../deploy/scripts/secrets/secrets.sh); thiết kế: [deploy.md §9a.3](deploy.md#9a3-secret-từ-file-trên-mac-d21). Không lệnh nào in giá trị secret. `install` / `pull` hỏi mật khẩu sudo của `deploy` một lần.

### 5.1. Chuyển một lần từ VPS đang chạy (D21)

```sh
# [MAC] kéo /etc/pokepoke/*.env và *-fcm.json đang chạy về configs/credentials/pokepoke/ (600), rồi tự check.
# Từ chối ghi đè file đã có (--force nếu chắc bản trên VPS mới đúng)
deploy/scripts/secrets/secrets.sh pull pokepoke
# [MAC] tạo duckdns.env từ mẫu (các file đã kéo về được giữ nguyên), rồi điền (mục 7)
deploy/scripts/secrets/secrets.sh init
open -e configs/credentials/pokepoke/duckdns.env
# [MAC] mong đợi "check OK: dev, qa, prod, duckdns"
deploy/scripts/secrets/secrets.sh check
# [MAC] cài lại đúng nội dung đó: mong đợi CẢ 6 file "không đổi" (chứng minh bản trên Mac khớp VPS)
deploy/scripts/secrets/secrets.sh install pokepoke
```

Xong: cất cả thư mục vào password manager.

Dựng từ con số không (không có VPS để pull): `secrets.sh init`, điền `GOOGLE_CLIENT_IDS`, chép 3 file FCM (`chmod 600`), `secrets.sh gen-jwt <env>`, `secrets.sh gen-admin <env>`, `secrets.sh check`.

### 5.2. Xoay khóa JWT

Khóa **đầu tiên** trong `JWT_SIGNING_KEYS` dùng để ký, mọi khóa trong danh sách đều kiểm được. Ví dụ prod:

```sh
# [MAC] thêm khóa mới lên đầu (giữ khóa cũ) trong prod/backend.env trên Mac, rồi cài + restart prod
deploy/scripts/secrets/secrets.sh gen-jwt prod --rotate
deploy/scripts/secrets/secrets.sh install pokepoke prod --restart
# [MAC] ĐỢI >= 16 phút (mọi access token ký bằng khóa cũ đã hết hạn) rồi mới bỏ khóa cũ và cài lại
deploy/scripts/secrets/secrets.sh gen-jwt prod --prune
deploy/scripts/secrets/secrets.sh install pokepoke prod --restart
```

Mong đợi mỗi lần `install`: `prod.env: đổi`, `prod: đã restart, /health/ready OK`. Cập nhật bản trong password manager.

**Nghi lộ khóa** (ai có khóa đều tự ký được access token cho bất kỳ user nào): bỏ khóa cũ ngay, không đợi: `gen-jwt prod --rotate`, `gen-jwt prod --prune`, `install pokepoke prod --restart`. Access token cũ chết, app tự refresh, **không ai bị đăng xuất**. Nghi lộ cả env file / VPS: đổi cả FCM, mật khẩu `/admin`, và xem lại VPS.

### 5.3. Đổi mật khẩu `/admin`

```sh
# [MAC] hỏi mật khẩu mới 2 lần (không hiện), ghi bcrypt vào qa/backend.env, rồi cài + restart qa
deploy/scripts/secrets/secrets.sh gen-admin qa
deploy/scripts/secrets/secrets.sh install pokepoke qa --restart
```

Tắt `/admin` của một env: xóa dòng `ADMIN_PASSWORD_HASH` rồi `install --restart`.

### 5.4. Đổi biến khác / key FCM

Sửa file trên Mac (`open -e configs/credentials/pokepoke/dev/backend.env`, comment ở dòng riêng) hoặc chép đè `dev/fcm.json` (`chmod 600`), rồi `deploy/scripts/secrets/secrets.sh install pokepoke dev --restart`. **Đừng sửa thẳng trên VPS**: lần `install` sau sẽ ghi đè.

### 5.5. Bắt buộc app cập nhật (đổi API không tương thích)

Sửa trên web, **không cần restart, không cần SSH**. Mỗi env có giá trị riêng trong DB của nó: thử ở dev trước. Quy trình khuyến nghị:

1. Phát hành bản app mới lên store (bản đó phải gửi header phiên bản, api.md §12).
2. Mở `https://<tên miền của env>/admin` → tab **App** → nền tảng tương ứng → đặt **Latest version** và **Update URL** → **Review change** → **Confirm**. App chỉ hiện banner mời cập nhật.
3. Sau này, khi đa số thiết bị đã cập nhật (tab **Devices**) và API đổi không tương thích: đặt **Minimum version** → **Review change**, xem số thiết bị sẽ bị chặn → **Confirm**.

Kiểm: `curl 'https://dev.pokepoke-khang.duckdns.org/v1/app-config?platform=android'` (app / proxy có thể còn giữ câu trả lời cũ tới 5 phút). Gỡ chặn: đặt Minimum version về `0.0.0`. Trang App giữ 10 thay đổi gần nhất (ai, lúc nào, cũ → mới).

Giá trị nằm trong DB nên đi theo backup: restore DB của env này sang env khác ([Kịch bản C](#3-kịch-bản-c-chỉ-restore-db)) mang theo cả cổng phiên bản, restore xong nên mở tab App kiểm lại.

### 5.6. Bật / tắt tính năng

`https://<tên miền của env>/admin` → tab **Features** → chọn cờ → bật **Switched on**, chọn nền tảng, phiên bản tối thiểu, tỉ lệ mở → **Review change** → **Confirm**. Có hiệu lực ngay, không restart. Cờ chưa lưu lần nào là tắt. Thử riêng cho mình: để tỉ lệ `0`, thêm đúng email tài khoản ở "Add a user by exact email" (cờ vẫn phải bật). Kiểm: `curl -H 'X-App-Platform: android' -H 'X-App-Version: 9.9.9' https://dev.pokepoke-khang.duckdns.org/v1/features` (khách không có `X-Installation-Id` chỉ thấy cờ mở 100 %).

### 5.7. Sự kiện

Bật cờ `event_tracking` ở tab **Features** (mục 5.6) thì app mới gửi được sự kiện; sự kiện server (đăng ký, đăng nhập) ghi kể cả khi cờ tắt. Xem ở tab **Events**: số lượng theo tên và 100 sự kiện mới nhất. Sự kiện cũ hơn 90 ngày tự xóa (job dọn hằng ngày).

### 5.8. Thêm quiz

Quiz nằm trong DB của từng env, nên phải tạo riêng ở dev, qa, prod. Cần có ảnh đã tải (tab **Overview**, job `image cache`).

1. `https://<tên miền của env>/admin` → tab **Quizzes**.
2. Tạo hàng loạt: ở **Many quizzes** nhập số lượng (tối đa 50) hoặc dán tên / số Pokédex → **Review creation** → **Confirm**. Quiz được tạo ở trạng thái tắt; Pokémon không vẽ được được liệt kê cùng lý do. Tạo một quiz: ở **One quiz** nhập Pokémon → **Suggest wrong names** → sửa nếu muốn → **Review quiz** → **Confirm**.
3. Duyệt: lọc **Waiting for review**, so bóng đen với đáp án; bấm số quiz để xem ảnh lớn.
4. **Tick all on this page** (hoặc tích từng quiz), bỏ tích quiz xấu → **Switch on ticked** → **Confirm**. Quiz xấu: tích → **Switch off ticked**.
5. Người chơi chỉ thấy quiz khi cờ `quiz` bật (mục 5.6).

Quiz không sửa được: sai thì tắt rồi tạo quiz khác.

### 5.9. Thử chatbot

`/admin/chatbot`: gõ một câu ở **Try a sentence** để xem server hiểu thế nào (không trừ credit, không lưu). Bảng **Messages by intent** cho biết nhiều câu rơi vào `notUnderstood` / `outOfScope` không; muốn thêm mẫu câu thì sửa `internal/feature/chatbot/rules.json` và deploy. App chỉ dùng được khi cờ `chatbot` bật (mục 5.6).

### 5.10. Thêm quà vào kho

Làm trên **từng env** riêng (quà là dữ liệu trong DB của env đó). Không cần SSH, không cần sửa gì trên VPS; backend tự gọi `api.tcgdex.net` / `assets.tcgdex.net` (HTTPS ra ngoài).

1. **[TRÌNH DUYỆT]** Mở `https://<tên miền của env>/admin/rewards`, tìm thẻ theo tên tiếng Anh (vd. `charizard`), bấm **Choose**.
2. Kiểm tên, độ hiếm (gợi ý theo TCGdex, đổi được), giá (gợi ý 100 / 300 / 500), số lượng → **Review reward** → **Confirm**. Quà được tạo ở trạng thái **tắt**.
3. Xem ảnh ở trang quà → **Switch on** → **Confirm**.
4. Thêm / bớt kho: chọn **Add** / **Remove** và số lượng (không nhập số tồn mới). Không xóa được quà, chỉ tắt; người đã đổi vẫn giữ thẻ.
5. App chỉ thấy kho quà (giỏ, đổi quà) khi cờ `rewards` bật ở `/admin/features`; bộ sưu tập theo cờ `collection`. Đơn đã đổi xem ở `/admin/rewards`.

Báo "TCGdex could not be reached": chưa có gì được tạo, thử lại sau; chi tiết ở `/admin/logs`. Hình thẻ thuộc The Pokémon Company: chỉ dùng cho bản thử (idea-rewards.md).

### 5.11. Thẻ ảo (thanh toán giả lập)

Không có tiền thật. `https://<tên miền của env>/admin/cards`: 8 thẻ có sẵn sau khi deploy (không phải làm gì thêm), kèm số thẻ, tên, hạn, CVV, mã OTP để nhập lúc thử thanh toán. Bấm số thẻ để xem lịch sử. Hết tiền: **Top up**; muốn về như ban đầu: **Set back to the initial balance** (thêm một dòng, lịch sử giữ nguyên). Restart / deploy không đổi số dư.

**Thử nạp credit** (cần cờ `topup` bật cho tài khoản thử ở `/admin/features`): trong app bấm mua gói nạp → trang `/pay/...` mở trong trình duyệt → **Chọn thẻ thử**, bấm một thẻ (form tự điền, mã OTP cũng vậy) → **Thanh toán** → đóng trang. Prod không có nút này. Trang trả tiền không cần đăng nhập, link sống 15 phút. Job `payments` (trang Overview) hoàn tất thẻ chậm và đóng thanh toán quá hạn.

**Một lần sau khi merge B35, trước khi bật `topup`**: cập nhật cấu hình Caddy (che mã trang trả tiền khỏi log; CI không deploy Caddy):

```bash
# [MAC] trong repo backend, main mới nhất; hỏi mật khẩu sudo của VPS
git switch main && git pull --ff-only
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to bootstrap --dry-run   # chỉ xem: phải báo đổi "Caddy site pokepoke"
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to bootstrap
```

Kiểm: `curl -s -o /dev/null -w '%{http_code}\n' https://dev.pokepoke-khang.duckdns.org/pay/thu-log` → `404`; `ssh -t pokepoke 'sudo grep -c thu-log /var/log/caddy/pokepoke-dev.access.log'` → `0`.

### 5.12. Giao dịch và hoàn tiền (thanh toán giả lập)

`https://<tên miền của env>/admin/transactions`: mọi lần thu tiền (kể cả thất bại) và hoàn tiền, mới nhất trước. Lọc theo trạng thái, hoặc nhập đúng email của một tài khoản. Không cần làm gì trên VPS.

Hoàn tiền (trên **[TRÌNH DUYỆT]**): bấm thời điểm của giao dịch → **Review refund** → **Confirm refund**. Toàn bộ số tiền về đúng thẻ đã trả, credit đã bán bị trừ lại, thêm một dòng mới; **không hoàn tác được**. Không hoàn được khi: giao dịch thất bại, đã hoàn, số dư credit của user nhỏ hơn số đã bán (trang báo số dư và số cần), hoặc tài khoản đã xóa.

### 5.13. Gói và tài khoản test (thanh toán giả lập)

`https://<tên miền của env>/admin/subscriptions`: danh sách gói, lọc theo trạng thái / gói / tài khoản test; mở một tài khoản bằng đúng email. Không phải làm gì trên VPS (migration tự chạy khi deploy). Job `subscriptions` ở trang Overview.

**Thử trọn vòng đời trong khoảng 20 phút** (cần cờ `subscription` bật cho tài khoản thử ở `/admin/features`):

1. **[TRÌNH DUYỆT]** `/admin/subscriptions` → **Open account** (email của tài khoản thử) → **Review: mark as test account** → **Confirm**. Đánh dấu **trước khi mua**.
2. Trong app mua gói tháng (hoặc gọi `POST /v1/payments/orders` với `"productId":"monthly"`), trả bằng thẻ `9999 0000 0000 0103`.
3. Cứ 3 phút gói gia hạn một lần (xem ở trang này và `/admin/transactions`); sau 6 lần thành `canceled`, 3 phút sau `expired` (tổng khoảng 21 phút). Gói năm: 10 phút một kỳ.
4. Thử gia hạn lỗi: mua bằng thẻ `9999 0000 0000 0707` (gia hạn bị từ chối) → sau 3 phút `past_due`, 1 phút sau `expired`. Trong 1 phút đó mua lại cùng gói bằng thẻ `...0103` để đổi thẻ.

Xong thì **Review: make a normal account**. Gói đang chạy giữ hạn hiện tại.

### 5.14. Quyền lợi gói và giao diện

Không có trang admin riêng và không phải làm gì trên VPS (migration tự chạy khi deploy). Bật cờ `appearance` ở `/admin/features` để app đổi được khung / giao diện / icon (đọc thì không cần cờ). Quyền lợi (giảm giá kho quà, lượt thử lại quiz) theo gói, không theo cờ: thử bằng tài khoản test (5.13), mua gói rồi xem `GET /v1/me/appearance`, `GET /v1/rewards`, quiz mới; gói hết thì tất cả về như không có gói.

### 5.15. Hành trình user

`https://<tên miền của env>/admin/journeys`: **Flow** (user đi đâu sau / trước một bước), **Funnel** (3 phễu có sẵn hoặc tự chọn 2–6 bước), **One user** (nhập đúng email: hồ sơ + dòng thời gian). Ngày tính theo giờ VN. Không phải làm gì trên VPS (migration `018` tự chạy khi deploy).

Thử bằng dữ liệu giả (chỉ **local / dev**): cuối trang **Demo data** → chọn số tài khoản → **Review demo data** → **Confirm** (1.000 tài khoản ≈ 55.000 sự kiện, vài giây). Xóa: **Review removal** → **Confirm**. Tài khoản giả không đăng nhập được, không nhận push, không tính ở trang khác. Đừng `restore.sh` một DB dev vào qa / prod (ở đó không có nút xóa).

### 5.16. Nhóm user

`https://<tên miền của env>/admin/segments`: **New segment** → đặt tên, chọn loại ở ô **Add** → **Add condition** (hoặc **Add group** để lồng VÀ / HOẶC) → **Count** (đếm, chưa lưu) → **Review and save** → **Confirm**. Mở một nhóm để sửa, **Duplicate**, **Review deletion**. Cũng tạo được từ `/admin/journeys` → Funnel → **make segment**. Không phải làm gì trên VPS (migration `019` tự chạy khi deploy).

"Can receive a push" hiện là: tài khoản thật có máy Android đang bật thông báo (chưa gửi push riêng từng user; B42 mới đăng ký token). Thử bằng dữ liệu giả (5.15): số giả hiện ở ô **Demo accounts** riêng.

### 5.17. Chiến dịch (in-app và push)

`https://<tên miền của env>/admin/campaigns`. Không phải làm gì trên VPS (migration `020`, `021` tự chạy khi deploy; push dùng chung khóa FCM của push Pokémon).

1. Bật cờ `inapp_message` ở `/admin/features` (hoặc thêm tài khoản test vào cờ).
2. **New campaign** → điền → **Review** → **Confirm** (đang là `draft`, chưa gửi gì).
3. **Preview** (giá trị mẫu hoặc của một tài khoản test) và **Test** (gửi thử cho tài khoản test; tài khoản đánh dấu ở `/admin/subscriptions`, 5.13).
4. **Start**. Job chạy mỗi 30 giây; tài khoản test chờ ngắn 60 lần (30 phút → 30 giây).
5. Kênh **Push** (Android): người nhận phải đăng nhập trên app bản có đăng ký token (T56) và bật thông báo; số máy đã đăng ký ghi cạnh nút **New campaign**. Giờ yên lặng 22:00–08:00, tin khuyến khích tối đa 2 / ngày, 5 / tuần (tài khoản test không bị giờ yên lặng). Job `campaign push` báo lỗi ở Overview = FCM từ chối (khóa / project), tin được giữ lại.
6. **Report** (ở dòng chiến dịch): người đủ điều kiện, giao tin, chuyển đổi 24 giờ so với đối chứng. Chỉ đáng tin khi đã qua 24 giờ và mỗi nhóm ≥ 100 người; sự kiện bị xóa sau 90 ngày nên lần gửi cũ hơn không còn được đo.
7. Sự cố: **Stop all** (đầu trang) hủy mọi tin đang chờ và dừng mọi chiến dịch tới khi **Release**.

---

## 6. CI/CD: cài lần đầu, release, deploy lại / rollback, xoay khóa CI

Thiết kế và quy tắc: [deploy.md §9a](deploy.md#9a-phase-1f-deploy-tự-động-d16--dựng-vps-một-lệnh-d21). Hằng ngày: merge PR vào `main` là dev tự deploy, không phải gõ gì.

### 6.1. Cài lần đầu (một lần cho mỗi repo / VPS)

```sh
# [MAC] xem trước việc bootstrap sẽ làm trên VPS (không đổi gì; hỏi mật khẩu sudo)
deploy/scripts/setup/provision.sh pokepoke --dry-run
# [MAC] cài user ci-deploy, pokepoke-release, pokepoke-ci-gate, sudoers
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to bootstrap
# [MAC] sinh 3 khóa CI + cài authorized_keys lên VPS
deploy/scripts/ci/ci-keys.sh pokepoke
# [MAC] tạo nhánh release, Environment dev / qa / prod, ruleset
deploy/scripts/ci/github-setup.sh
# [MAC] đặt secret CI_SSH_KEY, SSH_KNOWN_HOSTS và biến SSH_HOST
deploy/scripts/ci/ci-keys.sh pokepoke --github
```

Token trong `configs/credentials/.env` cần quyền Administration, Contents, Secrets, Variables, Environments; `gh` lỗi (vd. 403) thì script in / ghi cách làm tay trên giao diện web. Đổi VPS không phải làm gì thêm: `provision.sh` tự cài khóa CI (bước `ci-keys`) và cập nhật `SSH_KNOWN_HOSTS` / `SSH_HOST` (bước `github`).

### 6.2. Release lên qa / prod

1. **[TRÌNH DUYỆT]** Đưa code cần release: PR `main` → `release`, check `release-plan` báo "PR code: merge không deploy", merge (merge commit).
2. **[TRÌNH DUYỆT]** Trên GitHub chọn nhánh `release`, mở file `VERSION`, sửa thành `X.Y.Z` (lớn hơn tag mới nhất; lần đầu `1.0.0`), chọn "Create a new branch" tên `bump/vX.Y.Z`, tạo PR vào **`release`** (kiểm ô base, mặc định GitHub chọn `main`), tiêu đề `Release vX.Y.Z`. PR chỉ được sửa đúng file này.
3. Check `release-plan` phải báo "PR bump: merge sẽ release vX.Y.Z". Đỏ thì đọc lý do, không merge.
4. Merge. Actions `release`: kiểm tra → build → tag + GitHub Release → deploy qa + smoke → dừng chờ.
5. Thử trên qa xong: Actions → lần chạy đó → **Review deployments** → `prod` → Approve. Prod nhận đúng binary đã chạy ở qa. Không duyệt thì Reject.

Smoke đỏ ở env nào thì env đó tự quay về bản trước và lần chạy đỏ. Lỗi do code: sửa qua `main` → `release` → bump version mới. Lỗi tạm (mạng): **Re-run failed jobs**.

### 6.3. Deploy lại / rollback bằng Actions

**[TRÌNH DUYỆT]** Actions → `redeploy` → **Run workflow**. "Use workflow from": `main` cho env `dev`, `release` cho `qa` / `prod`. Chọn env, action:

- `rollback`: hoán đổi `current` ↔ `previous` (chạy lần nữa = tiến lên lại), rồi smoke.
- `activate` + `version`: chạy một bản **đã có trên VPS** (vd. `v1.0.0` hoặc `<sha>` xem ở dashboard; VPS chỉ giữ 5 bản + bản đang dùng), rồi smoke, đỏ thì tự rollback.
- `simulate_smoke_failure` (chỉ dev + activate): giả lập smoke đỏ để diễn tập tự rollback.

`prod` vẫn phải Approve. Actions hỏng thì dùng `deploy/scripts/release/deploy.sh <env> [<version> | --rollback]` như trước (hỏi mật khẩu sudo). Lần chạy prod đang chờ duyệt giữ hàng đợi của prod: Reject / Cancel nó nếu cần rollback gấp.

### 6.4. Xoay / thu hồi khóa CI

```sh
# [MAC] định kỳ hoặc nghi lộ: sinh lại cả 3 khóa, cài lên VPS (khóa cũ hết hiệu lực ngay) và cập nhật secret GitHub
deploy/scripts/ci/ci-keys.sh pokepoke --rotate --github
```

Khóa riêng nằm ở `configs/credentials/pokepoke/ci/` (gitignore). Nghi lộ: ngoài xoay khóa, xem `journalctl -t pokepoke-ci-gate` và `ls -l /opt/pokepoke/releases` trên VPS tìm bản lạ.

---

## 7. DuckDNS

`configs/credentials/pokepoke/duckdns.env` có hai biến (mẫu: `deploy/config/env/duckdns.env.example`):

- `DUCKDNS_TOKEN`: token ở đầu trang https://www.duckdns.org sau khi đăng nhập.
- `DUCKDNS_DOMAINS`: tên con cách nhau bằng dấu phẩy, không có `.duckdns.org`; **mọi** tên miền đang trỏ về VPS này, kể cả app khác (`hanzi-khang`). Với Poke Poke chỉ khai `pokepoke-khang`: `dev.` / `qa.` là tên con, DuckDNS tự trả cùng IP (deploy.md §2). Đổi tên miền: sửa `env-url.sh` + Caddy + file env mẫu, rồi `deploy/scripts/secrets/secrets.sh set-urls`.

```sh
# [MAC] trỏ tất cả tên miền về IP, chờ 8.8.8.8 và 1.1.1.1 thấy IP mới (tối đa 10 phút). --dry-run: chỉ in; --no-wait: không chờ
deploy/scripts/setup/duckdns.sh <IP>
```

Token đi vào `curl` qua stdin, không lên dòng lệnh / log.

---

## 8. Giám sát

Hai dịch vụ free, cảnh báo gửi từ phía họ (thiết kế: [deploy.md §9a.5](deploy.md#9a5-d17-giám-sát)).

### 8.1. [TRÌNH DUYỆT] healthchecks.io (làm một lần)

1. https://healthchecks.io → **Sign Up** bằng email (nhận link đăng nhập trong hộp thư). Gói Hobbyist miễn phí.
2. Trong project, **Add Check** ba lần, đặt tên và lịch (**Schedule** dạng Simple):

   | Tên | Period | Grace |
   |---|---|---|
   | `backup` | 1 day | 2 hours |
   | `vps-health` | 15 minutes | 30 minutes |
   | `mac-backup` | 1 day | 1 day |

3. **Integrations**: email đăng ký đã có sẵn. Muốn Telegram: **Integrations → Add Integration → Telegram**, làm theo hướng dẫn (mở bot của Healthchecks, gửi `/start`, bấm link bot trả về, chọn project). Kiểm mỗi check đã bật tích hợp đó.
4. Mỗi check có một **ping URL**. URL là bí mật: chỉ dán vào file ở 8.2.

### 8.2. [MAC] Đưa URL lên VPS

```sh
# tạo configs/credentials/pokepoke/monitoring.env (file đã có thì giữ nguyên)
deploy/scripts/secrets/secrets.sh init
# dán 3 URL vào 3 dòng HC_..., lưu lại
open -e configs/credentials/pokepoke/monitoring.env
# mong đợi "check OK: ..."
deploy/scripts/secrets/secrets.sh check
# cài vps-health + timer + giới hạn journald + monitoring.env (xem trước bằng --dry-run)
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to secrets
```

`mac-backup` không cần cài: job launchd có sẵn đọc thẳng file trên Mac. Chạy ngay: `launchctl kickstart -k gui/$(id -u)/com.pokepoke.pull-backup`.

### 8.3. [TRÌNH DUYỆT] UptimeRobot (làm một lần)

1. https://uptimerobot.com → đăng ký gói Free.
2. **Add New Monitor**: type **Keyword**, URL `https://pokepoke-khang.duckdns.org/health/ready`, keyword `"status":"ok"` (kể cả dấu nháy kép), báo down khi keyword **không** có (Keyword not exists), interval **5 minutes**, alert contact = email của bạn. Tùy chọn thêm `qa.` / `dev.`.
3. Cảnh báo hết hạn chứng chỉ: bật nếu gói của bạn cho phép (có thể chỉ có ở gói trả phí). Không có cũng được: `vps-health` đã báo khi còn dưới 14 ngày.
4. Telegram (tùy chọn): mục **Integrations**, nếu gói cho phép.
5. Thử cảnh báo: thêm một monitor tạm cùng URL với keyword `khong-co-that` → phải nhận email "Down" → xóa monitor tạm.

### 8.4. Cảnh báo nghĩa là gì, làm gì

| Cảnh báo | Nghĩa | Làm gì |
|---|---|---|
| UptimeRobot prod **Down** | Internet không gọi được prod | `deploy/scripts/release/smoke.sh https://pokepoke-khang.duckdns.org`; `ssh pokepoke 'systemctl is-active pokepoke-backend@prod caddy'`; `ssh pokepoke` không vào được → console nhà cung cấp |
| `backup` **fail** | script backup lỗi ở bước ghi trong nội dung ping | `ssh pokepoke 'tail -n 20 /var/log/pokepoke-backup.log'`; chạy lại `ssh -t pokepoke 'sudo /usr/local/bin/pokepoke-backup'` |
| `backup` **down** (không ping) | cron không chạy / VPS tắt | `ssh pokepoke 'systemctl is-active cron; cat /etc/cron.d/pokepoke-backup'` |
| `vps-health`: `đĩa / đã dùng` | đĩa > 80% | `ssh pokepoke 'df -h /; du -sh /var/backups/pokepoke /opt/pokepoke/releases /srv/pokepoke'` |
| `vps-health`: `swap đang dùng` | thiếu RAM | `ssh pokepoke 'free -h; ps aux --sort=-rss \| head'` |
| `vps-health`: `chứng chỉ TLS` | Caddy không gia hạn được | `ssh -t pokepoke 'sudo journalctl -u caddy -n 50'`; DNS và cổng 80 |
| `vps-health`: `cần reboot` | có kernel / thư viện mới | chọn lúc vắng: `ssh -t pokepoke 'sudo reboot'` (ngưng khoảng 1 phút, service tự lên) |
| `vps-health`: `không active` / `/health/ready` | backend một env chết | `ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@<env> -n 50'` |
| `vps-health` **down** (không ping) | VPS chết hoặc timer ngừng | `ssh pokepoke 'systemctl list-timers pokepoke-vps-health.timer'` |
| `mac-backup` **fail** / **down** | Mac không kéo được backup, hoặc Mac tắt lâu | `deploy/scripts/backup/launchd-install.sh --status` |

Kiểm tay / diễn tập: `ssh -t pokepoke 'sudo pokepoke-vps-health'` (in kết quả và ping); thêm `--simulate-fail` để nhận cảnh báo thử, chạy lại không có cờ để check xanh lại. Timer chạy 15 phút một lần nên lỗi giả cũng tự hết ở lần sau. Log: `journalctl -u pokepoke-vps-health`.

---

## 9. Mỗi env một user (D23)

dev / qa / prod chạy bằng `pokepoke-dev` / `pokepoke-qa` / `pokepoke-prod` (deploy.md §5). Máy mới: `bootstrap.sh` tạo sẵn, không cần làm gì thêm. Máy đang chạy chung user `pokepoke`: chuyển một lần.

### 9.1. [MAC] Chuyển

```sh
# xem trước (không đổi gì; hỏi mật khẩu sudo): 3 dòng "change: tạo user ...", 3 dòng "change: chuyển <env> ..."
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to bootstrap --dry-run
# chạy thật: từng env dừng vài giây. Mong đợi 3 dòng "ok: <env> chạy bằng pokepoke-<env>, /health/ready 200"
deploy/scripts/setup/provision.sh pokepoke --from bootstrap --to bootstrap
```

Một env không lên được bằng user mới: script **tự trả env đó về `pokepoke`**, không đụng env sau, và thoát lỗi. Dừng lại, xem log (`ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@<env> -n 50 --no-pager'`). Sửa xong chạy lại đúng lệnh trên (env đã chuyển được bỏ qua). Bị ngắt giữa chừng (mất mạng) cũng chạy lại lệnh đó.

### 9.2. Kiểm

```sh
# 3 user khác nhau
ssh pokepoke 'ps -o user:32= -C pokepoke-backend'
# mong đợi "Permission denied": user dev không đọc được DB prod
ssh -t pokepoke 'sudo -u pokepoke-dev cat /var/lib/pokepoke/prod/pokepoke.db'
```

### 9.3. Quay lại user chung (chỉ khi cần)

Đổi binary (rollback release) không liên quan: chỉ quyền file đổi, bản cũ chạy bình thường. Muốn bỏ việc tách user:

**[VPS]** (`ssh pokepoke`); làm từng env, ví dụ `ENV=dev`:

```sh
ENV=dev
sudo systemctl stop pokepoke-backend@$ENV
# drop-in ghi đè User / Group của unit
sudo mkdir -p /etc/systemd/system/pokepoke-backend@$ENV.service.d
printf '[Service]\nUser=pokepoke\nGroup=pokepoke\n' | sudo tee /etc/systemd/system/pokepoke-backend@$ENV.service.d/10-legacy-user.conf
sudo chown -R pokepoke:pokepoke /var/lib/pokepoke/$ENV /srv/pokepoke/$ENV/images
sudo chmod 700 /var/lib/pokepoke/$ENV
sudo systemctl daemon-reload
sudo systemctl start pokepoke-backend@$ENV
systemctl is-active pokepoke-backend@$ENV
```

`pokepoke-backup` và `restore.sh` tự theo chủ thư mục DB, không cần sửa. **Lần chạy `bootstrap.sh` sau sẽ chuyển lại** sang user riêng; muốn giữ lâu dài thì phải revert D23 trong repo.

User `pokepoke` cũ không còn process / file nào sau khi chuyển cả 3 env và chạy ổn một thời gian: xóa được bằng `sudo userdel pokepoke` (sau đó mục 9.3 cần `sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin pokepoke` trước).

---

## Giải thích cách hoạt động

Phần này dành cho người không làm vận hành: mỗi script làm gì, vì sao làm như vậy.

### 6.1. `bootstrap.sh`: "làm cho máy đúng", chạy bao nhiêu lần cũng được

Script chạy **trên VPS**, bằng root. Nó không "cài đặt" theo kiểu chạy một lần, mà **mô tả máy phải trông như thế nào** rồi so với thực tế:

- Với mỗi mục (gói đã cài? user `deploy` có chưa? thư mục `/var/lib/pokepoke/prod` đúng chủ và quyền chưa? unit systemd giống file trong repo chưa? cron backup đúng chưa?), script **kiểm trước**. Đúng rồi → in `ok: ...` và không làm gì. Chưa đúng → in `change: ...` và sửa đúng chỗ đó.
- Tính chất này gọi là **idempotent**: chạy lại không hỏng gì, và trên máy đã đúng thì "không có gì để đổi". Vì vậy dùng được cả cho máy mới trắng lẫn máy đang chạy (để kiểm).
- `--dry-run` = chỉ kiểm, in ra những gì **sẽ** đổi, không đổi gì. Rất hợp để kiểm máy hiện tại.
- Các an toàn có chủ đích: chỉ **thêm** luật tường lửa còn thiếu (không xóa luật nào); không đụng file Caddy của app khác (như `hanzi.caddy`); chỉ khóa đăng nhập root bằng mật khẩu **sau khi** chắc `deploy` có khóa SSH + mật khẩu sudo, và kiểm `sshd -t` (kiểm cú pháp cấu hình) **trước** khi restart ssh, có lỗi thì hoàn nguyên; sửa Caddy thì `caddy validate` trước khi reload, lỗi thì hoàn nguyên; **không bao giờ đọc / in / sinh secret**, chỉ kiểm file có mặt và quyền root 600.
- Vì sao dặn "giữ phiên SSH cũ": restart `sshd` có thể làm bạn không vào lại được nếu sai cấu hình. Phiên đang mở không bị ngắt, nên là đường lui.

### 6.2. `provision.sh`: người điều phối trên Mac

Nối các bước thành một lệnh: `preflight` (secret, công cụ, git sạch trên `main`) → `bootstrap` → `secrets` → `ci-keys` → `dns` → `certs` → `deploy` → `restore` (chỉ khi `--restore`) → `github`. Dừng ở lỗi đầu tiên và in đúng lệnh **chạy lại từ bước đó**; `--from` / `--to` để chạy một đoạn; `--dry-run` chỉ kiểm (bootstrap dry-run + so secret). Chạy lại trên máy đang chạy là an toàn.

Mật khẩu sudo chỉ hỏi một lần: máy trắng thì đặt mật khẩu mới (bootstrap đặt cho `deploy` qua stdin), máy đã dựng thì gõ mật khẩu hiện có. Script giữ nó trong bộ nhớ và đưa cho script con qua một "ống" (file descriptor), rồi thành dòng đầu tiên của stdin cho `sudo -S`: không nằm trên dòng lệnh, biến môi trường, file hay log.

### 6.3. Secret đi lên VPS thế nào

`secrets.sh install` mở **một** phiên ssh, gửi qua đường ống: dòng mật khẩu sudo, rồi nội dung các file. Trên VPS (bằng root) script ghi file tạm ngay trong `/etc/pokepoke/` (không bao giờ `/tmp`), chỉ đổi tên thành file thật khi đã nhận **đủ** (mất mạng giữa chừng thì không có gì đổi), quyền root 600, và chỉ in tên file `đổi` / `không đổi`.

### 6.4. `restore.sh`: vì sao có nhiều bước "thừa"

- Kiểm `integrity_check` bản backup **trước khi dừng backend**: backup hỏng thì dừng ngay, env vẫn chạy bình thường.
- Dừng backend trước khi thay DB: không để backend đang ghi vào file bị thay.
- Giữ DB hiện tại thành `pokepoke.db.before-restore`: để `--undo` quay lại. Nếu có lỗi **sau khi dừng**, script tự đặt lại DB cũ.
- Xóa file `-wal` / `-shm` cũ: SQLite ghi tạm vào hai file này; chúng thuộc về DB cũ, để lại sẽ làm DB mới đọc sai.
- Đặt chủ `pokepoke`, quyền 600: như DB thường, backend chạy bằng user `pokepoke`.
- Chạy smoke: chắc là env lên lại thật.

### 6.5. Vì sao backup dùng `.backup` của SQLite, không `cp`

Backend ghi liên tục vào DB (chế độ WAL: một phần dữ liệu nằm ở file `-wal`). `cp` file `.db` lúc đang ghi có thể ra bản **hỏng hoặc thiếu** mà không báo gì. Lệnh `.backup` của SQLite chép **nhất quán** ngay cả khi backend đang chạy, và `backup-prod.sh` còn kiểm `integrity_check` bản chép trước khi giữ.

### 6.6. launchd: "bù giờ" khi Mac ngủ

`cron` bỏ qua công việc nếu máy đang ngủ lúc đến giờ. `launchd` thì **không**: theo `man launchd.plist`, với `StartCalendarInterval`, nếu máy đang ngủ lúc đến giờ thì job chạy **ngay khi máy thức dậy** (nhiều lần lỡ gộp thành một). Trường hợp Mac **tắt hẳn** lúc 12:00 thì launchd không bù, nên mẫu plist có thêm `RunAtLoad`: job chạy một lần mỗi khi bạn đăng nhập. Hai cái cộng lại: mở máy lên là bản backup được kéo về. Log nằm ở `~/Library/Logs/pokepoke-pull-backup.log`, báo lỗi bằng thông báo macOS.

`pull-backup.sh` còn tự kiểm: nếu bản mới nhất (theo ngày trong tên file) cũ hơn 2 ngày thì **chính cron trên VPS đã ngừng chạy** (vì máy VPS chỉ cần chạy là có bản mới mỗi ngày): script thoát mã 3 và nói rõ, thay vì "thành công" giả với bản cũ.

---

## Xử lý sự cố

| Triệu chứng | Nguyên nhân thường gặp | Cách xử lý |
|---|---|---|
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | IP này từng là máy khác / cài lại máy | `ssh-keygen -R <IP>` rồi thử lại (chỉ khi chắc IP đúng là VPS của bạn) |
| `Permission denied (publickey)` với `root@` | khóa công khai chưa lên VPS mới, hoặc nhà cung cấp tắt đăng nhập root bằng mật khẩu | Lấy mật khẩu root / console ở trang nhà cung cấp, làm lại `ssh-copy-id`; hoặc dán khóa công khai ở trang quản lý |
| `provision.sh`: `không vào được ... bằng user deploy` / `LỖI ở bước 'bootstrap'` | khóa SSH / IP / tường lửa | `ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps`; `ssh root@<IP> true` thử riêng; cổng 22 ở tường lửa nhà cung cấp |
| `bootstrap.sh`: `note: BỎ QUA sshd hardening ... chưa có mật khẩu` | `deploy` chưa có mật khẩu (chạy không qua terminal) | Vào máy bằng root: `passwd deploy`, rồi chạy lại `provision.sh ... --from bootstrap` |
| `bootstrap.sh`: `BỎ QUA sshd hardening: deploy chưa có authorized_keys` | root cũng không có khóa để chép | `ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@<IP>` rồi chạy lại |
| Sau bootstrap `ssh root@<IP>` bị từ chối | **đúng thiết kế**: root đã bị khóa | Dùng user `deploy` |
| Không vào được bằng `deploy` sau khi đã khóa root | `authorized_keys` của deploy sai quyền / thiếu | Còn phiên cũ: `sudo install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys`. Hết phiên: dùng **console** của nhà cung cấp |
| `bootstrap.sh`: `sshd -t báo lỗi` | file hardening bị xung đột | Script đã hoàn nguyên, không restart ssh; gửi nguyên văn lỗi để xử lý |
| `bootstrap.sh` thoát mã 3 / `THIẾU secret` | chưa đưa secret lên | `deploy/scripts/secrets/secrets.sh install <host>` (hoặc `provision.sh ... --from secrets`) |
| `secrets.sh`: `cài lên ... không xong` / `sudo: ... incorrect password` | gõ nhầm mật khẩu sudo | Chạy lại (chưa cài gì) |
| `secrets.sh check`: `có comment cuối dòng` | systemd tính cả comment vào giá trị | Chuyển comment lên dòng riêng |
| `secrets.sh check`: `quyền 644 quá rộng` | file mới chép vào | `chmod 600 <file>` (lệnh in sẵn) |
| `secrets.sh pull`: `đã có trong ...` | đã pull trước đó | Giữ bản trên Mac; chắc bản VPS mới đúng thì `--force` |
| Caddy: log `acme: ... timeout / connection refused / NXDOMAIN` | DNS chưa trỏ đúng IP mới, hoặc cổng 80/443 chưa mở ở tường lửa nhà cung cấp | `dig +short dev.pokepoke-khang.duckdns.org @8.8.8.8` phải ra IP mới; mở 80/443; rồi `ssh -t deploy@<IP> 'sudo systemctl restart caddy'`. Đừng thử dồn dập (Let's Encrypt giới hạn lần lỗi mỗi giờ) |
| `deploy.sh`: `smoke FAILED` (502) | backend không lên: thiếu biến env, hoặc secret chưa đúng | `ssh pokepoke journalctl -u pokepoke-backend@<env> -n 50 --no-pager`: dòng `invalid configuration: ...` nói thiếu biến nào |
| `provision.sh`: `working tree có thay đổi` / `đang ở nhánh` | preflight đòi `main` sạch | `git status`; `git switch main && git pull --ff-only` |
| `restore.sh`: `integrity_check của file backup: ...` | file backup hỏng | Chưa đụng gì tới env. Thử bản cũ hơn trong `~/pokepoke-backups/` |
| `restore.sh`: `smoke FAILED` | backend không lên với DB mới (vd. DB quá mới so với binary) | `deploy/scripts/backup/restore.sh pokepoke <env> --undo`; xem log `journalctl` |
| `restore.sh --undo`: `không có ... before-restore` | chưa restore lần nào, hoặc đã xóa | Không còn bản trước để quay lại; restore từ một bản backup khác |
| `pull-backup.sh`: `STALE: bản mới nhất là ...` (mã 3) | cron backup VPS không chạy, hoặc VPS tắt lâu | `ssh pokepoke 'tail -n 20 /var/log/pokepoke-backup.log; systemctl is-active cron; cat /etc/cron.d/pokepoke-backup'`; chạy tay `ssh -t pokepoke 'sudo /usr/local/bin/pokepoke-backup'`; thiếu cron thì chạy lại `bootstrap.sh` (dry-run trước) |
| launchd: `--status` báo `last exit code = 255`, log có `Permission denied (publickey)` / hỏi passphrase | khóa SSH cần passphrase mà job nền không nhập được | `ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps` (xem 4.1) |
| launchd: log có `Operation not permitted` | repo nằm trong thư mục được macOS bảo vệ (Documents / Desktop / Downloads) | Đổi chỗ repo hoặc cấp Full Disk Access cho `/bin/bash` (xem 4.3) |
| launchd: job không chạy sau khi di chuyển repo | plist còn trỏ đường dẫn cũ | `deploy/scripts/backup/launchd-install.sh` (cài lại, tự thay đường dẫn mới) |
| Bị khóa ngoài (ssh không vào, mọi cách đều hỏng) | `ufw` / `sshd` sai | Dùng **console** (VNC / web) của nhà cung cấp; kiểm `sudo ufw status`, `sudo sshd -T | grep -i permitroot` |
| `secrets.sh check`: `JWT_SIGNING_KEYS: ...` | dòng sửa tay bị sai | Đặt `JWT_SIGNING_KEYS=CHANGE_ME`, `secrets.sh gen-jwt <env>`, `install --restart` |
| `install --restart`: `/health/ready không lên` | env file sai / DB | `ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@<env> -n 30 --no-pager'` |

---

## Phụ lục: tham số các script

| Script | Chạy ở | Cách dùng | Ghi chú |
|---|---|---|---|
| `deploy/scripts/setup/provision.sh` | Mac | `provision.sh <ip\|alias> [--root-host H] [--restore F] [--from B] [--to B] [--dry-run] [--full-upgrade] [--identity K]` | bước: `preflight bootstrap secrets ci-keys dns certs deploy restore github` |
| `deploy/scripts/secrets/secrets.sh` | Mac | `init` \| `gen-jwt <env> [--rotate\|--prune]` \| `gen-admin <env>` \| `check [env...] [duckdns] [monitoring]` \| `set-urls [env...]` \| `install <host> [env...] [--restart]` \| `pull <host> [--force]` | `--dry-run` cho `init`, `gen-jwt`, `install`, `pull` |
| `deploy/scripts/setup/duckdns.sh` | Mac | `duckdns.sh <ip> [--no-wait] [--dry-run]` | |
| `deploy/scripts/vps/bootstrap.sh` | VPS (root) | `sudo bash bootstrap.sh [--dry-run] [--full-upgrade] [--password-stdin]` | thường chạy qua `provision.sh`; mã thoát 0 / 1 lỗi / 2 dùng sai / 3 thiếu secret |
| `deploy/scripts/backup/restore.sh` | Mac | `restore.sh <host> <env> <file.db.gz>` hoặc `restore.sh <host> <env> --undo` | `prod` hỏi xác nhận |
| `deploy/scripts/backup/pull-backup.sh` | Mac | `pull-backup.sh` (biến `SSH_HOST`, `LOCAL_DIR`, `STALE_DAYS`) | mã 3 = bản mới nhất quá cũ |
| `deploy/scripts/backup/launchd-install.sh` | Mac | `launchd-install.sh [--status \| --uninstall \| --print]` | |
| `deploy/scripts/vps/vps-health.sh` | VPS | `sudo pokepoke-vps-health [--simulate-fail]` | timer 15 phút; thoát 0 ổn / 1 có lỗi |
| `deploy/test/run.sh` | Mac / CI | `make deploy-check` | kiểm local mọi script ở trên (ssh giả, SQLite tạm) |

Phần bootstrap bằng tay (nếu cần hiểu từng lệnh): [bootstrap.md](../archive/bootstrap.md) và [vps-setup.md](../archive/vps-setup.md) (lưu trữ lịch sử).
