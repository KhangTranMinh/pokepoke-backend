# Cài đặt trên VPS

> User chạy các lệnh dưới đây trên VPS (`ssh pokepoke`). Agent không đổi gì trên VPS. File này được D03 mở rộng thêm (systemd, deploy).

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
  sudo install -d -m 755 /srv/pokepoke/$env/images           # Caddy (user caddy) chỉ cần đọc; D03 đổi owner sang `pokepoke`
done
```

Thư mục ảnh quyền 755 và file ảnh 644 (backend ghi, D03: `UMask=0022`) để `caddy` đọc được. Caddy **không** cần quyền ghi vào ảnh.

### 3. Chép Caddyfile, kiểm tra, nạp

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

Đạt khi: `curl` HTTPS không báo lỗi chứng chỉ (không cần `-k`), HTTP chuyển sang HTTPS, `caddy validate` sạch. Sau đó xem thử một dòng `sudo tail -n 1 /var/log/caddy/dev.access.log` (JSON, không có header `Authorization`).

### Xử lý sự cố

- **Không lấy được cert** (`journalctl -u caddy` có lỗi ACME / timeout): kiểm tra theo thứ tự (1) `dig +short <tên miền>` ra `221.121.0.96`; (2) cổng 80 / 443 mở ở trang quản lý nhà cung cấp **và** `sudo ufw status`; (3) từ máy ngoài `curl -I http://<tên miền>` có tới được Caddy không.
- **Rate limit của Let's Encrypt** (thử lại nhiều lần mà vẫn lỗi): đừng thử liên tục. Tạm thêm vào khối global đầu Caddyfile `acme_ca https://acme-staging-v02.api.letsencrypt.org/directory` để thử bằng CA staging (cert staging **không** được tin, `curl` sẽ báo lỗi cert; chỉ dùng để xem quy trình có chạy). Xong thì bỏ dòng đó, reload, chờ hết hạn mức rồi lấy cert thật.
- **`permission denied` ghi log**: `/var/log/caddy` phải thuộc `caddy:caddy`.
- **Lỗi cú pháp sau khi sửa**: `caddy validate` trước khi `reload`; lỗi thì Caddy vẫn chạy cấu hình cũ.
