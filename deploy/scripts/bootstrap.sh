#!/usr/bin/env bash
# Dựng VPS Ubuntu 22.04 / 24.04 cho Poke Poke (D01 + D02 + D03 + D05 + D11 + D16 + D17 gộp lại). Chạy trên VPS bằng root:
#   sudo bash bootstrap.sh [--dry-run] [--full-upgrade] [--password-stdin]
#
# IDEMPOTENT: mỗi bước = kiểm trạng thái hiện tại -> đúng rồi thì in "ok: ...", chưa đúng thì in "change: ..."
# và (trừ --dry-run) làm cho đúng. Chạy lại bao nhiêu lần cũng không hỏng, không đổi gì nếu mọi thứ đã đúng.
#   --dry-run       chỉ kiểm + in "change: ..." cho việc SẼ làm, không ghi gì lên hệ thống
#   --full-upgrade  chạy thêm `apt full-upgrade` (không kiểm được trạng thái nên mặc định không chạy; VPS mới nên chạy)
#   --password-stdin  deploy chưa có mật khẩu thì đặt bằng dòng đầu của stdin (provision.sh), không hỏi `passwd`
#
# Script KHÔNG tạo / sinh / in secret: chỉ kiểm /etc/pokepoke/<env>.env và <env>-fcm.json tồn tại, root:root 600,
# và <env>.env có dòng JWT_SIGNING_KEYS= với giá trị khác rỗng (grep -q, không in nội dung).
# /etc/pokepoke/monitoring.env (URL ping healthchecks.io) là TÙY CHỌN: thiếu chỉ cảnh báo.
# KHÔNG đụng file Caddy của app khác (/etc/caddy/sites/*.caddy khác pokepoke.caddy), KHÔNG xóa rule ufw nào.
#
# Thoát: 0 = xong; 1 = lỗi; 2 = dùng sai; 3 = hệ thống đã đúng nhưng THIẾU file secret (xem hướng dẫn in ra).
#
# File nguồn (Caddyfile, pokepoke.caddy, unit, backup-prod.sh, pokepoke-release, pokepoke-ci-gate, sudoers, lib-ping.sh, env-url.sh, vps-health.sh + unit / timer): bố cục phẳng khi provision.sh chép lên (các file
# cạnh script), hoặc bố cục repo (script ở deploy/scripts/, config ở deploy/config/).
#
# Biến môi trường (CHỈ để thử trên Mac / CI, không dùng trên VPS):
#   BOOTSTRAP_ROOT  tiền tố cho mọi đường dẫn (vd. thư mục tạm). Chỉ chạy được cùng --dry-run, không cần root,
#                   bỏ qua kiểm owner (không chown được ngoài root).
#   BOOTSTRAP_SRC   thư mục chứa file nguồn (mặc định: thư mục của script)
set -euo pipefail

ROOT=${BOOTSTRAP_ROOT:-}
SRC=${BOOTSTRAP_SRC:-$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)}
DRY=0
FULL_UPGRADE=0
PASSWORD_STDIN=0
NEW_PASSWORD=""
ENVS="dev qa prod"
CHANGES=0
MISSING_SECRETS=""
MISSING_JWT=""

usage() {
  echo "usage: sudo bash $0 [--dry-run] [--full-upgrade] [--password-stdin]" >&2
  exit 2
}

for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY=1 ;;
    --full-upgrade) FULL_UPGRADE=1 ;;
    --password-stdin) PASSWORD_STDIN=1 ;;
    -h | --help) usage ;;
    *) usage ;;
  esac
done

if [ -n "$ROOT" ]; then
  [ "$DRY" = 1 ] || { echo "BOOTSTRAP_ROOT chỉ dùng được cùng --dry-run" >&2; exit 2; }
elif [ "$(id -u)" -ne 0 ]; then
  echo "bootstrap.sh cần quyền root (kể cả --dry-run, vì /etc/pokepoke chỉ root đọc được). Chạy: sudo bash $0 $*" >&2
  exit 2
fi

# đọc mật khẩu TRƯỚC mọi lệnh khác (apt... có thể đọc stdin), rồi đóng stdin
if [ "$PASSWORD_STDIN" = 1 ]; then
  IFS= read -r NEW_PASSWORD || true
  exec < /dev/null
fi

SCRATCH=$(mktemp -d)
trap 'rm -rf "$SCRATCH"' EXIT

# ---------- tiện ích ----------

p() { printf '%s%s' "$ROOT" "$1"; } # đường dẫn thật = tiền tố + đường dẫn tuyệt đối
have() { command -v "$1" > /dev/null 2>&1; }
ok() { echo "ok: $*"; }
note() { echo "note: $*"; }
warn() { echo "warn: $*" >&2; }
die() { echo "LỖI: $*" >&2; exit 1; }

# change <mô tả>: ghi nhận một việc cần làm. Dry-run chỉ in; chạy thật thì in rồi caller làm tiếp.
change() {
  CHANGES=$((CHANGES + 1))
  echo "change: $*"
}

# run <lệnh...>: chạy thật, hoặc bỏ qua khi --dry-run.
run() {
  [ "$DRY" = 1 ] && return 0
  "$@"
}

# stat_info <path> -> "<mode> <owner>:<group>" (GNU stat; BSD stat khi thử trên Mac)
stat_info() {
  stat -c '%a %U:%G' "$1" 2> /dev/null || stat -f '%Lp %Su:%Sg' "$1"
}

# meta_ok <path> <mode> <owner:group>: đúng quyền (và owner, trừ khi đang thử với BOOTSTRAP_ROOT)
meta_ok() {
  local got want
  got=$(stat_info "$1") || return 1
  if [ -n "$ROOT" ]; then
    [ "${got%% *}" = "$2" ]
  else
    want="$2 $3"
    [ "$got" = "$want" ]
  fi
}

# src_file <tên phẳng> <đường dẫn trong repo, tính từ deploy/scripts/>: in đường dẫn file nguồn có thật
src_file() {
  if [ -f "$SRC/$1" ]; then
    echo "$SRC/$1"
  elif [ -f "$SRC/$2" ]; then
    echo "$SRC/$2"
  else
    die "không thấy file nguồn $1 (tìm trong $SRC)"
  fi
}

# ensure_dir <path> <mode> <owner> <group>
ensure_dir() {
  local d
  d=$(p "$1")
  if [ -d "$d" ] && meta_ok "$d" "$2" "$3:$4"; then
    ok "$1 ($2 $3:$4)"
  else
    change "thư mục $1 -> $2 $3:$4"
    if [ "$DRY" != 1 ]; then
      install -d -m "$2" -o "$3" -g "$4" "$d"
      chmod "$2" "$d"
      chown "$3:$4" "$d"
    fi
  fi
}

# ensure_file <mô tả> <file nguồn> <đích> <mode> <owner> <group>: đặt nội dung + quyền. Đặt LAST_CHANGED=1 nếu đổi.
LAST_CHANGED=0
ensure_file() {
  local desc=$1 src=$2 dest=$3 mode=$4 owner=$5 group=$6 d
  d=$(p "$dest")
  LAST_CHANGED=0
  if [ -f "$d" ] && cmp -s "$src" "$d" && meta_ok "$d" "$mode" "$owner:$group"; then
    ok "$desc ($dest)"
  else
    LAST_CHANGED=1
    change "$desc ($dest)"
    if [ "$DRY" != 1 ]; then
      install -D -m "$mode" -o "$owner" -g "$group" "$src" "$d"
    fi
  fi
}

# ensure_text <mô tả> <đích> <mode> <nội dung (printf %b)>: như ensure_file nhưng nội dung là chuỗi
ensure_text() {
  local tmp="$SCRATCH/text.$$"
  printf '%b' "$4" > "$tmp"
  ensure_file "$1" "$tmp" "$2" "$3" root root
}

pkg_installed() { dpkg-query -W -f='${Status}' "$1" 2> /dev/null | grep -q '^install ok installed$'; }

# ensure_service <tên>: enable + active
ensure_service() {
  local s=$1 en="" ac=""
  if have systemctl; then
    en=$(systemctl is-enabled "$s" 2> /dev/null || true)
    ac=$(systemctl is-active "$s" 2> /dev/null || true)
  fi
  if [ "$en" = enabled ] && [ "$ac" = active ]; then
    ok "dịch vụ $s (enabled, active)"
  else
    change "dịch vụ $s: enable --now (hiện: ${en:-?} / ${ac:-?})"
    run systemctl enable --now "$s"
  fi
}

# ---------- 0. kiểm hệ điều hành ----------
step_os() {
  local id="" ver=""
  if [ -f "$(p /etc/os-release)" ]; then
    # shellcheck disable=SC1090
    id=$(. "$(p /etc/os-release)" && echo "${ID:-}")
    # shellcheck disable=SC1090
    ver=$(. "$(p /etc/os-release)" && echo "${VERSION_ID:-}")
  fi
  case "$id $ver" in
    "ubuntu 22.04" | "ubuntu 24.04") ok "hệ điều hành Ubuntu $ver" ;;
    *) warn "hệ điều hành '${id:-?} ${ver:-?}' chưa được thử (chỉ Ubuntu 22.04 / 24.04); tiếp tục tự chịu rủi ro" ;;
  esac
}

# ---------- 1. gói ----------
step_packages() {
  local want="ufw fail2ban unattended-upgrades sqlite3 curl cron rsync gnupg debian-keyring debian-archive-keyring apt-transport-https openssl" missing="" pkg
  for pkg in $want; do
    pkg_installed "$pkg" || missing="$missing $pkg"
  done
  if [ -z "$missing" ]; then
    ok "gói cần thiết đã cài"
  else
    change "cài gói:$missing"
    if [ "$DRY" != 1 ]; then
      export DEBIAN_FRONTEND=noninteractive
      apt-get -o DPkg::Lock::Timeout=600 update
      # shellcheck disable=SC2086
      apt-get -o DPkg::Lock::Timeout=600 install -y $missing
    fi
  fi
  if [ "$FULL_UPGRADE" = 1 ]; then
    change "apt full-upgrade (theo --full-upgrade)"
    if [ "$DRY" != 1 ]; then
      export DEBIAN_FRONTEND=noninteractive
      apt-get -o DPkg::Lock::Timeout=600 update
      apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confold full-upgrade -y
    fi
  fi
}

# ---------- 2. user deploy + key SSH ----------
deploy_has_password() {
  [ "$(passwd -S deploy 2> /dev/null | awk '{print $2}')" = P ]
}
deploy_has_keys() {
  local k
  k=$(p /home/deploy/.ssh/authorized_keys)
  [ -s "$k" ]
}

step_deploy_user() {
  if id deploy > /dev/null 2>&1; then
    ok "user deploy tồn tại"
  else
    change "tạo user deploy (adduser --disabled-password) + nhóm sudo"
    run adduser --disabled-password --gecos "" deploy
  fi
  if id -nG deploy 2> /dev/null | tr ' ' '\n' | grep -qx sudo; then
    ok "deploy thuộc nhóm sudo"
  else
    change "thêm deploy vào nhóm sudo"
    run usermod -aG sudo deploy
  fi
  # deploy dùng sudo có mật khẩu (không có sudoers NOPASSWD) nên bắt buộc có mật khẩu
  if deploy_has_password; then
    ok "deploy đã có mật khẩu (sudo dùng được)"
  else
    change "đặt mật khẩu cho deploy (passwd deploy; cần terminal tương tác)"
    if [ "$DRY" != 1 ]; then
      if [ -n "$NEW_PASSWORD" ]; then
        printf 'deploy:%s\n' "$NEW_PASSWORD" | chpasswd # printf là lệnh sẵn của bash: không lên danh sách tiến trình
      elif [ -t 0 ] && [ -t 1 ]; then
        passwd deploy
      else
        warn "không có terminal tương tác (chạy qua ssh -t để được hỏi). Tự đặt: sudo passwd deploy, rồi chạy lại bootstrap.sh"
      fi
    fi
  fi
  ensure_dir /home/deploy/.ssh 700 deploy deploy
  local ak
  ak=$(p /home/deploy/.ssh/authorized_keys)
  if deploy_has_keys; then
    ok "deploy có authorized_keys"
    meta_ok "$ak" 600 deploy:deploy || { change "authorized_keys của deploy -> 600 deploy:deploy"; run chmod 600 "$ak"; run chown deploy:deploy "$ak"; }
  elif [ -s "$(p /root/.ssh/authorized_keys)" ]; then
    change "chép /root/.ssh/authorized_keys sang deploy (cùng key SSH)"
    run install -m 600 -o deploy -g deploy "$(p /root/.ssh/authorized_keys)" "$ak"
  else
    warn "deploy chưa có authorized_keys và root cũng không có key để chép: bước sshd hardening sẽ bị bỏ qua (tránh khóa mình ngoài)"
  fi
}

# ---------- 3. swap, múi giờ ----------
step_swap_tz() {
  local sw fstab
  sw=$(p /swapfile)
  fstab=$(p /etc/fstab)
  local active="" any=""
  if have swapon; then
    active=$(swapon --show=NAME --noheadings 2> /dev/null | grep -cx /swapfile || true)
    any=$(swapon --show=NAME --noheadings 2> /dev/null | grep -c . || true)
  fi
  if [ -f "$sw" ] && [ "${active:-0}" != 0 ] && grep -qE '^/swapfile[[:space:]]' "$fstab" 2> /dev/null; then
    ok "swap /swapfile đang bật và có trong fstab"
  elif [ ! -f "$sw" ] && [ "${any:-0}" != 0 ]; then
    ok "đã có swap khác đang bật (không tạo /swapfile)"
  else
    change "swap 1 GB: tạo / bật /swapfile + dòng trong fstab"
    if [ "$DRY" != 1 ]; then
      if [ ! -f "$sw" ]; then
        fallocate -l 1G "$sw"
        chmod 600 "$sw"
        mkswap "$sw"
      fi
      [ "${active:-0}" != 0 ] || swapon "$sw"
      grep -qE '^/swapfile[[:space:]]' "$fstab" || echo '/swapfile none swap sw 0 0' >> "$fstab"
    fi
  fi
  ensure_text "vm.swappiness=10" /etc/sysctl.d/99-swap.conf 644 'vm.swappiness=10\n'
  if [ "$LAST_CHANGED" = 1 ] && [ "$DRY" != 1 ]; then sysctl -p "$(p /etc/sysctl.d/99-swap.conf)" > /dev/null; fi

  local tz=""
  if have timedatectl; then tz=$(timedatectl show -p Timezone --value 2> /dev/null || true); fi
  if [ "$tz" = UTC ]; then
    ok "múi giờ UTC"
  else
    change "đặt múi giờ UTC (hiện: ${tz:-?})"
    run timedatectl set-timezone UTC
  fi
}

# ---------- 4. ufw (chỉ THÊM rule còn thiếu, không xóa rule nào) ----------
UFW_STATUS=""
ufw_to_fields() { # in cột "To" của các rule ALLOW (bỏ dòng v6)
  printf '%s\n' "$UFW_STATUS" | grep -E '[[:space:]]ALLOW([[:space:]]|$)' | grep -v '(v6)' | sed -E 's/[[:space:]]+ALLOW.*//' || true
}
ufw_has_port() { ufw_to_fields | grep -Eq "(^|,)$1(,|/tcp\$|\$)"; }

step_ufw() {
  local verbose="" active=0
  if have ufw; then
    UFW_STATUS=$(ufw status 2> /dev/null || true)
    verbose=$(ufw status verbose 2> /dev/null || true)
  fi
  printf '%s\n' "$UFW_STATUS" | grep -q '^Status: active' && active=1
  if [ "$active" = 1 ] && printf '%s\n' "$verbose" | grep -q 'Default: deny (incoming), allow (outgoing)'; then
    ok "ufw bật, mặc định chặn vào / cho ra"
  else
    change "ufw: default deny incoming / allow outgoing"
    run ufw default deny incoming
    run ufw default allow outgoing
  fi
  if ufw_to_fields | grep -qx OpenSSH || ufw_has_port 22; then
    ok "ufw cho SSH"
  else
    change "ufw allow OpenSSH"
    run ufw allow OpenSSH
  fi
  local port
  for port in 80 443; do
    if ufw_has_port "$port"; then
      ok "ufw cho cổng $port/tcp"
    else
      change "ufw allow $port/tcp"
      run ufw allow "$port/tcp"
    fi
  done
  if [ "$active" = 1 ]; then
    ok "ufw đang bật"
  else
    # luôn SAU các rule allow (kể cả SSH) để không tự khóa mình ngoài
    change "bật ufw (enable)"
    run ufw --force enable
  fi
}

# ---------- 5. sshd hardening ----------
SSHD_WANT='PermitRootLogin no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n'

sshd_effective_ok() {
  local out
  have sshd || return 1
  out=$(sshd -T 2> /dev/null) || return 1
  printf '%s\n' "$out" | grep -qx 'permitrootlogin no' \
    && printf '%s\n' "$out" | grep -qx 'passwordauthentication no' \
    && printf '%s\n' "$out" | grep -qx 'kbdinteractiveauthentication no' \
    && printf '%s\n' "$out" | grep -qx 'pubkeyauthentication yes'
}

step_sshd() {
  local f
  f=$(p /etc/ssh/sshd_config.d/10-hardening.conf)
  if sshd_effective_ok; then
    ok "sshd đã khóa root + mật khẩu (kiểm bằng sshd -T)"
    return 0
  fi
  # chỉ khóa khi chắc chắn vẫn vào lại được: có key cho deploy, deploy dùng được sudo (có mật khẩu)
  if ! deploy_has_keys; then
    note "BỎ QUA sshd hardening: deploy chưa có authorized_keys (khóa root bây giờ sẽ tự khóa mình ngoài)"
    return 0
  fi
  if ! deploy_has_password; then
    note "BỎ QUA sshd hardening: deploy chưa có mật khẩu (sudo cần nó). Chạy: sudo passwd deploy rồi chạy lại bootstrap.sh"
    return 0
  fi
  change "sshd: PermitRootLogin no, PasswordAuthentication no (file sshd_config.d/10-hardening.conf, kiểm sshd -t trước khi restart)"
  if [ "$DRY" != 1 ]; then
    local old="$SCRATCH/10-hardening.old" had=0
    if [ -f "$f" ]; then cp "$f" "$old"; had=1; fi
    printf '%b' "$SSHD_WANT" > "$SCRATCH/10-hardening.new"
    install -D -m 644 -o root -g root "$SCRATCH/10-hardening.new" "$f"
    if ! sshd -t; then
      if [ "$had" = 1 ]; then install -m 644 "$old" "$f"; else rm -f "$f"; fi
      die "sshd -t báo lỗi, đã hoàn nguyên file hardening, KHÔNG restart ssh"
    fi
    if systemctl restart ssh 2> /dev/null || systemctl restart sshd; then
      echo "!!! CẢNH BÁO: đã restart sshd. GIỮ phiên SSH hiện tại, mở một cửa sổ mới thử 'ssh pokepoke' (user deploy) trước khi đóng phiên này."
    else
      die "restart ssh thất bại (cấu hình đã qua sshd -t); kiểm: systemctl status ssh"
    fi
  fi
}

# ---------- 6. fail2ban, unattended-upgrades, cron ----------
step_services_basic() {
  ensure_service fail2ban
  ensure_text "unattended-upgrades bật" /etc/apt/apt.conf.d/20auto-upgrades 644 \
    'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n'
  ensure_service unattended-upgrades
  ensure_service cron
}

# ---------- 7. Caddy ----------
step_caddy() {
  local kr list
  kr=$(p /usr/share/keyrings/caddy-stable-archive-keyring.gpg)
  list=$(p /etc/apt/sources.list.d/caddy-stable.list)
  if pkg_installed caddy && [ -f "$kr" ] && [ -f "$list" ]; then
    ok "Caddy cài từ kho chính thức"
  else
    change "cài Caddy từ kho apt chính thức (cloudsmith, theo caddyserver.com/docs/install)"
    if [ "$DRY" != 1 ]; then
      export DEBIAN_FRONTEND=noninteractive
      curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor --yes -o "$kr"
      curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' > "$list"
      chmod o+r "$kr" "$list"
      apt-get -o DPkg::Lock::Timeout=600 update
      apt-get -o DPkg::Lock::Timeout=600 install -y caddy
    fi
  fi

  ensure_dir /var/log/caddy 755 caddy caddy
  ensure_dir /etc/caddy/sites 755 root root

  local site_src root_src caddy_changed=0
  site_src=$(src_file pokepoke.caddy ../config/caddy/sites/pokepoke.caddy)
  root_src=$(src_file Caddyfile ../config/caddy/Caddyfile)

  # Sao lưu trước khi đổi, để hoàn nguyên nếu `caddy validate` lỗi
  local site_dest root_dest bak="$SCRATCH/caddy-bak"
  site_dest=$(p /etc/caddy/sites/pokepoke.caddy)
  root_dest=$(p /etc/caddy/Caddyfile)
  mkdir -p "$bak"
  [ -f "$site_dest" ] && cp "$site_dest" "$bak/pokepoke.caddy" || true
  [ -f "$root_dest" ] && cp "$root_dest" "$bak/Caddyfile" || true

  # Thứ tự bắt buộc: file site TRƯỚC, file gốc SAU (docs/archive/install.md D11)
  ensure_file "Caddy site pokepoke" "$site_src" /etc/caddy/sites/pokepoke.caddy 644 root root
  [ "$LAST_CHANGED" = 1 ] && caddy_changed=1

  # File gốc: chỉ thay khi thiếu dòng `import sites/*.caddy` (giữ khối global như email ACME nếu user đã thêm)
  if [ -f "$root_dest" ] && grep -qE '^import sites/\*\.caddy' "$root_dest" && meta_ok "$root_dest" 644 root:root; then
    ok "Caddyfile gốc đã import sites/*.caddy (/etc/caddy/Caddyfile)"
  else
    caddy_changed=1
    change "Caddyfile gốc -> import sites/*.caddy (bản cũ, nếu có, lưu thành Caddyfile.bak-<giờ>)"
    if [ "$DRY" != 1 ]; then
      [ ! -f "$root_dest" ] || cp "$root_dest" "$root_dest.bak-$(date -u +%Y%m%d%H%M%S)"
      install -D -m 644 -o root -g root "$root_src" "$root_dest"
    fi
  fi

  local other
  other=$(find "$(p /etc/caddy/sites)" -maxdepth 1 -name '*.caddy' ! -name pokepoke.caddy 2> /dev/null | wc -l | tr -d ' ' || true)
  note "có $other file site của app khác trong /etc/caddy/sites (không đụng tới)"

  if [ "$caddy_changed" = 1 ] && [ "$DRY" != 1 ]; then
    if ! runuser -u caddy -- caddy validate --config "$root_dest" --adapter caddyfile; then
      if [ -f "$bak/pokepoke.caddy" ]; then install -m 644 "$bak/pokepoke.caddy" "$site_dest"; else rm -f "$site_dest"; fi
      if [ -f "$bak/Caddyfile" ]; then install -m 644 "$bak/Caddyfile" "$root_dest"; fi
      die "caddy validate lỗi, đã hoàn nguyên file Caddy, KHÔNG reload"
    fi
    systemctl reload caddy 2> /dev/null || systemctl enable --now caddy
  fi
  ensure_service caddy
}

# ---------- 8. user pokepoke, thư mục, unit ----------
step_backend() {
  if id pokepoke > /dev/null 2>&1; then
    ok "user pokepoke tồn tại"
  else
    change "tạo user hệ thống pokepoke (nologin, không có /home)"
    run useradd --system --no-create-home --shell /usr/sbin/nologin pokepoke
  fi
  local env
  for env in $ENVS; do
    ensure_dir "/opt/pokepoke/$env" 755 root root
    ensure_dir "/var/lib/pokepoke/$env" 700 pokepoke pokepoke
    ensure_dir "/srv/pokepoke/$env/images" 755 pokepoke pokepoke
  done
  ensure_dir /opt/pokepoke/releases 755 root root
  ensure_dir /etc/pokepoke 700 root root
  ensure_dir /var/backups/pokepoke 750 root deploy

  local unit
  unit=$(src_file pokepoke-backend@.service ../config/systemd/pokepoke-backend@.service)
  ensure_file "unit systemd" "$unit" /etc/systemd/system/pokepoke-backend@.service 644 root root
  if [ "$LAST_CHANGED" = 1 ]; then run systemctl daemon-reload; fi
  for env in $ENVS; do
    if have systemctl && [ "$(systemctl is-enabled "pokepoke-backend@$env" 2> /dev/null || true)" = enabled ]; then
      ok "pokepoke-backend@$env enabled (tự chạy khi boot)"
    else
      change "systemctl enable pokepoke-backend@$env (chỉ enable, chưa start: cần deploy + secret trước)"
      run systemctl enable "pokepoke-backend@$env"
    fi
  done
}

# ---------- 9. backup prod hằng ngày ----------
step_backup() {
  local script
  script=$(src_file backup-prod.sh backup-prod.sh)
  ensure_file "script backup prod" "$script" /usr/local/bin/pokepoke-backup 755 root root
  ensure_text "cron backup 03:00 UTC" /etc/cron.d/pokepoke-backup 644 \
    '0 3 * * * root /usr/local/bin/pokepoke-backup >> /var/log/pokepoke-backup.log 2>&1\n'
}

# ---------- 9b. giám sát (D17): journald có trần, vps-health + timer ----------
step_monitoring() {
  ensure_text "journald SystemMaxUse=200M" /etc/systemd/journald.conf.d/pokepoke.conf 644 '[Journal]\nSystemMaxUse=200M\n'
  if [ "$LAST_CHANGED" = 1 ]; then run systemctl restart systemd-journald; fi

  local lib urls health svc timer
  lib=$(src_file lib-ping.sh lib-ping.sh)
  urls=$(src_file env-url.sh env-url.sh)
  health=$(src_file vps-health.sh vps-health.sh)
  svc=$(src_file pokepoke-vps-health.service ../config/systemd/pokepoke-vps-health.service)
  timer=$(src_file pokepoke-vps-health.timer ../config/systemd/pokepoke-vps-health.timer)

  ensure_dir /usr/local/lib/pokepoke 755 root root
  ensure_file "thư viện ping" "$lib" /usr/local/lib/pokepoke/lib-ping.sh 644 root root
  ensure_file "env-url.sh cho vps-health" "$urls" /usr/local/lib/pokepoke/env-url.sh 755 root root
  ensure_file "script vps-health" "$health" /usr/local/bin/pokepoke-vps-health 755 root root
  local reload=0 timer_changed=0
  ensure_file "unit vps-health" "$svc" /etc/systemd/system/pokepoke-vps-health.service 644 root root
  [ "$LAST_CHANGED" = 0 ] || reload=1
  ensure_file "timer vps-health" "$timer" /etc/systemd/system/pokepoke-vps-health.timer 644 root root
  [ "$LAST_CHANGED" = 0 ] || { reload=1; timer_changed=1; }
  if [ "$reload" = 1 ]; then run systemctl daemon-reload; fi
  ensure_service pokepoke-vps-health.timer
  if [ "$timer_changed" = 1 ]; then run systemctl restart pokepoke-vps-health.timer; fi
}

# ---------- 9a. CI/CD (D16): user ci-deploy + gate + sudo cho đúng một script ----------
# authorized_keys của ci-deploy KHÔNG đặt ở đây (khóa không nằm trong repo): deploy/scripts/ci-keys.sh.
step_ci() {
  local release gate sudoers
  release=$(src_file pokepoke-release pokepoke-release)
  gate=$(src_file pokepoke-ci-gate pokepoke-ci-gate)
  sudoers=$(src_file sudoers ../config/ci/sudoers)

  if id ci-deploy > /dev/null 2>&1; then
    ok "user ci-deploy tồn tại"
  else
    # mật khẩu '*' = không đăng nhập được bằng mật khẩu nhưng không bị "locked" (sshd vẫn nhận khóa);
    # shell /bin/sh vì forced command cần shell
    change "tạo user hệ thống ci-deploy (không mật khẩu, không sudo group)"
    run useradd --system --no-create-home --home-dir /home/ci-deploy --shell /bin/sh --password '*' ci-deploy
  fi
  if id -nG ci-deploy 2> /dev/null | tr ' ' '\n' | grep -qx sudo; then
    change "bỏ ci-deploy khỏi nhóm sudo"
    run gpasswd -d ci-deploy sudo
  fi
  # home + .ssh của root: ci-deploy không tự sửa được authorized_keys
  ensure_dir /home/ci-deploy 755 root root
  ensure_dir /home/ci-deploy/.ssh 755 root root
  ensure_dir /home/ci-deploy/incoming 700 ci-deploy ci-deploy

  ensure_file "script pokepoke-release" "$release" /usr/local/bin/pokepoke-release 755 root root
  ensure_file "script pokepoke-ci-gate" "$gate" /usr/local/bin/pokepoke-ci-gate 755 root root

  local dest
  dest=$(p /etc/sudoers.d/pokepoke-ci)
  if [ -f "$dest" ] && cmp -s "$sudoers" "$dest" && meta_ok "$dest" 440 root:root; then
    ok "sudoers của ci-deploy (/etc/sudoers.d/pokepoke-ci)"
  else
    change "sudoers của ci-deploy (/etc/sudoers.d/pokepoke-ci)"
    if [ "$DRY" != 1 ]; then
      visudo -cf "$sudoers" > /dev/null || die "visudo -c báo lỗi, KHÔNG cài sudoers"
      # tên có dấu chấm bị sudo bỏ qua, nên file dở dang không bao giờ có hiệu lực; mv là nguyên tử
      install -D -m 440 -o root -g root "$sudoers" "$dest.tmp"
      mv -f "$dest.tmp" "$dest"
    fi
  fi
}

# ---------- 10. secret: chỉ KIỂM, không đọc, không in nội dung ----------
step_secrets() {
  local env f path
  for env in $ENVS; do
    for f in "$env.env" "$env-fcm.json"; do
      path=$(p "/etc/pokepoke/$f")
      if [ ! -f "$path" ]; then
        warn "THIẾU /etc/pokepoke/$f"
        MISSING_SECRETS="$MISSING_SECRETS $f"
      elif meta_ok "$path" 600 root:root; then
        ok "secret /etc/pokepoke/$f (root:root 600)"
      else
        change "quyền /etc/pokepoke/$f -> root:root 600"
        if [ "$DRY" != 1 ]; then chmod 600 "$path"; chown root:root "$path"; fi
      fi
    done
    step_jwt_key "$env"
  done
  path=$(p /etc/pokepoke/monitoring.env)
  if [ ! -f "$path" ]; then
    warn "chưa có /etc/pokepoke/monitoring.env (tùy chọn): backup / vps-health chạy nhưng không ping healthchecks.io"
  elif meta_ok "$path" 600 root:root; then
    ok "secret /etc/pokepoke/monitoring.env (root:root 600)"
  else
    change "quyền /etc/pokepoke/monitoring.env -> root:root 600"
    if [ "$DRY" != 1 ]; then chmod 600 "$path"; chown root:root "$path"; fi
  fi
}

# step_jwt_key <env>: env file phải có JWT_SIGNING_KEYS khác rỗng ('' / "" cũng là rỗng). Chỉ grep -q.
step_jwt_key() {
  local path
  path=$(p "/etc/pokepoke/$1.env")
  [ -f "$path" ] || return 0 # đã báo THIẾU file ở trên
  if grep -qE "^JWT_SIGNING_KEYS=[\"']?[^[:space:]\"']" "$path"; then
    ok "$1.env có JWT_SIGNING_KEYS"
  else
    warn "THIẾU JWT_SIGNING_KEYS trong /etc/pokepoke/$1.env"
    MISSING_JWT="$MISSING_JWT $1"
  fi
}

# ---------- chạy ----------
[ "$DRY" = 1 ] && echo "== DRY-RUN: chỉ kiểm, không ghi gì lên hệ thống =="
step_os
step_packages
step_deploy_user
step_swap_tz
step_ufw
step_sshd
step_services_basic
step_caddy
step_backend
step_backup
step_monitoring
step_ci
step_secrets

if [ -f "$(p /var/run/reboot-required)" ]; then
  note "máy báo cần reboot (kernel mới): sudo reboot, rồi chạy tiếp bước sau"
fi

echo
if [ "$CHANGES" -eq 0 ]; then
  echo "không có gì để đổi"
elif [ "$DRY" = 1 ]; then
  echo "$CHANGES thay đổi sẽ được làm (dry-run: chưa làm gì)"
else
  echo "$CHANGES thay đổi đã làm"
fi

if [ -n "$MISSING_JWT" ] || [ -n "$MISSING_SECRETS" ]; then
  echo
  [ -z "$MISSING_JWT" ] || echo "THIẾU secret: JWT_SIGNING_KEYS của:$MISSING_JWT (backend không khởi động được nếu thiếu)"
  [ -z "$MISSING_SECRETS" ] || echo "THIẾU secret:$MISSING_SECRETS"
  echo "Phần hệ thống xong nhưng backend chưa chạy được. Trên Mac chạy: deploy/scripts/secrets.sh install <host>   (docs/ops/runbook.md §5)"
  exit 3
fi
exit 0
