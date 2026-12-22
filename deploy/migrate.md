# Chuyển VPS, backup tự động, restore (D14)

> Trang chính cho 3 việc, đọc từ đầu đến cuối là làm được: **(A) chuyển sang VPS mới khi VPS cũ còn sống**, **(B) dựng lại khi VPS cũ đã chết**, **(C) chỉ restore DB** (vào dev / qa / prod). Thêm: **(D) backup prod tự kéo về Mac mỗi ngày** bằng launchd. Cuối trang: [giải thích cách hoạt động](#giải-thích-cách-hoạt-động), [bảng sự cố](#xử-lý-sự-cố), [kiểm DoD D14](#kiểm-dod-d14).
>
> Mọi bước gắn nhãn **[MAC]** (gõ trong Terminal trên Mac, ở thư mục repo `pokepoke-backend`), **[VPS]** (gõ trên VPS qua `ssh`), **[TRÌNH DUYỆT]** (làm trên web). Dòng bắt đầu bằng `#` là chú thích: nó nói lệnh bên dưới làm gì và vì sao. **Agent không chạy gì trên VPS**: toàn bộ do bạn chạy. Không có bước nào bắt bạn copy output từ terminal: lệnh nào cần kiểm thì ghi sẵn "mong đợi".

## Mục lục

0. [Trước khi bắt đầu](#0-trước-khi-bắt-đầu) (checklist chung, secret cần có, thời gian)
1. [Kịch bản A: chuyển VPS, VPS cũ còn sống](#1-kịch-bản-a-chuyển-vps-vps-cũ-còn-sống)
2. [Kịch bản B: VPS cũ đã chết](#2-kịch-bản-b-vps-cũ-đã-chết)
3. [Kịch bản C: chỉ restore DB](#3-kịch-bản-c-chỉ-restore-db)
4. [Backup tự động ra Mac (launchd)](#4-backup-tự-động-ra-mac-launchd)
5. [Giải thích cách hoạt động](#giải-thích-cách-hoạt-động)
6. [Xử lý sự cố](#xử-lý-sự-cố)
7. [Kiểm DoD D14](#kiểm-dod-d14)

---

## 0. Trước khi bắt đầu

### 0.1. Thời gian dự kiến

| Việc | Thời gian | Có gián đoạn không |
|---|---|---|
| A: chuyển VPS (còn sống) | 60–90 phút (không kể chờ DNS) | prod ngưng khoảng 10–15 phút, từ lúc "đóng băng" đến lúc restore xong |
| B: dựng lại (VPS cũ chết) | 60 phút | prod đã ngưng sẵn; mất dữ liệu tối đa 24 giờ (từ bản backup mới nhất) |
| C: restore DB | 5–10 phút / env | env được restore ngưng khoảng 1 phút |
| D: cài launchd | 5 phút | không |

### 0.2. Danh sách phải có sẵn (checklist)

- [ ] VPS Ubuntu **24.04** (hoặc 22.04) mới, có IPv4 riêng, ≥ 1 GB RAM, ≥ 15 GB đĩa (xem [deploy.md §1.2](../docs/deploy.md#12-yêu-cầu-khi-chọn-vps-dùng-lại-khi-đổi-nhà-cung-cấp)). Bạn biết **IP** và có cách đăng nhập `root` lần đầu (mật khẩu hoặc key do nhà cung cấp cấp).
- [ ] **Tường lửa của nhà cung cấp** (trang quản lý VPS, không phải `ufw`): mở **22, 80, 443** (TCP). Cổng 80 bắt buộc để Let's Encrypt cấp chứng chỉ.
- [ ] **DuckDNS** (https://www.duckdns.org): bạn đăng nhập được, thấy 3 tên miền `pokepoke-dev`, `pokepoke-qa`, `pokepoke-prod` (nếu có app `hanzi`: thêm `hanzi-khang`). Bước đổi IP nằm ở trong từng kịch bản, **đừng đổi sớm**.
- [ ] **Khóa SSH** trên Mac: `~/.ssh/pokepoke_vps` (và `.pub`). Mất khóa này thì dùng khóa mới (`ssh-keygen -t ed25519 -f ~/.ssh/pokepoke_vps`).
- [ ] **`~/.ssh/config`** có sẵn hai alias cho VPS **hiện tại**: `pokepoke` (user `deploy`) và `pokepoke-root` (user `root`, chỉ dùng được khi VPS còn cho root). Với VPS mới bạn sẽ thêm hai alias `pokepoke-new` / `pokepoke-new-root` (mẫu ở bước A.1). Sau khi chuyển xong đổi `HostName` của `pokepoke` sang IP mới.
- [ ] Repo `pokepoke-backend` trên `main` mới nhất, working tree sạch (`deploy.sh` yêu cầu): `git switch main && git pull --ff-only && git status`.
- [ ] Mac có `shellcheck`? **Không cần** để chuyển VPS (chỉ để chạy `make deploy-check`).
- [ ] App `hanzi` (nếu còn chạy trên VPS): **dựng theo repo riêng của nó** ([`KhangTranMinh/hanzi-writing-sheet`](https://github.com/KhangTranMinh/hanzi-writing-sheet), xem [vps-setup.md §10c](../docs/vps-setup.md#10c-ứng-dụng-thứ-hai-trên-cùng-vps-hanzi)) sau khi pokepoke chạy. `bootstrap.sh` **không bao giờ** sửa / xóa file site của app khác trong `/etc/caddy/sites/`.

### 0.3. Secret phải có trong password manager

Secret **không** nằm trong repo (repo public). VPS cũ chết thì chỉ còn password manager, nên **bây giờ** hãy kiểm danh sách này đã lưu đủ (mỗi mục là một file / ghi chú):

| Mục | Nằm ở đâu trên VPS | Ghi chú |
|---|---|---|
| Env file 3 môi trường | `/etc/pokepoke/dev.env`, `qa.env`, `prod.env` | **toàn bộ nội dung**: `GOOGLE_CLIENT_IDS`, `ADMIN_PASSWORD_HASH`, `PUSH_TOPICS`, `FCM_PROJECT_ID`... và (Phase 2) `DATA_KEY`, `OTP_KEY`. **Không sinh khóa mới**: mất khóa cũ thì không giải mã được dữ liệu cũ |
| Khóa ký JWT | dòng `JWT_SIGNING_KEYS` trong `/etc/pokepoke/<env>.env` | **mỗi env một khóa**; lưu bằng `deploy/jwt-key.sh pokepoke <env> --copy` ([jwt-key.md](jwt-key.md)). `copy-secrets.sh` chuyển theo env file |
| Key FCM service account | `/etc/pokepoke/dev-fcm.json`, `qa-fcm.json`, `prod-fcm.json` | file JSON tải từ Firebase (có thể tải lại, nhưng tốt nhất giữ) |
| Mật khẩu `/admin` từng env | (chỉ dạng hash trong env file) | mật khẩu gõ vào trình duyệt, lưu để khỏi quên |
| Khóa SSH riêng | `~/.ssh/pokepoke_vps` trên Mac | |
| Tài khoản DuckDNS, GitHub, Google Cloud / Firebase | | để sửa DNS, đổi OAuth / FCM nếu cần |

Cách lưu env file vào password manager nhanh nhất khi VPS còn sống: **kịch bản A tự chuyển giúp bạn**, nhưng bạn vẫn nên tự lưu một bản (xem [mục 5.3](#53-vì-sao-chuyển-secret-bằng-pipe)).

---

## 1. Kịch bản A: chuyển VPS, VPS cũ còn sống

Mục tiêu: VPS mới chạy đủ 3 env, dữ liệu prod được mang sang, DNS trỏ về VPS mới. Ý tưởng: dựng + kiểm máy mới **trước** khi đổi DNS (VPS cũ vẫn phục vụ), rồi "đóng băng" prod cũ, lấy backup cuối, đổi DNS, deploy và restore.

### A.1. [MAC] Thêm hai alias SSH cho VPS mới

Mở `~/.ssh/config` (ví dụ `open -e ~/.ssh/config`), thêm hai khối (thay `<IP-MỚI>`; `IdentityFile` giống khối `pokepoke` hiện có):

```
Host pokepoke-new-root
    HostName <IP-MỚI>
    User root
    IdentityFile ~/.ssh/pokepoke_vps
    IdentitiesOnly yes

Host pokepoke-new
    HostName <IP-MỚI>
    User deploy
    IdentityFile ~/.ssh/pokepoke_vps
    IdentitiesOnly yes
```

Vì sao hai alias: lần đầu chỉ `root` vào được (máy trắng); `bootstrap.sh` sẽ tạo user `deploy` rồi **khóa đăng nhập root**, từ đó chỉ dùng `pokepoke-new`.

### A.2. [MAC] Đưa khóa SSH lên VPS mới (lần đầu, bằng root)

```sh
# nếu IP này từng gắn với máy khác (cài lại / tái sử dụng IP) thì xóa dấu vân tay cũ, tránh cảnh báo "host key changed"; không có thì lệnh in "not found", bỏ qua
ssh-keygen -R <IP-MỚI>
# đưa khóa công khai vào root@VPS mới; hỏi mật khẩu root của nhà cung cấp MỘT lần, và hỏi "yes" để tin dấu vân tay máy mới
ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@<IP-MỚI>
# thử vào bằng alias (phải vào được KHÔNG hỏi mật khẩu; gõ `exit` để thoát)
ssh pokepoke-new-root
```

Dừng nếu `ssh pokepoke-new-root` vẫn hỏi mật khẩu (xem [sự cố](#xử-lý-sự-cố): *Permission denied (publickey)*).

### A.3. [MAC] Dựng máy mới đến lúc kiểm secret

```sh
# provision.sh chép các file cần lên VPS mới, chạy bootstrap.sh bằng root (cài gói, user deploy, swap, ufw, sshd, Caddy, thư mục, unit systemd, cron backup),
# rồi DỪNG ngay sau bước bootstrap (--to bootstrap) vì chưa đổi DNS nên chưa deploy được. --full-upgrade = cập nhật toàn bộ gói (nên làm với máy mới)
deploy/provision.sh pokepoke-new --root-host pokepoke-new-root --full-upgrade --to bootstrap
```

Trong lúc chạy bạn sẽ thấy:

- Hàng loạt dòng `ok: ...` (đã đúng) và `change: ...` (đang làm). Máy trắng sẽ có ~40 dòng `change:`.
- **Hỏi mật khẩu cho user `deploy`** (`New password:` hai lần, không hiện khi gõ): đặt một mật khẩu mạnh và lưu vào password manager. Đây là mật khẩu `sudo` của deploy.
- Cảnh báo `CẢNH BÁO DNS: pokepoke-... trỏ ... nhưng pokepoke-new là ...`: **bình thường** ở bước này (DNS còn trỏ VPS cũ).
- Dòng `!!! CẢNH BÁO: đã restart sshd. GIỮ phiên SSH hiện tại...`: **đừng đóng cửa sổ này** tới khi làm xong A.4.
- Cuối cùng **dừng với "THIẾU secret"** và mã thoát 3: **đúng như mong đợi** (secret chưa chuyển). Hệ thống đã dựng xong.

Dừng và xem [sự cố](#xử-lý-sự-cố) nếu có dòng `LỖI ...` hoặc `LỖI ở bước '...'`: script in sẵn lệnh chạy lại đúng bước đó.

### A.4. [MAC] Kiểm đăng nhập bằng user deploy (cửa sổ Terminal MỚI)

```sh
# MỞ CỬA SỔ TERMINAL MỚI rồi chạy (cửa sổ cũ giữ nguyên): vào bằng deploy, KHÔNG hỏi mật khẩu SSH; in "ok"
ssh pokepoke-new 'echo ok'
# user deploy dùng được sudo (hỏi mật khẩu bạn vừa đặt); mong đợi: in "root"
ssh -t pokepoke-new 'sudo whoami'
```

Chỉ khi cả hai chạy đúng mới đóng cửa sổ cũ. Nếu `pokepoke-new` không vào được: ở cửa sổ cũ (đang mở) kiểm `sudo ls -l /home/deploy/.ssh/authorized_keys` và `sudo sshd -T | grep -iE 'passwordauth|permitroot'`; lỗi khóa thì chép lại: `sudo install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys`.

### A.5. [MAC] Chuyển secret từ VPS cũ sang VPS mới

```sh
# chuyển /etc/pokepoke/* từ pokepoke (cũ) sang pokepoke-new bằng pipe; hỏi mật khẩu sudo của VPS cũ rồi của VPS mới (không hiện khi gõ).
# Không ghi gì ra đĩa Mac, không in nội dung; giữ owner root + quyền 600 / 700.
deploy/copy-secrets.sh pokepoke pokepoke-new
```

Mong đợi: in danh sách 6 file + quyền (`600 root:root ...`) của VPS cũ, rồi cùng danh sách của VPS mới, dòng `nội dung khớp (so sha256 trong script, không in).` và `xong.`. Dừng nếu có `LỖI` ([sự cố](#xử-lý-sự-cố)). Cách script hoạt động: [mục 5.3](#53-vì-sao-chuyển-secret-bằng-pipe).

### A.6. [MAC] Kiểm máy mới đã đủ mọi thứ

```sh
# chạy lại bootstrap ở chế độ chỉ kiểm: lần này mong đợi dòng cuối "không có gì để đổi" (hoặc vài dòng change nhỏ) và KHÔNG còn "THIẾU secret".
# Trên máy deploy: sudo hỏi mật khẩu của deploy
deploy/provision.sh pokepoke-new --dry-run --skip-dns-check
```

### A.7. [MAC] "Đóng băng" prod cũ và lấy backup cuối

Từ bước này **app prod ngưng** cho tới A.11 (khoảng 10–15 phút). Dev / qa không cần.

```sh
# dừng backend prod trên VPS CŨ để không còn ghi vào DB (hỏi mật khẩu sudo của VPS cũ)
ssh -t pokepoke 'sudo systemctl stop pokepoke-backend@prod'
# chạy backup ngay (như cron 03:00): ghi /var/backups/pokepoke/prod-<hôm nay>.db.gz đã qua integrity_check. Mong đợi: "backup: wrote ..."
ssh -t pokepoke 'sudo /usr/local/bin/pokepoke-backup'
# kéo về Mac và kiểm. Mong đợi: "latest prod-<hôm nay>.db.gz OK (integrity_check ok, users: N)"
deploy/pull-backup.sh
```

(Nếu chưa muốn ngưng prod, bỏ lệnh `stop`: mọi thứ ghi sau backup sẽ mất. Bạn quyết định.)

### A.8. [TRÌNH DUYỆT] Đổi IP trên DuckDNS

Vào https://www.duckdns.org, sửa ô IP của **3 tên miền** (`pokepoke-dev`, `pokepoke-qa`, `pokepoke-prod`) thành `<IP-MỚI>`, bấm **update ip**. Nếu còn app `hanzi`: đổi luôn `hanzi-khang` (nhưng nó sẽ không chạy trên VPS mới cho tới khi bạn dựng theo repo của nó).

```sh
# [MAC] hỏi thẳng DNS công cộng của Google (khỏi phụ thuộc cache máy); mong đợi 3 lần in <IP-MỚI>. Chưa đúng thì đợi 1–2 phút rồi chạy lại
for e in dev qa prod; do dig +short pokepoke-$e.duckdns.org @8.8.8.8; done
```

### A.9. [MAC] Cho Caddy xin chứng chỉ ngay

Caddy đã thử xin chứng chỉ ở bước A.3 khi DNS còn sai và đang chờ thử lại. Khởi động lại để thử ngay:

```sh
# restart Caddy trên VPS mới: thử lại xin chứng chỉ Let's Encrypt cho 3 tên miền ngay (hỏi mật khẩu sudo)
ssh -t pokepoke-new 'sudo systemctl restart caddy'
# đợi ~30 giây rồi xem log: mong đợi "certificate obtained successfully" cho 3 tên miền (không thấy thì chờ thêm 1 phút, chạy lại lệnh)
ssh -t pokepoke-new 'sudo journalctl -u caddy -n 30 --no-pager | grep -iE "obtained|error"'
```

### A.10. [MAC] Deploy 3 env và smoke

```sh
# build 1 lần, deploy dev rồi qa, prod cùng version, smoke từng env (mỗi deploy hỏi mật khẩu sudo của deploy), rồi smoke lại cả 3.
# Mong đợi: 3 dòng "smoke OK: https://pokepoke-<env>.duckdns.org" và dòng cuối "provision xong: 3 env chạy."
deploy/provision.sh pokepoke-new --from deploy
```

Lần đầu mỗi env mất thêm 1–2 phút (backend sync catalog Pokémon từ PokeAPI). Dừng nếu `smoke FAILED`: xem [sự cố](#xử-lý-sự-cố).

### A.11. [MAC] Restore DB prod vào VPS mới

```sh
# đưa bản backup A.7 lên VPS mới, kiểm integrity_check, dừng prod, đặt DB, chạy lại, smoke. prod bắt buộc gõ lại chữ "prod" để xác nhận.
# Thay <hôm nay> bằng ngày dạng YYYY-MM-DD (file nằm ở ~/pokepoke-backups/). Mong đợi: "restored prod" và "smoke OK"
deploy/restore.sh pokepoke-new prod ~/pokepoke-backups/prod-<hôm nay>.db.gz
```

### A.12. [TRÌNH DUYỆT / điện thoại] Kiểm app

- Mở app flavor `prod`: vẫn đăng nhập, favourite còn → dữ liệu đã sang.
- Mở `https://pokepoke-prod.duckdns.org/admin`, đăng nhập (mật khẩu `/admin` cũ vẫn dùng được vì `ADMIN_PASSWORD_HASH` đã chuyển theo env file): trang Thiết bị / Push / Log hoạt động.
- dev / qa: DB mới, backend tự sync lại catalog; đăng nhập Google tạo user mới (dữ liệu dev / qa cũ không được chuyển; muốn thì [kịch bản C](#3-kịch-bản-c-chỉ-restore-db) với bản backup prod).

### A.13. [MAC] Dọn dẹp

```sh
# đổi alias chính trỏ sang máy mới: sửa HostName của khối "Host pokepoke" thành <IP-MỚI> (open -e ~/.ssh/config), xóa 2 khối pokepoke-new*; rồi:
ssh-keygen -R <IP-CŨ>          # xóa dấu vân tay VPS cũ khỏi known_hosts (tránh cảnh báo nếu IP cũ bị tái sử dụng)
# thử alias chính: mong đợi "ok"
ssh pokepoke 'echo ok'
# cài lại backup tự động nếu đã cài launchd (job dùng alias pokepoke nên không cần làm gì thêm); kiểm:
deploy/launchd/install.sh --status
```

Giữ VPS cũ **khoảng 1 tuần** (đã `stop` prod nên không ghi gì); thấy ổn thì hủy ở trang nhà cung cấp. Cập nhật IP trong [docs/deploy.md §1.1](../docs/deploy.md#11-đã-chọn) và [docs/vps-setup.md](../docs/vps-setup.md) nếu muốn tài liệu khớp.

---

## 2. Kịch bản B: VPS cũ đã chết

Chỉ còn: repo, password manager (secret), và các bản backup trong `~/pokepoke-backups/` trên Mac. Dữ liệu prod mất tối đa tới lần backup gần nhất (≤ 24 giờ).

### B.1. [MAC] Kiểm đủ nguyên liệu

```sh
# bản backup mới nhất trên Mac (mong đợi: một dòng prod-<ngày>.db.gz gần đây)
ls -1 ~/pokepoke-backups/prod-*.db.gz | tail -n 1
```

Tải **6 file secret** từ password manager vào một thư mục tạm, đúng tên: `dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json`, ví dụ `~/pokepoke-secrets-tmp/` (**xóa thư mục này ở B.7**).

### B.2 – B.4. Làm y hệt kịch bản A: bước A.1, A.2, A.3, A.4

(alias `pokepoke-new*`, `ssh-copy-id`, `provision.sh pokepoke-new --root-host pokepoke-new-root --full-upgrade --to bootstrap`, kiểm đăng nhập `deploy`). Bước A.3 kết thúc bằng "THIẾU secret" (mã 3): đúng mong đợi.

### B.5. [MAC] Đưa secret từ Mac lên VPS mới

```sh
# vào thư mục chứa 6 file secret đã tải
cd ~/pokepoke-secrets-tmp
# chép 6 file lên /tmp của VPS mới (deploy không ghi được /etc/pokepoke nên đi vòng qua /tmp)
scp dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json pokepoke-new:/tmp/
# đặt vào /etc/pokepoke: chủ root, quyền 600 (chỉ root đọc), rồi xóa bản tạm trên VPS (hỏi mật khẩu sudo một lần)
ssh -t pokepoke-new 'cd /tmp && for f in dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json; do sudo install -m 600 -o root -g root "$f" "/etc/pokepoke/$f" && rm -f "$f"; done; sudo ls -l /etc/pokepoke'
# về lại thư mục repo
cd -
```

Mong đợi: danh sách 6 file `-rw------- 1 root root`. Nếu env file là bản cũ thiếu biến mới, backend sẽ báo `invalid configuration: ...` lúc deploy (thêm biến theo [deploy.md §6 / §6a / §6b](../docs/deploy.md)).

**Mất khóa JWT** (env file lưu trong password manager chưa có `JWT_SIGNING_KEYS`): không nghiêm trọng, đặt khóa mới bằng `deploy/jwt-key.sh pokepoke-new` (chỉ thêm cho env chưa có). Access token đang có chết ngay (app tự refresh), refresh token vẫn dùng được nên không ai bị đăng xuất.

### B.6. [MAC] Kiểm máy, deploy, restore

```sh
# kiểm bootstrap: mong đợi KHÔNG còn "THIẾU secret"
deploy/provision.sh pokepoke-new --from bootstrap --to bootstrap
```

Rồi làm **A.8 (đổi DNS), A.9 (restart Caddy), A.10 (deploy)**, và restore prod bằng bản backup mới nhất trên Mac:

```sh
# restore bản mới nhất vào prod VPS mới (gõ "prod" để xác nhận). Mong đợi: "restored prod" + "smoke OK"
deploy/restore.sh pokepoke-new prod "$(ls -1 ~/pokepoke-backups/prod-*.db.gz | tail -n 1)"
```

### B.7. [MAC] Dọn secret trên Mac, kiểm app, đổi alias

```sh
# xóa thư mục secret tạm trên Mac (không để secret nằm trên đĩa)
rm -rf ~/pokepoke-secrets-tmp
```

Rồi làm **A.12** (kiểm app) và **A.13** (đổi alias `pokepoke` sang IP mới; bỏ phần VPS cũ).

---

## 3. Kịch bản C: chỉ restore DB

Dùng khi DB một env hỏng / mất, hoặc muốn nạp dữ liệu prod vào dev để thử. VPS đang chạy bình thường. Phạm vi: chỉ DB SQLite (Pokémon và ảnh tự sync lại).

### C.1. [MAC] Chọn bản backup

```sh
# xem các bản đang có trên Mac (cũ → mới); lấy tên file muốn dùng
ls -1 ~/pokepoke-backups/
# (tùy chọn) kéo bản mới từ VPS về trước
deploy/pull-backup.sh
```

### C.2. [MAC] Restore vào một env (khuyên: dev trước)

```sh
# restore.sh <host> <env> <file>: kiểm integrity_check TRƯỚC khi đụng gì, dừng env, giữ DB hiện tại thành pokepoke.db.before-restore,
# xóa WAL/SHM, đặt DB mới (600, owner pokepoke), start, chạy smoke. Hỏi mật khẩu sudo một lần.
# Mong đợi: "backup OK: users=N" ... "restored dev" ... "smoke OK: https://pokepoke-dev.duckdns.org"
deploy/restore.sh pokepoke dev ~/pokepoke-backups/prod-<ngày>.db.gz
```

- `prod` thì script hỏi gõ lại chữ `prod`; mọi thứ ghi sau thời điểm backup sẽ mất.
- Dừng nếu: `integrity_check của file backup: ...` (backup hỏng; **chưa đụng gì**: thử bản khác), hoặc `smoke FAILED` (làm C.4).

### C.3. [TRÌNH DUYỆT / điện thoại] Kiểm dữ liệu

Mở app flavor của env vừa restore, đăng nhập **cùng tài khoản Google** đã dùng ở prod: vào đúng user cũ, tab favourite còn đủ. (Nếu restore bản prod vào dev: tài khoản Google phải là Test user của project Google Cloud dev.)

### C.4. [MAC] Quay lại bản trước khi restore (khi cần)

```sh
# đặt lại DB trước lần restore gần nhất (pokepoke.db.before-restore), start, smoke. Lệnh đối xứng của C.2 (prod cũng hỏi xác nhận)
deploy/restore.sh pokepoke dev --undo
```

Lưu ý: `.before-restore` chỉ giữ **một** bản (ngay trước lần restore gần nhất); restore lần hai ghi đè nó. Xóa khi chắc không cần (nó chứa dữ liệu thật nếu env là prod): `ssh -t pokepoke 'sudo rm -f /var/lib/pokepoke/dev/pokepoke.db.before-restore'`.

---

## 4. Backup tự động ra Mac (launchd)

VPS backup prod mỗi ngày 03:00 UTC (cron, đã cài bởi `bootstrap.sh`), giữ 14 ngày. Để có bản **ngoài VPS** (VPS không có snapshot), Mac tự chạy `deploy/pull-backup.sh` mỗi ngày bằng **launchd** (bộ lập lịch của macOS, thay cho cron).

### 4.1. [MAC] Điều kiện

```sh
# khóa SSH phải dùng được KHÔNG hỏi gì khi chạy nền: mong đợi in "ok" ngay, không hỏi passphrase
ssh -o BatchMode=yes pokepoke 'echo ok'
# nếu hỏi passphrase / báo lỗi: nạp khóa vào keychain một lần rồi thử lại (cần ~/.ssh/config có "AddKeysToAgent yes" và "UseKeychain yes")
ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps
# kéo thử bằng tay một lần: mong đợi "latest prod-<ngày>.db.gz OK (integrity_check ok, users: N)"
deploy/pull-backup.sh
```

### 4.2. [MAC] Cài

```sh
# thay đường dẫn trong mẫu plist (deploy/launchd/com.pokepoke.pull-backup.plist) bằng đường dẫn repo + HOME của bạn, chép vào ~/Library/LaunchAgents,
# nạp vào launchd (launchctl bootstrap) và chạy thử ngay một lần (launchctl kickstart). Mong đợi: "đã cài."
deploy/launchd/install.sh
# sau ~1 phút: job đã nạp, "last exit code = 0", và 10 dòng cuối log có "pull-backup: latest ... OK"
deploy/launchd/install.sh --status
```

Chạy lúc nào: **mỗi ngày 12:00 giờ máy** (= 05:00 UTC nếu Mac ở giờ Việt Nam, sau khi VPS backup lúc 03:00 UTC); thêm một lần ngay khi Mac **đăng nhập** (`RunAtLoad`). Log: `~/Library/Logs/pokepoke-pull-backup.log`. Bản backup: `~/pokepoke-backups/` (quyền 700).

Lỗi (không kéo được, file hỏng, hoặc bản mới nhất cũ hơn 2 ngày = cron VPS hỏng) → script thoát mã ≠ 0 và macOS hiện **thông báo** "Poke Poke backup: pull-backup lỗi"; chi tiết trong log.

### 4.3. [MAC] Gỡ / kiểm tra / cài lại

```sh
# gỡ job (bản backup đã kéo về được giữ nguyên)
deploy/launchd/install.sh --uninstall
# xem trạng thái + log
deploy/launchd/install.sh --status
# cài lại (sau khi đổi vị trí repo, hoặc cập nhật mẫu plist): chạy lại lệnh cài ở 4.2
deploy/launchd/install.sh
# chạy ngay không đợi lịch (job đã cài)
launchctl kickstart -k gui/$(id -u)/com.pokepoke.pull-backup
```

Lưu ý: nếu repo nằm trong `~/Documents`, `~/Desktop` hay `~/Downloads`, macOS có thể chặn job nền đọc script ("Operation not permitted" trong log). Cách xử lý: để repo ở thư mục khác (repo hiện ở `~/qualgo-macbook/...` thì ổn), hoặc cấp quyền **Full Disk Access** cho `/bin/bash` trong System Settings → Privacy & Security.

---

## Giải thích cách hoạt động

Phần này dành cho người không làm vận hành: mỗi script làm gì, vì sao làm như vậy.

### 5.1. `bootstrap.sh`: "làm cho máy đúng", chạy bao nhiêu lần cũng được

Script chạy **trên VPS**, bằng root. Nó không "cài đặt" theo kiểu chạy một lần, mà **mô tả máy phải trông như thế nào** rồi so với thực tế:

- Với mỗi mục (gói đã cài? user `deploy` có chưa? thư mục `/var/lib/pokepoke/prod` đúng chủ và quyền chưa? unit systemd giống file trong repo chưa? cron backup đúng chưa?), script **kiểm trước**. Đúng rồi → in `ok: ...` và không làm gì. Chưa đúng → in `change: ...` và sửa đúng chỗ đó.
- Tính chất này gọi là **idempotent**: chạy lại không hỏng gì, và trên máy đã đúng thì "không có gì để đổi". Vì vậy dùng được cả cho máy mới trắng lẫn máy đang chạy (để kiểm).
- `--dry-run` = chỉ kiểm, in ra những gì **sẽ** đổi, không đổi gì. Rất hợp để kiểm máy hiện tại.
- Các an toàn có chủ đích: chỉ **thêm** luật tường lửa còn thiếu (không xóa luật nào); không đụng file Caddy của app khác (như `hanzi.caddy`); chỉ khóa đăng nhập root bằng mật khẩu **sau khi** chắc `deploy` có khóa SSH + mật khẩu sudo, và kiểm `sshd -t` (kiểm cú pháp cấu hình) **trước** khi restart ssh, có lỗi thì hoàn nguyên; sửa Caddy thì `caddy validate` trước khi reload, lỗi thì hoàn nguyên; **không bao giờ đọc / in / sinh secret**, chỉ kiểm file có mặt và quyền root 600.
- Vì sao dặn "giữ phiên SSH cũ": restart `sshd` có thể làm bạn không vào lại được nếu sai cấu hình. Phiên đang mở không bị ngắt, nên là đường lui.

### 5.2. `provision.sh`: người điều phối trên Mac

Nó chỉ nối các bước thành một lệnh: chép file lên VPS → chạy `bootstrap.sh` qua `ssh -t` (`-t` cấp terminal để `sudo` hỏi được mật khẩu) → `deploy.sh` dev, qa, prod cùng một version → `smoke.sh` cả 3. Dừng ở lỗi đầu tiên và in đúng lệnh **chạy lại từ bước đó** (`--from <bước>`), nên không phải làm lại từ đầu. `--to <bước>` để dừng sớm (dùng khi chưa đổi DNS). `--root-host` dành cho máy trắng chỉ có root.

### 5.3. Vì sao chuyển secret bằng pipe

Env file chứa mật khẩu, khóa. Cách an toàn nhất là **không để chúng nằm ở chỗ nào thêm**. `copy-secrets.sh` làm tương đương:

```
ssh VPS-cũ 'sudo tar -cf - pokepoke'  |  ssh VPS-mới 'sudo tar -xpf -'
```

`tar` gói thư mục `/etc/pokepoke` thành một dòng dữ liệu; dấu `|` (pipe) đẩy thẳng dòng đó từ máy cũ qua Mac sang máy mới **trong bộ nhớ**, không ghi file nào (không trên Mac, không trên hai VPS). Cờ `-p` giữ nguyên chủ sở hữu và quyền (root, 600). Cuối cùng script so mã băm (sha256) hai phía để chắc nội dung giống nhau và chỉ in "khớp".

Khó khăn: `sudo` ở hai VPS cần mật khẩu, mà "đường ống" đang chở dữ liệu nên không gõ được. Cách giải: script hỏi mật khẩu của từng VPS **một lần** (không hiện khi gõ), giữ trong bộ nhớ của script (không ghi file, không đặt trên dòng lệnh để người khác không thấy được qua danh sách tiến trình), và gửi nó thành **dòng đầu tiên** của dữ liệu cho `sudo -S` (cờ "đọc mật khẩu từ đầu vào"); phần còn lại của đường ống là dữ liệu `tar`. Script cũng kiểm mật khẩu đúng **trước** khi chở dữ liệu (nếu sai giữa chừng, `sudo` sẽ nuốt dữ liệu làm "mật khẩu"). VPS nào cho `sudo` không mật khẩu thì bỏ qua. Script từ chối ghi đè nếu VPS mới đã có secret (trừ `--force`).

### 5.4. `restore.sh`: vì sao có nhiều bước "thừa"

- Kiểm `integrity_check` bản backup **trước khi dừng backend**: backup hỏng thì dừng ngay, env vẫn chạy bình thường.
- Dừng backend trước khi thay DB: không để backend đang ghi vào file bị thay.
- Giữ DB hiện tại thành `pokepoke.db.before-restore`: để `--undo` quay lại. Nếu có lỗi **sau khi dừng**, script tự đặt lại DB cũ.
- Xóa file `-wal` / `-shm` cũ: SQLite ghi tạm vào hai file này; chúng thuộc về DB cũ, để lại sẽ làm DB mới đọc sai.
- Đặt chủ `pokepoke`, quyền 600: như DB thường, backend chạy bằng user `pokepoke`.
- Chạy smoke: chắc là env lên lại thật.

### 5.5. Vì sao backup dùng `.backup` của SQLite, không `cp`

Backend ghi liên tục vào DB (chế độ WAL: một phần dữ liệu nằm ở file `-wal`). `cp` file `.db` lúc đang ghi có thể ra bản **hỏng hoặc thiếu** mà không báo gì. Lệnh `.backup` của SQLite chép **nhất quán** ngay cả khi backend đang chạy, và `backup-prod.sh` còn kiểm `integrity_check` bản chép trước khi giữ.

### 5.6. launchd: "bù giờ" khi Mac ngủ

`cron` bỏ qua công việc nếu máy đang ngủ lúc đến giờ. `launchd` thì **không**: theo `man launchd.plist`, với `StartCalendarInterval`, nếu máy đang ngủ lúc đến giờ thì job chạy **ngay khi máy thức dậy** (nhiều lần lỡ gộp thành một). Trường hợp Mac **tắt hẳn** lúc 12:00 thì launchd không bù, nên mẫu plist có thêm `RunAtLoad`: job chạy một lần mỗi khi bạn đăng nhập. Hai cái cộng lại: mở máy lên là bản backup được kéo về. Log nằm ở `~/Library/Logs/pokepoke-pull-backup.log`, báo lỗi bằng thông báo macOS.

`pull-backup.sh` còn tự kiểm: nếu bản mới nhất (theo ngày trong tên file) cũ hơn 2 ngày thì **chính cron trên VPS đã ngừng chạy** (vì máy VPS chỉ cần chạy là có bản mới mỗi ngày): script thoát mã 3 và nói rõ, thay vì "thành công" giả với bản cũ.

---

## Xử lý sự cố

| Triệu chứng | Nguyên nhân thường gặp | Cách xử lý |
|---|---|---|
| `REMOTE HOST IDENTIFICATION HAS CHANGED` | IP này từng là máy khác / cài lại máy | `ssh-keygen -R <IP>` rồi thử lại (chỉ khi chắc IP đúng là VPS của bạn) |
| `Permission denied (publickey)` với `root@` | khóa công khai chưa lên VPS mới, hoặc nhà cung cấp tắt đăng nhập root bằng mật khẩu | Lấy mật khẩu root / console ở trang nhà cung cấp, làm lại `ssh-copy-id`; hoặc dán khóa công khai ở trang quản lý |
| `provision.sh`: `LỖI ở bước 'copy'` | alias SSH sai / VPS chưa lên | `ssh <alias> true` thử riêng; kiểm `~/.ssh/config` và tường lửa nhà cung cấp (cổng 22) |
| `bootstrap.sh`: `note: BỎ QUA sshd hardening ... chưa có mật khẩu` | `deploy` chưa có mật khẩu (chạy không qua terminal) | Vào máy bằng root: `passwd deploy`, rồi chạy lại `provision.sh ... --from bootstrap` |
| `bootstrap.sh`: `BỎ QUA sshd hardening: deploy chưa có authorized_keys` | root cũng không có khóa để chép | `ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@<IP>` rồi chạy lại |
| Sau bootstrap `ssh pokepoke-new-root` bị từ chối | **đúng thiết kế**: root đã bị khóa | Dùng `pokepoke-new` (user `deploy`) |
| Không vào được bằng `deploy` sau khi đã khóa root | `authorized_keys` của deploy sai quyền / thiếu | Còn phiên cũ: `sudo install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys`. Hết phiên: dùng **console** của nhà cung cấp |
| `bootstrap.sh`: `sshd -t báo lỗi` | file hardening bị xung đột | Script đã hoàn nguyên, không restart ssh; gửi nguyên văn lỗi để xử lý |
| `bootstrap.sh` thoát mã 3 / `THIẾU secret` | chưa đưa secret lên | Kịch bản A bước A.5 (`copy-secrets.sh`) hoặc kịch bản B bước B.5 |
| `copy-secrets.sh`: `mật khẩu sudo của ... sai` | gõ nhầm; hoặc user không thuộc nhóm sudo | Chạy lại, gõ đúng mật khẩu của **user deploy** trên từng VPS |
| `copy-secrets.sh`: `VPS mới ... đã có file` | đã chép / đã đặt tay trước đó | Kiểm lại; nếu chắc muốn ghi đè: thêm `--force` |
| `copy-secrets.sh`: `LỖI: nội dung KHÁC` | đứt kết nối giữa chừng | Chạy lại với `--force` |
| Caddy: log `acme: ... timeout / connection refused / NXDOMAIN` | DNS chưa trỏ đúng IP mới, hoặc cổng 80/443 chưa mở ở tường lửa nhà cung cấp | `dig +short pokepoke-dev.duckdns.org @8.8.8.8` phải ra IP mới; mở 80/443; rồi `ssh -t pokepoke-new 'sudo systemctl restart caddy'`. Đừng thử dồn dập (Let's Encrypt giới hạn lần lỗi mỗi giờ) |
| `deploy.sh`: `smoke FAILED` (502) | backend không lên: thiếu biến env, hoặc secret chưa đúng | `ssh pokepoke-new journalctl -u pokepoke-backend@<env> -n 50 --no-pager`: dòng `invalid configuration: ...` nói thiếu biến nào |
| `provision.sh`: `working tree is dirty` | repo có thay đổi chưa commit | `git status`; commit / `git stash` rồi chạy lại `--from deploy` |
| `restore.sh`: `integrity_check của file backup: ...` | file backup hỏng | Chưa đụng gì tới env. Thử bản cũ hơn trong `~/pokepoke-backups/` |
| `restore.sh`: `smoke FAILED` | backend không lên với DB mới (vd. DB quá mới so với binary) | `deploy/restore.sh pokepoke <env> --undo`; xem log `journalctl` |
| `restore.sh --undo`: `không có ... before-restore` | chưa restore lần nào, hoặc đã xóa | Không còn bản trước để quay lại; restore từ một bản backup khác |
| `pull-backup.sh`: `STALE: bản mới nhất là ...` (mã 3) | cron backup VPS không chạy, hoặc VPS tắt lâu | `ssh pokepoke 'tail -n 20 /var/log/pokepoke-backup.log; systemctl is-active cron; cat /etc/cron.d/pokepoke-backup'`; chạy tay `ssh -t pokepoke 'sudo /usr/local/bin/pokepoke-backup'`; thiếu cron thì chạy lại `bootstrap.sh` (dry-run trước) |
| launchd: `--status` báo `last exit code = 255`, log có `Permission denied (publickey)` / hỏi passphrase | khóa SSH cần passphrase mà job nền không nhập được | `ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps` (xem 4.1) |
| launchd: log có `Operation not permitted` | repo nằm trong thư mục được macOS bảo vệ (Documents / Desktop / Downloads) | Đổi chỗ repo hoặc cấp Full Disk Access cho `/bin/bash` (xem 4.3) |
| launchd: job không chạy sau khi di chuyển repo | plist còn trỏ đường dẫn cũ | `deploy/launchd/install.sh` (cài lại, tự thay đường dẫn mới) |
| Bị khóa ngoài (ssh không vào, mọi cách đều hỏng) | `ufw` / `sshd` sai | Dùng **console** (VNC / web) của nhà cung cấp; kiểm `sudo ufw status`, `sudo sshd -T | grep -i permitroot` |

---

## Kiểm DoD D14

DoD của D14 gồm 4 mục. Sau khi làm xong, báo lại "D14 xong" (hoặc mục nào chưa đạt) để agent tick D14 trong `docs/tasks.md`.

### (a) `bootstrap.sh --dry-run` trên VPS hiện tại báo "không có gì để đổi"

```sh
# [MAC] ở thư mục repo, main mới nhất. Chép file lên VPS, chạy bootstrap.sh --dry-run bằng sudo (chỉ kiểm, KHÔNG đổi gì; hỏi mật khẩu sudo một lần).
# --skip-dns-check: bỏ cảnh báo DNS (không cần ở đây)
deploy/provision.sh pokepoke --dry-run --skip-dns-check
```

- **Mong đợi**: các dòng `ok: ...`, có thể có vài dòng `note: ...` (vd. "máy báo cần reboot", "có 1 file site của app khác" — không phải thay đổi), dòng cuối trước phần kết là **`không có gì để đổi`**, thoát mã 0, rồi `dry-run xong: không deploy / smoke.`
- **Nếu có dòng `change: ...`**: đó là việc script sẽ làm; không chạy thật. Báo lại nguyên văn dòng `change:` để xem script sai hay VPS lệch thật. (Không copy được output thì chụp màn hình hoặc mô tả dòng nào.)
- Có thể dọn thư mục chép tạm: `provision.sh` đã xóa `~/.pokepoke-bootstrap` trên VPS khi bootstrap xong.

### (b) `restore.sh` bản prod mới nhất vào dev, rồi `--undo`

```sh
# [MAC] cập nhật bản backup mới nhất về Mac (mong đợi "latest prod-<ngày>.db.gz OK ...")
deploy/pull-backup.sh
# [MAC] restore bản prod mới nhất vào DEV. Mong đợi: "backup OK: users=N", "restored dev", "smoke OK: https://pokepoke-dev.duckdns.org"
deploy/restore.sh pokepoke dev "$(ls -1 ~/pokepoke-backups/prod-*.db.gz | tail -n 1)"
```

- **[TRÌNH DUYỆT / điện thoại]** Chạy app flavor `dev`, đăng nhập Google bằng **cùng tài khoản** đã dùng ở prod → vào đúng user cũ và **thấy favourite của prod**.
- Quay lại:

```sh
# [MAC] đặt lại DB dev trước restore. Mong đợi: "undo dev: đã quay về DB trước lần restore" + "smoke OK"
deploy/restore.sh pokepoke dev --undo
```

- **[TRÌNH DUYỆT / điện thoại]** Mở lại app dev: dữ liệu dev trở về như trước restore (không còn favourite của prod).

### (c) launchd đã cài, sáng hôm sau có bản mới tự kéo về

```sh
# [MAC] cài (mục 4.2). Mong đợi: "đã cài."
deploy/launchd/install.sh
# [MAC] ngay sau ~1 phút: mong đợi "ĐÃ nạp", "last exit code = 0" và dòng "pull-backup: latest ... OK" trong log
deploy/launchd/install.sh --status
```

Sáng hôm sau (sau 03:00 UTC và sau 12:00 giờ máy, hoặc khi mở máy):

```sh
# [MAC] mong đợi: có file prod-<ngày hôm nay hoặc hôm qua>.db.gz mới hơn bản của hôm trước
ls -lt ~/pokepoke-backups/ | head -n 3
# [MAC] log của lần chạy tự động (mong đợi: dòng "pull-backup: latest ... OK")
tail -n 5 ~/Library/Logs/pokepoke-pull-backup.log
```

### (d) (khuyến nghị) diễn tập `migrate.md` trên một VPS tạm tính giờ

Thuê một VPS Ubuntu 24.04 tính theo giờ (Vultr / DigitalOcean, Singapore, ~vài cent mỗi giờ). **Hạn chế cần biết**: `Caddyfile`, `deploy.sh` và `smoke.sh` dùng đúng 3 tên miền `pokepoke-{dev,qa,prod}.duckdns.org`; chưa có cách đặt tên miền khác. Nên có hai mức diễn tập:

1. **Không gián đoạn (khuyên dùng)**: làm **A.1 → A.6** trên VPS tạm, **không đổi DNS**. Việc này chứng minh trên máy trắng: `provision.sh --root-host` chạy trọn, `bootstrap.sh` dựng đủ và chạy lại thì "không có gì để đổi", `copy-secrets.sh` chuyển 6 file secret từ VPS thật (nhớ lưu mật khẩu `deploy` mới đặt). Đo thời gian từng bước ghi lại để cập nhật mục 0.1 nếu lệch nhiều.
2. **Đầy đủ (chấp nhận gián đoạn dev / qa / prod vài chục phút)**: làm tiếp A.7 → A.12 với 3 tên miền thật trỏ tạm sang VPS tạm; xong thì đổi IP DuckDNS **về VPS thật** rồi kiểm app. Chỉ làm khi chấp nhận.

Xong: hủy VPS tạm ở trang nhà cung cấp, xóa alias `pokepoke-new*` khỏi `~/.ssh/config`, `ssh-keygen -R <IP tạm>`.

---

## Phụ lục: tham số các script

| Script | Chạy ở | Cách dùng | Ghi chú |
|---|---|---|---|
| `deploy/bootstrap.sh` | VPS (root) | `sudo bash bootstrap.sh [--dry-run] [--full-upgrade]` | thường chạy qua `provision.sh`; mã thoát 0 / 1 lỗi / 2 dùng sai / 3 thiếu secret |
| `deploy/provision.sh` | Mac | `provision.sh <deploy-host> [--root-host H] [--from copy\|bootstrap\|deploy\|smoke] [--to ...] [--dry-run] [--full-upgrade] [--skip-dns-check]` | |
| `deploy/copy-secrets.sh` | Mac | `copy-secrets.sh <old-host> <new-host> [--force]` | |
| `deploy/restore.sh` | Mac | `restore.sh <host> <env> <file.db.gz>` hoặc `restore.sh <host> <env> --undo` | `prod` hỏi xác nhận |
| `deploy/pull-backup.sh` | Mac | `pull-backup.sh` (biến `SSH_HOST`, `LOCAL_DIR`, `STALE_DAYS`) | mã 3 = bản mới nhất quá cũ |
| `deploy/launchd/install.sh` | Mac | `install.sh [--status \| --uninstall \| --print]` | |
| `deploy/test/run.sh` | Mac / CI | `make deploy-check` | kiểm local mọi script ở trên (ssh giả, SQLite tạm) |

Phần bootstrap bằng tay (nếu cần hiểu từng lệnh): [bootstrap.md](bootstrap.md) (phụ lục) và [docs/vps-setup.md](../docs/vps-setup.md).
