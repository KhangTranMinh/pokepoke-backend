# Dựng lại VPS từ đầu (D01 + D02 + D03 + D11)

> Dùng khi cài lại hệ điều hành hoặc chuyển nhà cung cấp. Bản rút gọn của [docs/vps-setup.md §13](../docs/vps-setup.md#13-dựng-lại-từ-đầu-tóm-tắt-lệnh) + [install.md](install.md). Giải thích từng lệnh: [docs/vps-setup.md](../docs/vps-setup.md). Toàn bộ do **user** chạy. Thời gian ~30 phút.
>
> Chuẩn bị: VPS mới Ubuntu 24.04 + IPv4; mở 80 / 443 ở tường lửa nhà cung cấp; sửa IP của 3 tên miền trên DuckDNS; sửa IP trong `~/.ssh/config` (alias `pokepoke`, `pokepoke-root`).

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

Kiểm tra theo [vps-setup.md §8](../docs/vps-setup.md#8-kiểm-tra-cuối-cùng-từ-bên-ngoài).

## 2. D02: Caddy + HTTPS

Làm [install.md mục D02](install.md#d02-caddy--https-cho-3-tên-miền) bước 0–2 (cài Caddy từ kho chính thức, `/var/log/caddy`, thư mục ảnh), rồi **mục D11** thay cho bước 3: `scp` + cài `deploy/caddy/sites/pokepoke.caddy` vào `/etc/caddy/sites/` TRƯỚC, file gốc `deploy/Caddyfile` (chỉ `import sites/*.caddy`) SAU, `validate`, `reload`. Nếu VPS có app khác, cài thêm file site của app đó (do repo của nó quản lý). Cert Let's Encrypt cần DNS đã trỏ đúng IP mới và cổng 80 / 443 mở. Đạt khi 3 tên miền trả `502` qua HTTPS không lỗi cert.

## 3. D03: backend

Làm [install.md mục D03](install.md#d03-systemd--deploy-tay) theo thứ tự: user `pokepoke` + thư mục, env file (`/etc/pokepoke/<env>.env`, 600, có `DB_PATH` từ B02; **sao lại giá trị đã có** như `GOOGLE_CLIENT_IDS` từ nơi bạn lưu), unit systemd, `deploy/deploy.sh dev`, rồi `qa` / `prod` cùng version, `systemctl enable`.

## 4. Sau D03: dữ liệu

- **prod**: restore DB từ backup (khi D05 xong: `deploy/restore.md`); trước đó DB mới tự tạo.
- dev / qa: để backend tự sync lại catalog và ảnh.
- Secret Phase 2 (`DATA_KEY`, `OTP_KEY`...) lấy lại từ password manager, **không** sinh mới (mất key cũ thì không giải mã được dữ liệu cũ).
- Kiểm cuối: `deploy/smoke.sh https://pokepoke-<env>.duckdns.org` cho 3 env; `sudo ss -tlnp | grep pokepoke` chỉ thấy `127.0.0.1`.
