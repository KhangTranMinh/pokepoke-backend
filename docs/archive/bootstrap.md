> **Lưu trữ lịch sử, không còn dùng; xem [docs/ops/runbook.md](../ops/runbook.md).** Đường dẫn file trong nội dung là bố cục cũ.

# Dựng lại VPS từ đầu (D01 + D02 + D03 + D05 + D11)

> **Từ D14 làm bằng script**, không dán lệnh tay: xem [migrate.md](../ops/runbook.md) (3 kịch bản: chuyển VPS khi VPS cũ còn sống / VPS cũ đã chết / chỉ restore DB). Tóm tắt:
>
> ```sh
> # Mac: máy trắng (chỉ root vào được). Chép file, chạy bootstrap.sh, rồi deploy dev / qa / prod + smoke
> deploy/provision.sh pokepoke-new --root-host pokepoke-new-root --full-upgrade
> # Mac: máy đã có user deploy
> deploy/provision.sh pokepoke
> # kiểm máy hiện tại mà không đổi gì
> deploy/provision.sh pokepoke --dry-run
> ```
>
> `deploy/bootstrap.sh` (chạy trên VPS bằng `sudo`, idempotent, có `--dry-run`) làm mọi việc ở các mục 1–3 dưới đây và **không** sinh / đọc secret: thiếu `/etc/pokepoke/<env>.env`, `<env>-fcm.json` hoặc dòng `JWT_SIGNING_KEYS` trong env file ([jwt-key.md](../ops/runbook.md#5-khóa-ký-jwt-thêm--xoay--bỏ-khóa-cũ)) thì nó dừng với mã 3 và chỉ cách đưa lên.
>
> **Phần còn lại của file này là phụ lục**: bản lệnh tay tương đương, để hiểu từng bước hoặc làm tay khi script không dùng được. Giải thích từng lệnh: [docs/vps-setup.md](vps-setup.md). Thời gian bằng tay ~30 phút.
>
> Chuẩn bị (cả hai cách): VPS mới Ubuntu 24.04 + IPv4; mở 80 / 443 ở tường lửa nhà cung cấp; sửa IP của 3 tên miền trên DuckDNS; sửa IP trong `~/.ssh/config` (alias `pokepoke`, `pokepoke-root`).

## 1. D01: máy sạch + an toàn

```sh
# Mac (đã có key thì bỏ qua ssh-keygen)
ssh-keygen -t ed25519 -C "pokepoke-vps" -f ~/.ssh/pokepoke_vps
ssh-keygen -R <IP cũ>                              # xóa dấu vân tay máy cũ (tránh cảnh báo host key đổi)
ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@<IP>

# VPS, bằng root
export DEBIAN_FRONTEND=noninteractive
apt update && apt full-upgrade -y
apt install -y ufw fail2ban unattended-upgrades sqlite3 curl cron rsync
adduser deploy && usermod -aG sudo deploy
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys
fallocate -l 1G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab
echo 'vm.swappiness=10' > /etc/sysctl.d/99-swap.conf && sysctl -p /etc/sysctl.d/99-swap.conf
timedatectl set-timezone UTC
reboot

# VPS, bằng deploy (giữ một phiên SSH mở!)
sudo ufw default deny incoming && sudo ufw default allow outgoing
sudo ufw allow OpenSSH && sudo ufw allow 80,443/tcp && sudo ufw enable
printf 'PermitRootLogin no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n' \
  | sudo tee /etc/ssh/sshd_config.d/10-hardening.conf >/dev/null
sudo sshd -t && sudo systemctl restart ssh        # thử ssh ở cửa sổ mới trước khi đóng phiên này
sudo systemctl enable --now fail2ban
printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' \
  | sudo tee /etc/apt/apt.conf.d/20auto-upgrades >/dev/null
sudo systemctl enable --now unattended-upgrades
```

Kiểm tra theo [vps-setup.md §8](vps-setup.md#8-kiểm-tra-cuối-cùng-từ-bên-ngoài).

## 2. D02: Caddy + HTTPS

Làm [install.md mục D02](install.md#d02-caddy--https-cho-3-tên-miền) bước 0–2 (cài Caddy từ kho chính thức, `/var/log/caddy`, thư mục ảnh), rồi **mục D11** thay cho bước 3: `scp` + cài `deploy/caddy/sites/pokepoke.caddy` vào `/etc/caddy/sites/` TRƯỚC, file gốc `deploy/Caddyfile` (chỉ `import sites/*.caddy`) SAU, `validate`, `reload`. Nếu VPS có app khác, cài thêm file site của app đó (do repo của nó quản lý). Cert Let's Encrypt cần DNS đã trỏ đúng IP mới và cổng 80 / 443 mở. Đạt khi 3 tên miền trả `502` qua HTTPS không lỗi cert.

## 3. D03: backend

Làm [install.md mục D03](install.md#d03-systemd--deploy-tay) theo thứ tự: user `pokepoke` + thư mục, env file (`/etc/pokepoke/<env>.env`, 600, có `DB_PATH` từ B02; **sao lại giá trị đã có** như `GOOGLE_CLIENT_IDS` từ nơi bạn lưu), unit systemd, `deploy/deploy.sh dev`, rồi `qa` / `prod` cùng version, `systemctl enable`.

## 4. Sau D03: dữ liệu

- **prod**: restore DB từ backup: `deploy/restore.sh <host> prod <file.db.gz>` ([restore.md](../ops/runbook.md#c5-bản-lệnh-tay-tương-đương-không-có-mac--script-hoặc-để-hiểu-từng-bước), [migrate.md kịch bản C](../ops/runbook.md#3-kịch-bản-c-chỉ-restore-db)); DB mới tự tạo nếu không restore.
- dev / qa: để backend tự sync lại catalog và ảnh.
- Secret Phase 2 (`DATA_KEY`, `OTP_KEY`...) lấy lại từ password manager, **không** sinh mới (mất key cũ thì không giải mã được dữ liệu cũ).
- Kiểm cuối: `deploy/smoke.sh https://pokepoke-<env>.duckdns.org` cho 3 env; `sudo ss -tlnp | grep pokepoke` chỉ thấy `127.0.0.1`.
