> **Lưu trữ lịch sử, không còn dùng; xem [docs/ops/runbook.md](../ops/runbook.md).** Đường dẫn file trong nội dung là bố cục cũ.

# Cài đặt trên VPS

> User chạy các lệnh dưới đây trên VPS (`ssh pokepoke`). Agent không đổi gì trên VPS. Mục D03 (systemd, deploy) và D11 (Caddy nhiều app) ở cuối file. Giải thích chi tiết từng lệnh của D01–D02 nằm trong [docs/vps-setup.md](vps-setup.md); sau khi D03 xong, nhật ký D03 được thêm vào đó.

## D02: Caddy + HTTPS cho 3 tên miền

Mục tiêu: `https://pokepoke-{dev,qa,prod}.duckdns.org` có cert Let's Encrypt hợp lệ, `http://` tự chuyển sang `https://`. Backend chưa chạy (D03) nên đường dẫn qua proxy trả **502**; đó là đúng ở bước này.

### 0. Điều kiện

- DuckDNS cả 3 tên miền trỏ `221.121.0.96`: `dig +short pokepoke-dev.duckdns.org` (tương tự qa, prod).
- Cổng 80 và 443 mở ở **cả** tường lửa nhà cung cấp lẫn `ufw` (D01): `sudo ufw status` phải có 80 và 443. Cổng 80 bắt buộc để Let's Encrypt xác thực (HTTP-01).

### 1. Cài Caddy từ kho apt chính thức

Theo https://caddyserver.com/docs/install (mục Debian, Ubuntu, Raspbian; kiểm tra lại trang này nếu lệnh lỗi):

```sh
sudo apt install --yes debian-keyring debian-archive-keyring apt-transport-https curl
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | sudo tee /etc/apt/sources.list.d/caddy-stable.list
sudo chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg
sudo chmod o+r /etc/apt/sources.list.d/caddy-stable.list
sudo apt update
sudo apt install caddy
caddy version
systemctl is-active caddy      # active (gói tự tạo user `caddy` và service systemd)
```

Gói chạy Caddy bằng user `caddy`, đọc `/etc/caddy/Caddyfile`, tự gia hạn cert.

### 2. Tạo thư mục log và ảnh

```sh
sudo install -d -m 755 -o caddy -g caddy /var/log/caddy      # Caddy ghi access log vào đây
for env in dev qa prod; do
  sudo install -d -m 755 /srv/pokepoke/$env/images           # Caddy (user caddy) chỉ cần đọc; D03 đổi owner sang `pokepoke` (mục D03 bước 1)
done
```

Thư mục ảnh quyền 755 và file ảnh 644 (backend ghi, D03: `UMask=0022`) để `caddy` đọc được. Caddy **không** cần quyền ghi vào ảnh.

### 3. Chép Caddyfile, kiểm tra, nạp

> **Đã thay bằng D11** (cuối file): từ D11, `deploy/Caddyfile` chỉ là file gốc `import sites/*.caddy` và cấu hình pokepoke nằm ở `deploy/caddy/sites/pokepoke.caddy`. Khi dựng lại từ đầu, làm bước 0–2 ở đây rồi nhảy sang mục D11; các lệnh dưới đây là bản D02 gốc (log `<env>.access.log`) chỉ để tham khảo.

Từ Mac, đẩy file lên rồi trên VPS cài vào `/etc/caddy`:

```sh
# Mac (trong thư mục repo)
scp deploy/Caddyfile pokepoke:/tmp/Caddyfile
# VPS
sudo install -m 644 -o root -g root /tmp/Caddyfile /etc/caddy/Caddyfile
caddy fmt --diff /etc/caddy/Caddyfile                         # không in thay đổi nào là chuẩn
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile   # phải in "Valid configuration" (chạy bằng user caddy để mở được file log)
sudo systemctl reload caddy
journalctl -u caddy -n 50 --no-pager                          # tìm "certificate obtained successfully" cho 3 tên miền
```

`reload` không ngắt kết nối đang có; cấu hình lỗi thì Caddy giữ cấu hình cũ.

(Tùy chọn) Muốn Let's Encrypt gửi email khi cert có vấn đề: thêm vào **đầu** `/etc/caddy/Caddyfile` trên VPS khối `{ email <email-của-bạn> }`. Không commit email vào repo public.

### 4. DoD: kiểm tra

Chạy từ Mac (hoặc VPS), lần lượt `dev`, `qa`, `prod`:

```sh
for env in dev qa prod; do
  echo "== $env"
  curl -sSI https://pokepoke-$env.duckdns.org | head -n 1          # HTTP/2 502 là đúng khi chưa có backend; không được có lỗi cert
  curl -sSI http://pokepoke-$env.duckdns.org | grep -iE '^(HTTP|location)'   # 308 + location: https://...
  echo | openssl s_client -connect pokepoke-$env.duckdns.org:443 -servername pokepoke-$env.duckdns.org 2>/dev/null \
    | openssl x509 -noout -issuer -dates                           # issuer Let's Encrypt, ngày còn hạn
done
```

Đạt khi: `curl` HTTPS không báo lỗi chứng chỉ (không cần `-k`), HTTP chuyển sang HTTPS, `caddy validate` sạch. Sau đó xem thử một dòng `sudo tail -n 1 /var/log/caddy/dev.access.log` (từ D11 tên là `pokepoke-dev.access.log`) (JSON, không có header `Authorization`).

### Xử lý sự cố

- **Không lấy được cert** (`journalctl -u caddy` có lỗi ACME / timeout): kiểm tra theo thứ tự (1) `dig +short <tên miền>` ra `221.121.0.96`; (2) cổng 80 / 443 mở ở trang quản lý nhà cung cấp **và** `sudo ufw status`; (3) từ máy ngoài `curl -I http://<tên miền>` có tới được Caddy không.
- **Rate limit của Let's Encrypt** (thử lại nhiều lần mà vẫn lỗi): đừng thử liên tục. Tạm thêm vào khối global đầu Caddyfile `acme_ca https://acme-staging-v02.api.letsencrypt.org/directory` để thử bằng CA staging (cert staging **không** được tin, `curl` sẽ báo lỗi cert; chỉ dùng để xem quy trình có chạy). Xong thì bỏ dòng đó, reload, chờ hết hạn mức rồi lấy cert thật.
- **`permission denied` ghi log**: `/var/log/caddy` phải thuộc `caddy:caddy`.
- **Lỗi cú pháp sau khi sửa**: `caddy validate` trước khi `reload`; lỗi thì Caddy vẫn chạy cấu hình cũ.

---

## D03: systemd + deploy tay

Mục tiêu: backend bản B01 (`/health/live`) chạy cả 3 môi trường dưới systemd, sống sau reboot, deploy / rollback bằng `deploy/deploy.sh`. Thiết kế: [docs/deploy.md](../ops/deploy.md) §5, §8.

Ghi chú:
- User `deploy` **cần mật khẩu** khi `sudo` (D01; chưa có sudoers không mật khẩu, việc đó là D16). `deploy.sh` gom mọi lệnh sudo vào **một** phiên `ssh -t` nên chỉ nhập mật khẩu **một lần** mỗi lần deploy.
- Dòng bắt đầu bằng `#` là chú thích: mỗi lệnh có một dòng nói nó làm gì và vì sao.

### 1. User hệ thống + thư mục (VPS, một lần)

```sh
# User chạy backend: --system = UID thấp, không hết hạn; --no-create-home = không có /home;
# --shell nologin = không đăng nhập được. Vì sao: backend bị chiếm quyền thì kẻ tấn công chỉ có quyền của user này (không sudo, không đọc env file).
sudo useradd --system --no-create-home --shell /usr/sbin/nologin pokepoke

for env in dev qa prod; do
  # Thư mục chứa symlink current/previous: root sở hữu, pokepoke chỉ cần chạy (đọc) binary bên trong.
  sudo install -d -m 755 -o root -g root /opt/pokepoke/$env
  # DB SQLite: chỉ pokepoke vào được (700), vì có dữ liệu user.
  sudo install -d -m 700 -o pokepoke -g pokepoke /var/lib/pokepoke/$env
  # Ảnh: D02 đã tạo thư mục (root:root); đổi owner để backend ghi được. 755 để Caddy (user khác) đọc được.
  sudo install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/$env/images
done

# Nơi mỗi bản build (dùng chung cho mọi env).
sudo install -d -m 755 /opt/pokepoke/releases
# Env file: chỉ root vào được thư mục (systemd đọc bằng root trước khi hạ quyền).
sudo install -d -m 700 /etc/pokepoke
# Backup DB prod (D05 dùng): root sở hữu, nhóm deploy đọc được để kéo về Mac.
sudo install -d -m 750 -o root -g deploy /var/backups/pokepoke

id pokepoke                                 # có uid/gid, không phải user thường
ls -ld /opt/pokepoke/* /var/lib/pokepoke/* /srv/pokepoke/*/images /etc/pokepoke   # kiểm owner / quyền
```

### 2. Env file (Mac → VPS)

Mẫu không chứa bí mật (`deploy/env/<env>.env.example`); từ B02 có thêm `DB_PATH=/var/lib/pokepoke/<env>/pokepoke.db` (backend **không khởi động** nếu thiếu; env file đã có trên VPS phải thêm dòng này trước khi deploy B02).

Thêm `DB_PATH` vào env file **đã có** trên VPS (idempotent). Phải dùng `sudo grep`: `/etc/pokepoke` là root 700 nên `grep` không sudo luôn fail và dòng sẽ bị thêm lại mỗi lần chạy.

```sh
# VPS: nếu env file chưa có dòng DB_PATH= thì thêm vào cuối (tee -a = nối thêm; sudo vì /etc/pokepoke chỉ root vào được).
for env in dev qa prod; do
  sudo grep -q '^DB_PATH=' /etc/pokepoke/$env.env \
    || echo "DB_PATH=/var/lib/pokepoke/$env/pokepoke.db" | sudo tee -a /etc/pokepoke/$env.env >/dev/null
done
# Kiểm: mỗi file đúng MỘT dòng (3 dòng "1"); nếu có "2" thì xóa dòng trùng bằng sudo nano
for env in dev qa prod; do sudo grep -c '^DB_PATH=' /etc/pokepoke/$env.env; done
```

```sh
# Mac: chép 3 mẫu lên /tmp của VPS (deploy không ghi được /etc/pokepoke)
for env in dev qa prod; do scp deploy/env/$env.env.example pokepoke:/tmp/$env.env; done
# VPS: đặt vào đúng chỗ. install = cp + đặt owner/quyền; 600 = chỉ root đọc/ghi (sau này env file chứa cấu hình nhạy cảm).
for env in dev qa prod; do sudo install -m 600 -o root -g root /tmp/$env.env /etc/pokepoke/$env.env; done
rm -f /tmp/dev.env /tmp/qa.env /tmp/prod.env      # dọn bản tạm
sudo ls -l /etc/pokepoke                          # 3 file, root root, -rw-------
```

(Không cần `cat` các file này; sau này thêm biến vào đúng file bằng `sudo nano /etc/pokepoke/<env>.env`.)

### 3. Unit systemd

```sh
# Mac
scp deploy/pokepoke-backend@.service pokepoke:/tmp/pokepoke-backend@.service
# VPS
# Đặt unit vào thư mục của admin (/etc/systemd/system); 644 root:root là quyền chuẩn của unit file.
sudo install -m 644 -o root -g root /tmp/pokepoke-backend@.service /etc/systemd/system/pokepoke-backend@.service
rm -f /tmp/pokepoke-backend@.service
# Kiểm cú pháp / tên directive (Mac không có systemd-analyze nên kiểm ở đây). Bản chưa deploy sẽ cảnh báo
# "Command /opt/pokepoke/dev/current/pokepoke-backend is not executable": bình thường, hết sau lần deploy đầu.
# Mọi cảnh báo / lỗi khác (directive lạ, đường dẫn sai) thì báo lại.
systemd-analyze verify pokepoke-backend@dev.service
# Bảo systemd đọc lại các file unit (bắt buộc sau mỗi lần thêm / sửa unit).
sudo systemctl daemon-reload
```

### 4. Deploy lần đầu (Mac)

Chạy trên `main` đã pull, working tree sạch. Mỗi lệnh build (hoặc dùng lại bản có sẵn), `scp`, đổi symlink, restart, rồi chạy `smoke.sh`; sudo hỏi mật khẩu một lần.

```sh
git switch main && git pull --ff-only
deploy/deploy.sh dev                      # build từ commit hiện tại -> dev; in "deployed <version>"
V=$(git rev-parse --short HEAD)           # chính là <version> vừa deploy
deploy/deploy.sh qa $V                    # dùng lại ĐÚNG binary đã thử ở dev (không build lại)
deploy/deploy.sh prod $V
```

Mỗi lần kết thúc bằng `smoke OK: https://pokepoke-<env>.duckdns.org`. Nếu `smoke FAILED`, script in sẵn lệnh rollback (`deploy/deploy.sh <env> --rollback`); xem log: `ssh pokepoke journalctl -u pokepoke-backend@<env> -n 50 --no-pager`.

### 5. Tự chạy khi khởi động (VPS)

```sh
# enable = tạo liên kết để systemd tự start unit khi máy khởi động (restart ở deploy.sh chỉ chạy ngay, không bật lúc boot).
sudo systemctl enable pokepoke-backend@dev pokepoke-backend@qa pokepoke-backend@prod
systemctl is-enabled pokepoke-backend@{dev,qa,prod}       # enabled x3
systemctl status pokepoke-backend@dev --no-pager          # active (running); dòng cuối log có version
```

### 6. DoD: kiểm tra

1. **Smoke xanh cả 3 env** (Mac):
   ```sh
   for env in dev qa prod; do deploy/smoke.sh https://pokepoke-$env.duckdns.org; done   # 3 dòng "smoke OK"
   ```
2. **Chỉ nghe ở `127.0.0.1`** (VPS):
   ```sh
   # -t TCP, -l đang listen, -n số (không dịch tên), -p tiến trình (cần sudo để thấy tiến trình của user khác).
   sudo ss -tlnp | grep pokepoke    # 127.0.0.1:8081, :8082, :8083; KHÔNG được có 0.0.0.0 hay [::]
   ```
3. **Rollback**: cần có hai bản khác nhau. Deploy một bản thứ hai lên dev (sửa nhỏ bất kỳ rồi commit, hoặc `ALLOW_DIRTY=1 deploy/deploy.sh dev` để thử nhanh), rồi:
   ```sh
   ssh pokepoke 'readlink /opt/pokepoke/dev/current /opt/pokepoke/dev/previous'   # hai version khác nhau
   # Rollback (cũng là lệnh deploy.sh in ra khi smoke fail): một phiên ssh -t hoán đổi current <-> previous, restart, rồi smoke.
   deploy/deploy.sh dev --rollback
   ssh pokepoke 'readlink /opt/pokepoke/dev/current /opt/pokepoke/dev/previous'   # current = bản cũ, previous = bản vừa rollback
   deploy/deploy.sh dev --rollback                                                 # chạy lần nữa = tiến lên lại bản mới
   ```
   Hoán đổi (không sao chép) nên cả hai bản luôn được symlink trỏ tới, không bị dọn, và quay đi quay lại được. Từ chối nếu chưa có `previous` hoặc `current == previous`.
4. **Sống sau reboot** (VPS): `sudo reboot`, chờ ~1 phút, SSH lại, rồi:
   ```sh
   systemctl is-active pokepoke-backend@{dev,qa,prod}        # active x3
   uptime -p                                                 # xác nhận máy vừa khởi động lại
   ```
   và chạy lại smoke 3 env từ Mac.
5. **Sandbox đã áp** (tùy chọn): `systemctl show pokepoke-backend@dev -p User -p NoNewPrivileges -p ProtectSystem`; `systemd-analyze security pokepoke-backend@dev` cho điểm đánh giá.

### Xử lý sự cố (D03)

- `status=226/NAMESPACE`: một đường dẫn trong `ReadWritePaths` chưa tồn tại → làm lại bước 1.
- `status=203/EXEC`: chưa deploy (không có `current`) hoặc binary không chạy được (sai kiến trúc).
- `status=1` + log "ENV is required": env file thiếu / sai (`sudo cat` được phép với bạn, đừng dán nội dung vào chỗ công khai).
- Smoke 502 từ Caddy: backend chưa nghe cổng (kiểm `ADDR` trong env file khớp port của Caddyfile 8081 / 8082 / 8083).
- Xem log: `journalctl -u pokepoke-backend@<env> -f`.

---

## D11: Caddy cho nhiều app

Mục tiêu: `/etc/caddy/Caddyfile` chỉ còn `import sites/*.caddy`; cấu hình pokepoke nằm ở `/etc/caddy/sites/pokepoke.caddy`; log đổi sang `/var/log/caddy/pokepoke-<env>.access.log`. Nhờ vậy app thứ hai (`hanzi-khang.duckdns.org`...) thả thêm file vào `sites/` mà không đè pokepoke. Quy ước: [docs/deploy.md §7.1](../ops/deploy.md#71-quy-ước-nhiều-app-trên-một-vps). Chỉ đổi cấu hình Caddy: backend không bị đụng, site không gián đoạn (`reload`).

Thứ tự bắt buộc: cài `sites/pokepoke.caddy` **trước**, file gốc **sau**. File gốc mới thay hẳn file cũ (file cũ đang chứa 3 site); nếu cài gốc trước khi có `sites/pokepoke.caddy` thì glob rỗng và reload sẽ gỡ cả 3 site.

### 1. Đẩy 2 file lên VPS

```sh
# [MAC] (thư mục repo; main đã pull) chép file site pokepoke vào /tmp của VPS (deploy không ghi được /etc/caddy nên đi vòng qua /tmp)
scp deploy/caddy/sites/pokepoke.caddy pokepoke:/tmp/pokepoke.caddy
# [MAC] chép file gốc mới
scp deploy/Caddyfile pokepoke:/tmp/Caddyfile.new
```

### 2. Cài vào /etc/caddy, kiểm, nạp

```sh
# [VPS] tạo thư mục sites (nơi mọi app thả file .caddy); 755 để user caddy đọc được
sudo install -d -m 755 /etc/caddy/sites
# [VPS] cài file site pokepoke TRƯỚC (chưa ai import nên chưa có tác dụng; install = cp + đặt chủ/quyền)
sudo install -m 644 -o root -g root /tmp/pokepoke.caddy /etc/caddy/sites/pokepoke.caddy
# [VPS] (tùy chọn, an toàn) lưu bản gốc cũ để quay lại nếu cần
sudo cp /etc/caddy/Caddyfile /etc/caddy/Caddyfile.d02.bak
# [VPS] cài file gốc mới SAU (từ giờ nó import sites/*.caddy)
sudo install -m 644 -o root -g root /tmp/Caddyfile.new /etc/caddy/Caddyfile
# [VPS] kiểm định dạng (không in thay đổi nào là chuẩn; chỉ là vệ sinh)
caddy fmt --diff /etc/caddy/Caddyfile
caddy fmt --diff /etc/caddy/sites/pokepoke.caddy
# [VPS] kiểm cấu hình bằng user caddy (mở được file log); phải in "Valid configuration", KHÔNG được có cảnh báo "No files matching import glob"
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
# [VPS] nạp lại không ngắt kết nối; cấu hình lỗi thì Caddy giữ bản cũ
sudo systemctl reload caddy
# [VPS] xem log Caddy có lỗi gì sau reload không
journalctl -u caddy -n 30 --no-pager
# [VPS] dọn file tạm
rm -f /tmp/pokepoke.caddy /tmp/Caddyfile.new
```

Nếu `validate` lỗi: **đừng reload**; khôi phục `sudo cp /etc/caddy/Caddyfile.d02.bak /etc/caddy/Caddyfile` (site cũ vẫn chạy vì chưa reload) rồi báo lại thông điệp lỗi.

### 3. DoD: kiểm tra

```sh
# [MAC] 3 tên miền vẫn HTTPS, /health/live = 200 (3 dòng "smoke OK")
for env in dev qa prod; do deploy/smoke.sh https://pokepoke-$env.duckdns.org; done
# [VPS] log mới đang được ghi: 3 file pokepoke-<env>.access.log, kích thước tăng sau khi chạy smoke
sudo ls -l /var/log/caddy
# [VPS] một dòng log JSON (kiểm không có header Authorization)
sudo tail -n 1 /var/log/caddy/pokepoke-dev.access.log
# [VPS] sau khi chắc chắn, xóa log cũ không còn được ghi (dev.access.log, qa.access.log, prod.access.log và bản xoay vòng .gz / số)
sudo rm -f /var/log/caddy/dev.access.log* /var/log/caddy/qa.access.log* /var/log/caddy/prod.access.log*
# [VPS] (sau vài ngày, tùy chọn) xóa bản sao lưu file gốc cũ
sudo rm -f /etc/caddy/Caddyfile.d02.bak
```

Đạt khi: `validate` sạch, `reload` không lỗi, smoke xanh cả 3 env, có 3 file `pokepoke-<env>.access.log` đang tăng. Việc thêm app thứ hai (file `sites/hanzi.caddy`...) do repo của app đó làm.
