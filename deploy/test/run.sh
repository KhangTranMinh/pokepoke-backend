#!/usr/bin/env bash
# Kiểm local cho mọi script trong deploy/ (không cần VPS, không cần mạng): `make deploy-check`.
#   - shellcheck + bash -n cho mọi *.sh
#   - plutil -lint cho plist launchd (bỏ qua nếu không có plutil, vd. Linux)
#   - bootstrap.sh --dry-run trên thư mục tạm (BOOTSTRAP_ROOT): không ghi gì, nhận ra file đã đúng
#   - D23: bootstrap chuyển sang một user mỗi env (useradd / chown / install / systemctl / stat / curl giả)
#   - restore.sh, pull-backup.sh với ssh / scp / sudo / systemctl GIẢ và SQLite tạm
#   - D21: secrets.sh (check / gen-jwt / gen-admin / install / pull), duckdns.sh, provision.sh, deploy.sh --ref
#   - D17: vps-health (df / free / openssl / systemctl / curl giả), ping healthchecks.io (URL không lên argv)
#   - D16: pokepoke-ci-gate, pokepoke-release (root tạm), ci-deploy.sh đầu-cuối, release-plan.sh (git tạm),
#     ci-keys.sh, github-setup.sh (gh / ssh giả)
# Cần: bash, shellcheck, sqlite3, gzip, tar, openssl, git, ssh-keygen, python3, make.
set -uo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
DEPLOY=$(cd "$HERE/.." && pwd)
REPO=$(cd "$DEPLOY/.." && pwd)
SCRIPTS="$DEPLOY/scripts"
CONFIG="$DEPLOY/config"
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
PASS=0
FAIL=0
# không bao giờ đọc monitoring.env thật (và ping thật) khi chạy test trên Mac
export MONITORING_ENV="$W/no-monitoring.env"
# trên VPS các file này nằm phẳng (lib ở /usr/local/lib/pokepoke): chạy từ bản chép phẳng
FLAT="$W/vps-flat"
mkdir -p "$FLAT"
cp "$SCRIPTS/vps/backup-prod.sh" "$SCRIPTS/vps/vps-health.sh" "$SCRIPTS/lib/lib-ping.sh" "$SCRIPTS/lib/env-url.sh" "$FLAT/"

pass() { PASS=$((PASS + 1)); echo "  ok   $1"; }
fail() { FAIL=$((FAIL + 1)); echo "  FAIL $1"; }
check() { # check <tên> <lệnh test...>
  local name=$1
  shift
  if "$@"; then pass "$name"; else fail "$name"; fi
}
contains() { grep -qF -- "$2" "$1"; }
lacks() { ! grep -qF -- "$2" "$1"; }

for tool in shellcheck sqlite3 gzip tar openssl git ssh-keygen python3 make; do
  command -v "$tool" > /dev/null || { echo "thiếu công cụ: $tool" >&2; exit 2; }
done

# ---------------------------------------------------------------- 1. tĩnh
echo "== shellcheck + bash -n"
scripts=$(find "$DEPLOY" -name '*.sh' -o -name 'pokepoke-release' -o -name 'pokepoke-ci-gate' | sort)
for f in $scripts; do
  rel=${f#"$DEPLOY"/}
  if shellcheck "$f"; then pass "shellcheck $rel"; else fail "shellcheck $rel"; fi
  if bash -n "$f"; then pass "bash -n $rel"; else fail "bash -n $rel"; fi
done
echo "== plist"
if command -v plutil > /dev/null; then
  for f in "$CONFIG"/launchd/*.plist; do
    if plutil -lint "$f" > /dev/null; then pass "plutil $(basename "$f")"; else fail "plutil $(basename "$f")"; fi
  done
  "$SCRIPTS/backup/launchd-install.sh" --print > "$W/rendered.plist"
  check "plist đã thay đường dẫn, không còn __" lacks "$W/rendered.plist" "__"
  check "plist đã render hợp lệ" plutil -lint "$W/rendered.plist" > /dev/null
else
  echo "  skip plutil (không có; chỉ macOS)"
fi

check "plist trỏ tới pull-backup.sh có thật" grep -qF "<string>$SCRIPTS/backup/pull-backup.sh</string>" <("$SCRIPTS/backup/launchd-install.sh" --print)

# ---------------------------------------------------------------- đường dẫn được nhắc tới
echo "== đường dẫn deploy/... và docs/...md được nhắc trong script / config / Makefile / CI / CLAUDE.md đều tồn tại"
# 3 file được chép nguyên lên VPS (bootstrap so từng byte) giữ comment cũ, nên bỏ qua.
# (/home/deploy/... là home của user deploy trên VPS, không phải đường dẫn trong repo)
refs=$(cd "$REPO" && grep -rh '' \
  --exclude='pokepoke-backend@.service' --exclude=pokepoke.caddy --exclude=backup-prod.sh \
  deploy/scripts deploy/config Makefile .github CLAUDE.md .env.example |
  sed -e 's|/home/deploy[^ ]*||g' -e 's|/home/ci-deploy[^ "]*||g' -e 's|ci-deploy[^ "]*||g' |
  grep -oE '(deploy/[A-Za-z0-9_./@-]*|docs/[A-Za-z0-9_./-]*\.md)' | sed 's/[.]*$//' | sort -u)
missing=""
for r in $refs; do
  [ -e "$REPO/$r" ] || missing="$missing $r"
done
check "không có đường dẫn hỏng${missing:+:$missing}" test -z "$missing"

# ---------------------------------------------------------------- công cụ giả
FB="$W/fakebin"
mkdir -p "$FB"
# ssh giả: bỏ -t / -o X / -n / -G..., lấy host, rồi chạy lệnh trong thư mục "máy" $FAKE_ROOT/<host> (nếu có) bằng bash -c.
cat > "$FB/ssh" <<'FAKE'
#!/usr/bin/env bash
while [ $# -gt 0 ]; do
  case "$1" in
    -o) shift 2 ;;
    -t | -n | -q) shift ;;
    *) break ;;
  esac
done
host=$1
shift
[ -z "${FAKE_LOG:-}" ] || echo "ssh $host $*" >> "$FAKE_LOG"
if [ "${FAKE_SSH_LOG_ONLY:-0}" = 1 ]; then
  case "$*" in *bootstrap.sh*) exit "${FAKE_BOOT_RC:-0}" ;; esac
  exit 0
fi
[ -z "${FAKE_ROOT:-}" ] || cd "$FAKE_ROOT/$host"
exec bash -c "$*"
FAKE
cat > "$FB/scp" <<'FAKE'
#!/usr/bin/env bash
[ -z "${FAKE_LOG:-}" ] || echo "scp $*" >> "$FAKE_LOG"
if [ "${FAKE_SSH_LOG_ONLY:-0}" = 1 ]; then exit 0; fi
dest=${*: -1}
cp "${@:1:$(($# - 1))}" "${dest#*:}"
FAKE
# sudo giả: -n (không mật khẩu) hoặc -S -k -p '' (đọc MỘT dòng mật khẩu từ stdin như sudo thật). FAKE_SUDO_PW rỗng = sudo không cần mật khẩu.
cat > "$FB/sudo" <<'FAKE'
#!/usr/bin/env bash
nflag=0
sflag=0
while [ $# -gt 0 ]; do
  case "$1" in
    -n) nflag=1; shift ;;
    -S) sflag=1; shift ;;
    -k) shift ;;
    -p) shift 2 ;;
    *) break ;;
  esac
done
if [ -n "${FAKE_SUDO_PW:-}" ]; then
  if [ "$nflag" = 1 ]; then echo "sudo: a password is required" >&2; exit 1; fi
  if [ "$sflag" = 1 ]; then
    IFS= read -r line || exit 1
    [ "$line" = "$FAKE_SUDO_PW" ] || { echo "sudo: incorrect password" >&2; exit 1; }
  fi
fi
exec "$@"
FAKE
cat > "$FB/systemctl" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$FAKE_SYSTEMCTL_LOG"
case "$1" in
  is-active) if [ "${FAKE_START_FAIL:-0}" = 1 ]; then echo failed; else echo active; fi ;;
  start) [ "${FAKE_START_FAIL:-0}" != 2 ] ;;
esac
FAKE
cat > "$FB/smoke" <<'FAKE'
#!/usr/bin/env bash
echo "smoke $*" >> "$FAKE_LOG"
[ "${FAKE_SMOKE_FAIL:-0}" = 0 ]
FAKE
cat > "$FB/deploy" <<'FAKE'
#!/usr/bin/env bash
echo "deploy $* (SSH_HOST=${SSH_HOST:-})" >> "$FAKE_LOG"
FAKE
cat > "$FB/rsync" <<'FAKE'
#!/usr/bin/env bash
cp "$FAKE_REMOTE_DIR"/prod-*.db.gz "${*: -1}"
FAKE
chmod +x "$FB"/*

mkdb() { # mkdb <file> <số user>
  rm -f "$1"
  sqlite3 "$1" 'CREATE TABLE users(id INTEGER PRIMARY KEY); CREATE TABLE sessions(id INTEGER); CREATE TABLE favourites(id INTEGER);'
  local i
  for ((i = 1; i <= $2; i++)); do sqlite3 "$1" "INSERT INTO users VALUES ($i);"; done
}
users() { sqlite3 "$1" 'SELECT count(*) FROM users;'; }

# ---------------------------------------------------------------- 2. bootstrap --dry-run
echo "== bootstrap.sh --dry-run (thư mục tạm)"
B="$W/boot"
mkdir -p "$B/src" "$B/root"
cp "$SCRIPTS/vps/bootstrap.sh" "$CONFIG/caddy/Caddyfile" "$CONFIG/systemd/pokepoke-backend@.service" "$SCRIPTS/vps/backup-prod.sh" \
  "$SCRIPTS/vps/pokepoke-release" "$SCRIPTS/vps/pokepoke-ci-gate" "$CONFIG/ci/sudoers" \
  "$SCRIPTS/lib/lib-ping.sh" "$SCRIPTS/lib/env-url.sh" "$SCRIPTS/vps/vps-health.sh" "$CONFIG"/systemd/pokepoke-vps-health.{service,timer} "$B/src/"
cp "$CONFIG/caddy/sites/pokepoke.caddy" "$B/src/pokepoke.caddy"

BOOTSTRAP_ROOT="$B/root" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out1.txt" 2>&1
rc=$?
check "máy trống: thoát mã 3 (thiếu secret)" test "$rc" = 3
check "máy trống: in change:" contains "$B/out1.txt" "change: unit systemd"
check "máy trống: in hướng dẫn thiếu secret" contains "$B/out1.txt" "THIẾU secret"
check "máy trống: chỉ tới secrets.sh install" contains "$B/out1.txt" "deploy/scripts/secrets/secrets.sh install <host>"
check "dry-run không ghi gì vào thư mục gốc giả" test -z "$(find "$B/root" -mindepth 1 | head -n 1)"
BOOTSTRAP_ROOT="$B/root" bash "$B/src/bootstrap.sh" > "$B/out2.txt" 2>&1
check "không --dry-run với BOOTSTRAP_ROOT bị từ chối (mã 2)" test "$?" = 2
if [ "$(id -u)" != 0 ]; then
  bash "$B/src/bootstrap.sh" --dry-run > "$B/out3.txt" 2>&1
  check "không root và không BOOTSTRAP_ROOT: mã 2, nói cần sudo" test "$?" = 2
  check "thông báo nhắc sudo" contains "$B/out3.txt" "sudo"
fi

mkdir -p "$B/root-repo"
BOOTSTRAP_ROOT="$B/root-repo" bash "$SCRIPTS/vps/bootstrap.sh" --dry-run > "$B/out-repo.txt" 2>&1
check "bố cục repo (scripts/ + config/): thấy đủ file nguồn, mã 3" test "$?" = 3
check "bố cục repo: không báo thiếu file nguồn" lacks "$B/out-repo.txt" "không thấy file nguồn"

# dựng "máy đã đúng" cho phần dựa trên file: bootstrap phải nhận ra ok (idempotent)
R="$B/root"
mkdir -p "$R/etc/systemd/system" "$R/etc/caddy/sites" "$R/etc/cron.d" "$R/usr/local/bin" "$R/etc/pokepoke" \
  "$R/var/backups/pokepoke" "$R/opt/pokepoke/releases" "$R/var/log/caddy"
cp "$CONFIG/systemd/pokepoke-backend@.service" "$R/etc/systemd/system/"
cp "$CONFIG/caddy/sites/pokepoke.caddy" "$R/etc/caddy/sites/"
echo "# app khác" > "$R/etc/caddy/sites/hanzi.caddy"
cp "$CONFIG/caddy/Caddyfile" "$R/etc/caddy/Caddyfile"
cp "$SCRIPTS/vps/backup-prod.sh" "$R/usr/local/bin/pokepoke-backup"
chmod 755 "$R/usr/local/bin/pokepoke-backup" "$R/etc/caddy/sites" "$R/var/log/caddy" "$R/opt/pokepoke/releases"
chmod 644 "$R/etc/caddy/Caddyfile" "$R/etc/caddy/sites/pokepoke.caddy" "$R/etc/systemd/system/pokepoke-backend@.service"
printf '0 3 * * * root /usr/local/bin/pokepoke-backup >> /var/log/pokepoke-backup.log 2>&1\n' > "$R/etc/cron.d/pokepoke-backup"
chmod 644 "$R/etc/cron.d/pokepoke-backup"
chmod 700 "$R/etc/pokepoke"
chmod 750 "$R/var/backups/pokepoke"
mkdir -p "$R/etc/sudoers.d" "$R/home/ci-deploy/.ssh" "$R/home/ci-deploy/incoming"
cp "$SCRIPTS/vps/pokepoke-release" "$SCRIPTS/vps/pokepoke-ci-gate" "$R/usr/local/bin/"
cp "$CONFIG/ci/sudoers" "$R/etc/sudoers.d/pokepoke-ci"
chmod 755 "$R/usr/local/bin/pokepoke-release" "$R/usr/local/bin/pokepoke-ci-gate" "$R/home/ci-deploy" "$R/home/ci-deploy/.ssh"
chmod 700 "$R/home/ci-deploy/incoming"
chmod 440 "$R/etc/sudoers.d/pokepoke-ci"
for e in dev qa prod; do
  mkdir -p "$R/opt/pokepoke/$e" "$R/var/lib/pokepoke/$e" "$R/srv/pokepoke/$e/images"
  chmod 755 "$R/opt/pokepoke/$e" "$R/srv/pokepoke/$e/images"
  chmod 750 "$R/var/lib/pokepoke/$e"
  printf 'ENV=%s\nJWT_SIGNING_KEYS=k1:TOPSECRET-%s\n' "$e" "$e" > "$R/etc/pokepoke/$e.env"
  : > "$R/etc/pokepoke/$e-fcm.json"
  chmod 600 "$R/etc/pokepoke/$e.env" "$R/etc/pokepoke/$e-fcm.json"
done
mkdir -p "$R/usr/local/lib/pokepoke" "$R/etc/systemd/journald.conf.d"
cp "$SCRIPTS/lib/lib-ping.sh" "$SCRIPTS/lib/env-url.sh" "$R/usr/local/lib/pokepoke/"
cp "$SCRIPTS/vps/vps-health.sh" "$R/usr/local/bin/pokepoke-vps-health"
cp "$CONFIG"/systemd/pokepoke-vps-health.{service,timer} "$R/etc/systemd/system/"
printf '[Journal]\nSystemMaxUse=200M\n' > "$R/etc/systemd/journald.conf.d/pokepoke.conf"
chmod 755 "$R/usr/local/lib/pokepoke" "$R/usr/local/lib/pokepoke/env-url.sh" "$R/usr/local/bin/pokepoke-vps-health"
chmod 644 "$R/usr/local/lib/pokepoke/lib-ping.sh" "$R"/etc/systemd/system/pokepoke-vps-health.* "$R/etc/systemd/journald.conf.d/pokepoke.conf"
before=$(find "$R" | sort | xargs ls -ld 2> /dev/null | awk '{print $1, $NF}' | md5 2> /dev/null || find "$R" | sort | md5sum)
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out4.txt" 2>&1
check "máy đã đúng: thoát 0 (đủ secret)" test "$?" = 0
for item in "unit systemd" "Caddy site pokepoke" "Caddyfile gốc đã import" "script backup prod" "cron backup 03:00 UTC" \
  "secret /etc/pokepoke/prod.env (root:root 600)" "secret /etc/pokepoke/dev-fcm.json" "/var/backups/pokepoke (750 root:deploy)" \
  "/etc/pokepoke (700 root:root)" "/var/lib/pokepoke/qa (750" "dev.env có JWT_SIGNING_KEYS" "prod.env có JWT_SIGNING_KEYS" \
  "journald SystemMaxUse=200M" "thư viện ping" "env-url.sh cho vps-health" "script vps-health" "unit vps-health" "timer vps-health" \
  "script pokepoke-release" "script pokepoke-ci-gate" "sudoers của ci-deploy" "/home/ci-deploy/incoming (700" "/home/ci-deploy/.ssh (755"; do
  check "máy đã đúng: ok $item" contains "$B/out4.txt" "ok: $item"
done
check "bootstrap: tạo user ci-deploy" contains "$B/out1.txt" "change: tạo user hệ thống ci-deploy"
check "máy trống: cài timer vps-health" contains "$B/out1.txt" "change: dịch vụ pokepoke-vps-health.timer"
check "monitoring.env thiếu: chỉ cảnh báo (vẫn thoát 0)" contains "$B/out4.txt" "chưa có /etc/pokepoke/monitoring.env (tùy chọn)"
: > "$R/etc/pokepoke/monitoring.env"
chmod 644 "$R/etc/pokepoke/monitoring.env"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out-mon.txt" 2>&1
check "monitoring.env sai quyền -> change" test "$?" = 0 -a -n "$(grep 'change: quyền /etc/pokepoke/monitoring.env' "$B/out-mon.txt")"
rm "$R/etc/pokepoke/monitoring.env"
check "đếm file site app khác (hanzi)" contains "$B/out4.txt" "có 1 file site của app khác"
after=$(find "$R" | sort | xargs ls -ld 2> /dev/null | awk '{print $1, $NF}' | md5 2> /dev/null || find "$R" | sort | md5sum)
check "dry-run lần 2 không đổi gì trong thư mục" test "$before" = "$after"
# đổi nội dung unit -> phải báo change
echo "# sửa" >> "$R/etc/systemd/system/pokepoke-backend@.service"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out5.txt" 2>&1
check "unit khác bản repo -> change" contains "$B/out5.txt" "change: unit systemd"
# Caddyfile gốc có khối global của user + import -> giữ nguyên (không báo change)
printf '{\n\temail me@example.com\n}\nimport sites/*.caddy\n' > "$R/etc/caddy/Caddyfile"
chmod 644 "$R/etc/caddy/Caddyfile"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out6.txt" 2>&1
check "Caddyfile gốc có khối global + import: không đụng" contains "$B/out6.txt" "ok: Caddyfile gốc đã import"
# secret sai quyền -> change, thiếu -> mã 3
chmod 644 "$R/etc/pokepoke/qa.env"
rm "$R/etc/pokepoke/prod-fcm.json"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out7.txt" 2>&1
check "thiếu secret -> mã 3" test "$?" = 3
check "secret sai quyền -> change" contains "$B/out7.txt" "change: quyền /etc/pokepoke/qa.env"
check "không in nội dung secret" lacks "$B/out7.txt" "email me@example.com"
check "không in khóa JWT" lacks "$B/out7.txt" "TOPSECRET"
# JWT_SIGNING_KEYS: thiếu dòng / chỉ có comment / rỗng / nháy rỗng -> mã 3 + chỉ cách thêm
: > "$R/etc/pokepoke/prod-fcm.json"
chmod 600 "$R/etc/pokepoke/prod-fcm.json" "$R/etc/pokepoke/qa.env"
for bad in 'ENV=qa' '# JWT_SIGNING_KEYS=<kid>:<base64>' 'JWT_SIGNING_KEYS=' 'JWT_SIGNING_KEYS=""' "JWT_SIGNING_KEYS=''" 'JWT_SIGNING_KEYS=   '; do
  printf '%s\n' "$bad" > "$R/etc/pokepoke/qa.env"
  BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out8.txt" 2>&1
  check "JWT thiếu ($bad): mã 3" test "$?" = 3
  check "JWT thiếu ($bad): nêu env và cách thêm" grep -qE "JWT_SIGNING_KEYS của: qa|secrets.sh install <host>" "$B/out8.txt"
done
printf "JWT_SIGNING_KEYS='k1:TOPSECRET-qa'\n" > "$R/etc/pokepoke/qa.env"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out9.txt" 2>&1
check "JWT có (trong nháy đơn): mã 0" test "$?" = 0
check "JWT có: không in khóa" lacks "$B/out9.txt" "TOPSECRET"

# ---------------------------------------------------------------- D23: một user mỗi env
echo "== D23: bootstrap chuyển dev / qa / prod sang user riêng (mọi công cụ quyền là giả)"
EU="$W/envusers"
mkdir -p "$EU/bin"
cat > "$EU/bin/id" <<'FAKE'
#!/usr/bin/env bash
case "$1" in
  -u) echo 1000 ;;
  -*) exit 0 ;;
  *) grep -qx -- "$1" "$EU/users" ;;
esac
FAKE
cat > "$EU/bin/useradd" <<'FAKE'
#!/usr/bin/env bash
echo "useradd $*" >> "$EU/log"
echo "${*: -1}" >> "$EU/users"
FAKE
# chủ sở hữu giả: mỗi dòng "<path> <user>", dòng sau thắng; -R ghi cho mọi thứ bên dưới
cat > "$EU/bin/chown" <<'FAKE'
#!/usr/bin/env bash
rec=0
[ "$1" != -R ] || { rec=1; shift; }
who=${1%%:*}
shift
echo "chown rec=$rec $who $*" >> "$EU/log"
for p in "$@"; do
  if [ "$rec" = 1 ]; then find "$p" | sed "s|\$| $who|" >> "$EU/owners"; else echo "$p $who" >> "$EU/owners"; fi
done
FAKE
cat > "$EU/bin/stat" <<'FAKE'
#!/usr/bin/env bash
if [ "$1" = -c ] && [ "$2" = %U ]; then
  case "$3" in
    /proc/*) e=$(cat "$EU/pid.${3#/proc/}"); cat "$EU/run.$e" ;;
    *) awk -v p="$3" '$1 == p {u = $2} END {print (u == "" ? "root" : u)}' "$EU/owners" ;;
  esac
  exit 0
fi
exec "$REAL_STAT" "$@"
FAKE
cat > "$EU/bin/install" <<'FAKE'
#!/usr/bin/env bash
dir=0
owner=root
mode=755
args=()
while [ $# -gt 0 ]; do
  case "$1" in
    -d) dir=1 ;;
    -D) ;;
    -m) mode=$2; shift ;;
    -o) owner=$2; shift ;;
    -g) shift ;;
    *) args+=("$1") ;;
  esac
  shift
done
if [ "$dir" = 1 ]; then
  dest=${args[0]}
  mkdir -p "$dest"
else
  dest=${args[1]}
  mkdir -p "$(dirname "$dest")"
  cp "${args[0]}" "$dest"
fi
chmod "$mode" "$dest"
echo "$dest $owner" >> "$EU/owners"
FAKE
# systemctl giả: user của process lúc start = drop-in legacy ? pokepoke : pokepoke-<env>
cat > "$EU/bin/systemctl" <<'FAKE'
#!/usr/bin/env bash
echo "systemctl $*" >> "$EU/log"
unit=${*: -1}
env=${unit#pokepoke-backend@}
case "$1" in
  is-enabled) echo enabled ;;
  is-active) cat "$EU/state.$env" 2> /dev/null || echo inactive ;;
  show) case "$env" in dev) echo 101 ;; qa) echo 102 ;; prod) echo 103 ;; esac ;;
  stop) echo inactive > "$EU/state.$env"; rm -f "$EU/run.$env" ;;
  start)
    echo active > "$EU/state.$env"
    if [ -f "$R/etc/systemd/system/pokepoke-backend@$env.service.d/10-legacy-user.conf" ]; then
      echo pokepoke > "$EU/run.$env"
    else
      echo "pokepoke-$env" > "$EU/run.$env"
    fi
    # tại thời điểm start, dữ liệu phải thuộc đúng user sẽ chạy
    db="$R/var/lib/pokepoke/$env/pokepoke.db"
    echo "start $env as $(cat "$EU/run.$env") db=$(stat -c %U "$db") img=$(stat -c %U "$R/srv/pokepoke/$env/images/thumb/1.png")" >> "$EU/starts"
    ;;
esac
exit 0
FAKE
# /health/ready lỗi cho env FAKE_BAD khi chạy bằng user MỚI
cat > "$EU/bin/curl" <<'FAKE'
#!/usr/bin/env bash
case "${*: -1}" in *:8081/*) env=dev ;; *:8082/*) env=qa ;; *) env=prod ;; esac
[ "$env" != "${FAKE_BAD:-none}" ] || [ "$(cat "$EU/run.$env")" = pokepoke ]
FAKE
printf '#!/bin/sh\nexit 0\n' > "$EU/bin/flock"
printf '#!/bin/sh\nexit 0\n' > "$EU/bin/sleep"
chmod +x "$EU/bin"/*
REAL_STAT=$(command -v stat)
export EU REAL_STAT

eu_reset() { # máy đang chạy chung user pokepoke, cả 3 env active
  R="$EU/root"
  rm -rf "$R" "$EU"/{log,starts,owners,users,state.*,run.*}
  : > "$EU/log"
  : > "$EU/starts"
  : > "$EU/owners"
  printf 'pokepoke\n' > "$EU/users"
  local e
  for e in dev qa prod; do
    mkdir -p "$R/var/lib/pokepoke/$e" "$R/srv/pokepoke/$e/images/thumb" "$R/opt/pokepoke"
    echo db > "$R/var/lib/pokepoke/$e/pokepoke.db"
    echo old > "$R/var/lib/pokepoke/$e/pokepoke.db.before-restore"
    echo png > "$R/srv/pokepoke/$e/images/thumb/1.png"
    find "$R/var/lib/pokepoke/$e" "$R/srv/pokepoke/$e/images" | sed 's|$| pokepoke|' >> "$EU/owners"
    echo active > "$EU/state.$e"
    echo pokepoke > "$EU/run.$e"
  done
  echo dev > "$EU/pid.101"
  echo qa > "$EU/pid.102"
  echo prod > "$EU/pid.103"
  export R
}
eu_run() { # eu_run <out> [--dry-run]
  local out=$1
  shift
  PATH="$EU/bin:$PATH" BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" BOOTSTRAP_ONLY=backend BOOTSTRAP_HEALTH_TRIES=2 \
    bash "$B/src/bootstrap.sh" "$@" > "$out" 2>&1
}
eu_owner() { PATH="$EU/bin:$PATH" stat -c %U "$R$1"; }
dropins() { find "$R/etc" -name 10-legacy-user.conf 2> /dev/null | wc -l | tr -d ' '; }

if [ "$(id -u)" = 0 ]; then
  echo "  skip D23 (BOOTSTRAP_ONLY không chạy bằng root)"
else
  eu_reset
  eu_run "$EU/dry.txt" --dry-run
  check "D23 dry-run: thoát 0" test "$?" = 0
  for e in dev qa prod; do
    check "D23 dry-run: tạo user pokepoke-$e" contains "$EU/dry.txt" "change: tạo user hệ thống pokepoke-$e"
    check "D23 dry-run: chuyển $e" contains "$EU/dry.txt" "change: chuyển $e sang user pokepoke-$e"
  done
  check "D23 dry-run: không useradd / chown / stop" test -z "$(grep -E '^(useradd|chown|systemctl (stop|start|daemon-reload))' "$EU/log")"
  check "D23 dry-run: không có drop-in / unit" test "$(dropins)" = 0 -a ! -e "$R/etc/systemd"

  eu_run "$EU/real.txt"
  check "D23 chuyển: thoát 0" test "$?" = 0
  check "D23: 3 user, mỗi user nhóm riêng, nologin" test "$(grep -c '^useradd --system --user-group --no-create-home --shell /usr/sbin/nologin pokepoke-' "$EU/log")" = 3
  check "D23: start lần lượt dev, qa, prod; dữ liệu đúng chủ trước khi start" test "$(cat "$EU/starts")" = \
    "$(printf 'start %s as pokepoke-%s db=pokepoke-%s img=pokepoke-%s\n' dev dev dev dev qa qa qa qa prod prod prod prod)"
  for e in dev qa prod; do
    check "D23: $e before-restore cũng đổi chủ" test "$(eu_owner "/var/lib/pokepoke/$e/pokepoke.db.before-restore")" = "pokepoke-$e"
    check "D23: thư mục DB $e 750" test "$("$REAL_STAT" -c %a "$R/var/lib/pokepoke/$e" 2> /dev/null || "$REAL_STAT" -f %Lp "$R/var/lib/pokepoke/$e")" = 750
  done
  check "D23: không còn drop-in legacy, không còn marker" test "$(dropins)" = 0 -a -z "$(find "$R/var/lib/pokepoke" -name '.migrate-*')"
  check "D23: unit mới đã cài" cmp -s "$CONFIG/systemd/pokepoke-backend@.service" "$R/etc/systemd/system/pokepoke-backend@.service"
  check "D23: không xóa user pokepoke cũ" grep -qx pokepoke "$EU/users"

  : > "$EU/log"
  eu_run "$EU/again.txt"
  check "D23 chạy lại: thoát 0, không đổi gì" test "$?" = 0 -a -z "$(grep '^change:' "$EU/again.txt")"
  check "D23 chạy lại: không restart / chown" test -z "$(grep -E '^(useradd|chown|systemctl (stop|start|daemon-reload))' "$EU/log")"

  eu_reset
  FAKE_BAD=qa eu_run "$EU/fail.txt"
  check "D23 qa lỗi: thoát 1, báo đã trả về" test "$?" = 1 -a -n "$(grep 'ĐÃ trả qa về user pokepoke' "$EU/fail.txt")"
  check "D23 qa lỗi: dev đã chuyển" test "$(cat "$EU/run.dev")" = pokepoke-dev
  check "D23 qa lỗi: qa chạy lại bằng pokepoke, dữ liệu trả về" test "$(cat "$EU/run.qa")" = pokepoke -a "$(eu_owner /var/lib/pokepoke/qa/pokepoke.db)" = pokepoke
  check "D23 qa lỗi: prod không bị đụng" test "$(grep -c 'systemctl stop pokepoke-backend@prod' "$EU/log")" = 0 -a "$(eu_owner /var/lib/pokepoke/prod/pokepoke.db)" = pokepoke
  check "D23 qa lỗi: qa + prod còn drop-in giữ user cũ, dev không" test "$(dropins)" = 2 -a ! -e "$R/etc/systemd/system/pokepoke-backend@dev.service.d"
  eu_run "$EU/resume.txt"
  check "D23 chạy lại sau lỗi: thoát 0, không đụng dev" test "$?" = 0 -a -z "$(grep 'chuyển dev' "$EU/resume.txt")"
  check "D23 chạy lại sau lỗi: qa + prod chạy bằng user mới" test "$(cat "$EU/run.qa") $(cat "$EU/run.prod") $(dropins)" = "pokepoke-qa pokepoke-prod 0"

  eu_reset
  echo inactive > "$EU/state.qa"
  rm "$EU/run.qa"
  eu_run "$EU/stopped.txt"
  check "D23 env đang tắt: đổi quyền nhưng không start" test "$?" = 0 -a -z "$(grep 'start qa' "$EU/starts")" -a "$(eu_owner /var/lib/pokepoke/qa/pokepoke.db)" = pokepoke-qa
  # lần chuyển bị ngắt sau khi dừng env (còn marker) -> chạy lại phải start
  : > "$R/var/lib/pokepoke/.migrate-qa"
  eu_run "$EU/marker.txt"
  check "D23 bị ngắt giữa chừng: chạy lại start env" test "$?" = 0 -a "$(cat "$EU/run.qa" 2> /dev/null)" = pokepoke-qa -a ! -e "$R/var/lib/pokepoke/.migrate-qa"

  eu_reset
  rm -rf "${R:?}/var" "${R:?}/srv"
  : > "$EU/users"
  : > "$EU/owners"
  for e in dev qa prod; do echo inactive > "$EU/state.$e"; rm "$EU/run.$e"; done
  eu_run "$EU/fresh.txt"
  check "D23 máy trắng: thoát 0, không chuyển / không drop-in / không tạo user pokepoke" test "$?" = 0 -a -z "$(grep 'change: chuyển' "$EU/fresh.txt")" -a "$(dropins)" = 0 -a -z "$(grep -x pokepoke "$EU/users")"
  check "D23 máy trắng: thư mục DB thuộc đúng user" test "$(eu_owner /var/lib/pokepoke/prod)" = pokepoke-prod
fi
unset R
for pair in dev:8081 qa:8082 prod:8083; do
  check "bootstrap: cổng $pair khớp file env mẫu" grep -qxF "ADDR=127.0.0.1:${pair#*:}" "$CONFIG/env/${pair%:*}.env.example"
  check "bootstrap: có $pair trong ENV_PORTS" grep -q "^ENV_PORTS=.*$pair" "$SCRIPTS/vps/bootstrap.sh"
done
check "unit: mỗi env một user" grep -qx 'User=pokepoke-%i' "$CONFIG/systemd/pokepoke-backend@.service"
check "unit: mỗi env một group" grep -qx 'Group=pokepoke-%i' "$CONFIG/systemd/pokepoke-backend@.service"

# ---------------------------------------------------------------- 3. restore.sh
echo "== restore.sh (ssh giả + SQLite tạm)"
RS="$W/restore"
mkdir -p "$RS/data/dev"
mkdb "$RS/data/dev/pokepoke.db" 2
echo wal > "$RS/data/dev/pokepoke.db-wal"
echo shm > "$RS/data/dev/pokepoke.db-shm"
mkdb "$RS/new.db" 5
gzip -c "$RS/new.db" > "$RS/prod-2026-12-18.db.gz"
printf 'not a database, just text' | gzip -c > "$RS/bad.db.gz"
export FAKE_LOG="$RS/log.txt" FAKE_SYSTEMCTL_LOG="$RS/systemctl.txt"
renv() { # chạy restore.sh với công cụ giả
  PATH="$FB:$PATH" SSH="$FB/ssh" SCP="$FB/scp" SMOKE_SH="$FB/smoke" RESTORE_DATA_DIR="$RS/data" RESTORE_OWNER='' \
    RESTORE_SYSTEMCTL="$FB/systemctl" RESTORE_SLEEP=0 "$SCRIPTS/backup/restore.sh" "$@"
}
: > "$FAKE_LOG"
: > "$FAKE_SYSTEMCTL_LOG"
renv fakehost dev "$RS/bad.db.gz" > "$RS/out-bad.txt" 2>&1
check "backup hỏng: restore thất bại" test "$?" != 0
check "backup hỏng: DB đang chạy chưa bị đụng" test "$(users "$RS/data/dev/pokepoke.db")" = 2
check "backup hỏng: không dừng service" lacks "$FAKE_SYSTEMCTL_LOG" "stop"
check "backup hỏng: không chạy smoke" lacks "$FAKE_LOG" "smoke"

renv fakehost dev "$RS/prod-2026-12-18.db.gz" > "$RS/out-ok.txt" 2>&1
check "restore dev: thành công" test "$?" = 0
check "restore dev: DB mới (5 user)" test "$(users "$RS/data/dev/pokepoke.db")" = 5
check "restore dev: giữ before-restore (2 user)" test "$(users "$RS/data/dev/pokepoke.db.before-restore")" = 2
check "restore dev: WAL/SHM cũ đã xóa" test ! -e "$RS/data/dev/pokepoke.db-wal" -a ! -e "$RS/data/dev/pokepoke.db-shm"
check "restore dev: quyền 600" test "$(stat -c %a "$RS/data/dev/pokepoke.db" 2> /dev/null || stat -f %Lp "$RS/data/dev/pokepoke.db")" = 600
check "restore dev: stop rồi start" test "$(grep -E '^(stop|start) ' "$FAKE_SYSTEMCTL_LOG" | tr '\n' ' ')" = "stop pokepoke-backend@dev start pokepoke-backend@dev "
check "restore dev: smoke đúng URL dev" contains "$FAKE_LOG" "smoke https://dev.pokepoke-khang.duckdns.org"
check "restore dev: file tạm trên VPS đã dọn" test ! -e /tmp/pokepoke-restore-dev.db.gz

renv fakehost dev --undo > "$RS/out-undo.txt" 2>&1
check "undo: thành công" test "$?" = 0
check "undo: DB về 2 user" test "$(users "$RS/data/dev/pokepoke.db")" = 2
check "undo: before-restore đã dùng" test ! -e "$RS/data/dev/pokepoke.db.before-restore"
renv fakehost dev --undo > "$RS/out-undo2.txt" 2>&1
check "undo lần 2 (không còn before-restore) thất bại rõ ràng" test "$?" != 0

for mode in 1 2; do # 1 = start xong nhưng không active; 2 = systemctl start lỗi (lỗi nằm trong hàm)
  FAKE_START_FAIL=$mode renv fakehost dev "$RS/prod-2026-12-18.db.gz" > "$RS/out-startfail$mode.txt" 2>&1
  check "backend không lên ($mode): restore thất bại" test "$?" != 0
  check "backend không lên ($mode): tự đặt lại DB cũ (2 user)" test "$(users "$RS/data/dev/pokepoke.db")" = 2
  check "backend không lên ($mode): có báo đặt lại" contains "$RS/out-startfail$mode.txt" "đặt lại DB cũ"
done

# không đặt RESTORE_OWNER: DB thuộc chủ thư mục dữ liệu (trên VPS là pokepoke-<env>)
mkdir -p "$RS/ownbin"
# shellcheck disable=SC2016 # biến mở rộng lúc script giả chạy
printf '#!/bin/sh\necho "$*" >> "$FAKE_INSTALL_LOG"\nexec %s "$@"\n' "$(command -v install)" > "$RS/ownbin/install"
chmod +x "$RS/ownbin/install"
FAKE_INSTALL_LOG="$RS/install.txt" PATH="$RS/ownbin:$FB:$PATH" SSH="$FB/ssh" SCP="$FB/scp" SMOKE_SH="$FB/smoke" \
  RESTORE_DATA_DIR="$RS/data" RESTORE_SYSTEMCTL="$FB/systemctl" RESTORE_SLEEP=0 \
  "$SCRIPTS/backup/restore.sh" fakehost dev "$RS/prod-2026-12-18.db.gz" > "$RS/out-owner.txt" 2>&1
check "restore: thành công với owner mặc định" test "$?" = 0
dirown=$(stat -c '%U' "$RS/data/dev" 2> /dev/null || stat -f '%Su' "$RS/data/dev")
check "restore: DB thuộc chủ thư mục dữ liệu" grep -q -- "-m 600 -o $dirown -g " "$RS/install.txt"
check "restore.sh không ghi cứng user" lacks "$SCRIPTS/backup/restore.sh" "pokepoke:pokepoke"

mkdir -p "$RS/data/prod"
mkdb "$RS/data/prod/pokepoke.db" 3
echo nope | renv fakehost prod "$RS/prod-2026-12-18.db.gz" > "$RS/out-prod-no.txt" 2>&1
check "prod: không gõ đúng tên thì dừng, chưa đụng gì" test "$?" != 0 -a "$(users "$RS/data/prod/pokepoke.db")" = 3
echo prod | renv fakehost prod "$RS/prod-2026-12-18.db.gz" > "$RS/out-prod-yes.txt" 2>&1
check "prod: gõ 'prod' thì restore" test "$?" = 0 -a "$(users "$RS/data/prod/pokepoke.db")" = 5
check "prod: smoke URL prod" contains "$FAKE_LOG" "smoke https://pokepoke-khang.duckdns.org"
renv fakehost staging "$RS/prod-2026-12-18.db.gz" > /dev/null 2>&1
check "env sai bị từ chối" test "$?" = 2

# ---------------------------------------------------------------- backup-prod.sh
echo "== backup-prod.sh (SQLite tạm)"
BK="$W/backup"
mkdir -p "$BK/db" "$BK/out" "$BK/status"
sqlite3 "$BK/db/pokepoke.db" "CREATE TABLE t(x); INSERT INTO t VALUES (1);"
bk() { # bk <file trạng thái>
  BACKUP_DB="$BK/db/pokepoke.db" BACKUP_DIR="$BK/out" BACKUP_RUN_AS='' BACKUP_GROUP='' BACKUP_STATUS_FILE=$1 bash "$FLAT/backup-prod.sh"
}
st="$BK/status/backup-status.json"
( umask 077 && bk "$st" ) > "$BK/o1.txt" 2>&1
check "backup: thành công" test "$?" = 0
made=$(find "$BK/out" -name 'prod-*.db.gz')
check "backup: có đúng một file .db.gz" test -f "$made"
check "status: tên file" contains "$st" "\"file\":\"$(basename "$made")\""
check "status: kích thước" contains "$st" "\"sizeBytes\":$(wc -c < "$made" | tr -d ' '),"
check "status: integrity ok" contains "$st" '"integrity":"ok"'
check "status: thời điểm epoch" grep -qE '"finishedAt":"[0-9T:-]+Z","finishedAtEpoch":[0-9]+,' "$st"
check "status: quyền 644 dù umask chặt" test "$(stat -c %a "$st" 2> /dev/null || stat -f %Lp "$st")" = 644
check "status: không còn file tạm" test "$(find "$BK/status" -type f | wc -l | tr -d ' ')" = 1
bk "$BK/none/status.json" > "$BK/o2.txt" 2>&1
check "status không ghi được: backup vẫn thành công" test "$?" = 0
check "status không ghi được: có cảnh báo" contains "$BK/o2.txt" "WARNING could not write status file"
rm -f "$st"
bk "" > "$BK/o3.txt" 2>&1
check "BACKUP_STATUS_FILE rỗng: không ghi trạng thái" test "$?" = 0 -a ! -e "$st"
rm -f "$st"
# shellcheck disable=SC2016 # biến mở rộng lúc script giả chạy
printf '#!/bin/sh\necho "$2" >> "$RUNUSER_LOG"\nshift 3\nexec "$@"\n' > "$BK/runuser"
chmod +x "$BK/runuser"
RUNUSER_LOG="$BK/runuser.txt" PATH="$BK:$PATH" BACKUP_DB="$BK/db/pokepoke.db" BACKUP_DIR="$BK/out" BACKUP_GROUP='' \
  BACKUP_STATUS_FILE='' bash "$FLAT/backup-prod.sh" > "$BK/o-own.txt" 2>&1
check "backup: mặc định chạy sqlite3 bằng chủ thư mục DB" test "$?" = 0 -a "$(sort -u "$BK/runuser.txt")" = "$(id -un)"
printf 'not a database' > "$BK/db/pokepoke.db"
bk "$st" > "$BK/o4.txt" 2>&1
check "backup lỗi: thất bại" test "$?" != 0
check "backup lỗi: không ghi trạng thái" test ! -e "$st"

# ---------------------------------------------------------------- D17: ping + vps-health
echo "== D17: ping healthchecks.io (curl giả), backup-prod.sh, vps-health.sh"
HM="$W/mon"
mkdir -p "$HM/bin"
printf 'HC_BACKUP_URL=https://hc-ping.com/PLANTEDkey0000/backup\nHC_VPS_HEALTH_URL="https://hc-ping.com/PLANTEDkey0000/vps"\nHC_MAC_BACKUP_URL=https://hc-ping.com/PLANTEDkey0000/mac\n' > "$HM/monitoring.env"
# curl giả: ghi argv và stdin riêng; lời gọi /health/ready (không có -K) trả lỗi theo FAKE_DOWN
cat > "$HM/bin/curl" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$HM/argv"
case " $* " in
  *" -K - "*)
    url=$(sed -n 's/^url = "\(.*\)"$/\1/p')
    body=""
    while [ $# -gt 0 ]; do [ "$1" != --data-raw ] || body=$2; shift; done
    printf '%s|%s\n' "$url" "$(printf '%s' "$body" | tr '\n' ' ')" >> "$HM/pings"
    exit "${FAKE_PING_RC:-0}"
    ;;
  *:${FAKE_DOWN_PORT:-none}/health/ready*) exit 22 ;;
esac
FAKE
cat > "$HM/bin/df" <<'FAKE'
#!/usr/bin/env bash
printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/sda2 100 1 1 %s%% /\n' "${FAKE_DISK:-29}"
FAKE
cat > "$HM/bin/free" <<'FAKE'
#!/usr/bin/env bash
printf '       total used free\nMem: 100 50 50\nSwap: 1000 %s 0\n' "${FAKE_SWAP_USED:-20}"
FAKE
cat > "$HM/bin/openssl" <<'FAKE'
#!/usr/bin/env bash
if [ "$1" = s_client ]; then
  case " $* " in
    *" ${FAKE_NOCERT:-none}:443 "*) exit 1 ;;
    *" ${FAKE_OLDCERT:-none}:443 "*) printf -- '-----BEGIN CERTIFICATE-----\nOLD\n' ;;
    *) printf -- '-----BEGIN CERTIFICATE-----\nOK\n' ;;
  esac
else
  echo "$*" >> "$HM/x509"
  ! grep -q OLD
fi
FAKE
cat > "$HM/bin/systemctl" <<'FAKE'
#!/usr/bin/env bash
if [ "$2" = "pokepoke-backend@${FAKE_INACTIVE:-none}" ]; then echo failed; exit 3; fi
[ "${FAKE_NOBUS:-0}" = 0 ] || { echo "Failed to connect to bus" >&2; exit 1; }
echo active
FAKE
chmod +x "$HM/bin"/*
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
health() { # health [tham số]; biến FAKE_* đặt trước lời gọi
  : > "$HM/argv"
  : > "$HM/pings"
  : > "$HM/x509"
  HM="$HM" PATH="$HM/bin:$PATH" MONITORING_ENV="${HM_ENV:-$HM/monitoring.env}" REBOOT_FLAG="${FAKE_REBOOT:-$HM/no-reboot}" \
    HC_VPS_HEALTH_URL="${HM_URL:-}" bash "$FLAT/vps-health.sh" "$@" > "$HM/out.txt" 2>&1
}
health
check "vps-health ổn: thoát 0, một ping success kèm tóm tắt" test "$?" = 0 -a "$(wc -l < "$HM/pings" | tr -d ' ')" = 1 -a -n "$(grep '^https://hc-ping.com/PLANTEDkey0000/vps|OK: disk 29%, swap 2%' "$HM/pings")"
check "vps-health: URL không lên argv / output" test -z "$(grep PLANTED "$HM/argv" "$HM/out.txt")"
check "vps-health: curl ping dùng -m 10 --retry 3 -K -" grep -q -- '-m 10 --retry 3 .*-K -' "$HM/argv"
check "vps-health: kiểm cert 14 ngày cho 3 tên miền" test "$(grep -c -- '-checkend 1209600' "$HM/x509")" = 3
check "vps-health: hỏi /health/ready cả 3 cổng" test "$(grep -c -E '127.0.0.1:808[123]/health/ready' "$HM/argv")" = 3
HM_URL=https://hc-ping.com/fromsystemd00/vps health
check "vps-health: ưu tiên biến systemd nạp" grep -q '^https://hc-ping.com/fromsystemd00/vps|' "$HM/pings"
# hfail <tên> <chuỗi trong nội dung /fail>: gọi sau một lần health có lỗi
hfail() {
  check "vps-health $1: thoát 1, ping /fail có lý do" test "$HRC" = 1 -a -n "$(grep '/vps/fail|' "$HM/pings" | grep -F -- "$2")" -a "$(wc -l < "$HM/pings" | tr -d ' ')" = 1
}
FAKE_DISK=81 health; HRC=$?; hfail "đĩa đầy" "đĩa / đã dùng 81%"
FAKE_DISK=80 health; check "vps-health đĩa 80%: còn ổn" test "$?" = 0
FAKE_SWAP_USED=600 health; HRC=$?; hfail "swap" "swap đang dùng 60%"
FAKE_OLDCERT=qa.pokepoke-khang.duckdns.org health; HRC=$?; hfail "cert sắp hết hạn" "qa.pokepoke-khang.duckdns.org: chứng chỉ TLS còn dưới 14 ngày"
FAKE_NOCERT=pokepoke-khang.duckdns.org health; HRC=$?; hfail "không lấy được cert" "pokepoke-khang.duckdns.org: không lấy được chứng chỉ TLS"
: > "$HM/reboot"
FAKE_REBOOT="$HM/reboot" health; HRC=$?; hfail "cần reboot" "cần reboot"
FAKE_INACTIVE=qa health; HRC=$?; hfail "dịch vụ chết" "pokepoke-backend@qa không active (failed)"
FAKE_NOBUS=1 health; check "vps-health: systemctl không hỏi được systemd (DynamicUser) -> bỏ qua, vẫn OK" test "$?" = 0
FAKE_NOBUS=1 FAKE_DOWN_PORT=8082 health; HRC=$?; hfail "không hỏi được systemd, backend chết" "qa: /health/ready không trả 200"
FAKE_DOWN_PORT=8083 health; HRC=$?; hfail "health/ready lỗi" "prod: /health/ready không trả 200"
health --simulate-fail; HRC=$?; hfail "--simulate-fail" "lỗi GIẢ"
health --bogus
check "vps-health: tham số lạ -> mã 2, không ping" test "$?" = 2 -a ! -s "$HM/pings"
HM_ENV="$HM/absent.env" health
check "vps-health không có monitoring.env: không ping, vẫn thoát 0, ghi chú" test "$?" = 0 -a ! -s "$HM/pings" -a -n "$(grep 'không có HC_VPS_HEALTH_URL' "$HM/out.txt")"
FAKE_PING_RC=28 health
check "vps-health: ping lỗi không làm job lỗi" test "$?" = 0 -a -n "$(grep 'ping: WARNING' "$HM/out.txt")" -a -z "$(grep PLANTED "$HM/out.txt")"
for pair in dev:8081 qa:8082 prod:8083; do
  check "vps-health: cổng $pair khớp file env mẫu" grep -qxF "ADDR=127.0.0.1:${pair#*:}" "$CONFIG/env/${pair%:*}.env.example"
  check "vps-health: có $pair trong ENV_PORTS" grep -q "^ENV_PORTS=.*$pair" "$SCRIPTS/vps/vps-health.sh"
done

mkdir -p "$HM/db" "$HM/out"
sqlite3 "$HM/db/pokepoke.db" "CREATE TABLE t(x);"
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
bkm() { # bkm: backup-prod.sh với curl giả
  : > "$HM/argv"
  : > "$HM/pings"
  HM="$HM" PING_CURL="$HM/bin/curl" MONITORING_ENV="$HM/monitoring.env" BACKUP_DB="$HM/db/pokepoke.db" BACKUP_DIR="$HM/out" \
    BACKUP_RUN_AS='' BACKUP_GROUP='' BACKUP_STATUS_FILE='' bash "$FLAT/backup-prod.sh" > "$HM/bk.txt" 2>&1
}
pinged() { cut -d'|' -f1 "$HM/pings" | sed 's|https://hc-ping.com/PLANTEDkey0000/||' | tr '\n' ' '; }
bkm
check "backup ping: start rồi success" test "$?" = 0 -a "$(pinged)" = "backup/start backup "
check "backup ping: URL không lên argv / log" test -z "$(grep PLANTED "$HM/argv" "$HM/bk.txt")"
FAKE_PING_RC=28 bkm
check "backup: ping lỗi không làm backup lỗi" test "$?" = 0 -a -n "$(grep 'backup: wrote' "$HM/bk.txt")"
printf 'not a database' > "$HM/db/pokepoke.db"
bkm
check "backup lỗi: thất bại, ping start rồi fail kèm bước" test "$?" != 0 -a "$(pinged)" = "backup/start backup/fail " -a -n "$(grep 'bước: sqlite .backup' "$HM/pings")"
rm "$HM/db/pokepoke.db"
bkm
check "backup thiếu DB: fail nêu bước" test "$?" != 0 -a -n "$(grep '/backup/fail|.*kiểm file DB' "$HM/pings")"

# ---------------------------------------------------------------- 4. pull-backup.sh
echo "== pull-backup.sh (rsync giả)"
PB="$W/pull"
mkdir -p "$PB/remote"
mkdb "$PB/x.db" 3
gzip -c "$PB/x.db" > "$PB/remote/prod-2026-12-16.db.gz"
pull() { # pull <PULL_TODAY>
  PATH="$FB:$PATH" RSYNC="$FB/rsync" FAKE_REMOTE_DIR="$PB/remote" LOCAL_DIR="$PB/local" PULL_TODAY=$1 "$SCRIPTS/backup/pull-backup.sh"
}
pull 2026-12-16 > "$PB/o0.txt" 2>&1
check "pull-backup không có monitoring.env: ghi chú, vẫn chạy" test "$?" = 0 -a -n "$(grep 'không có HC_MAC_BACKUP_URL' "$PB/o0.txt")"
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
pullm() { : > "$HM/pings"; : > "$HM/argv"; HM="$HM" PING_CURL="$HM/bin/curl" MONITORING_ENV="$HM/monitoring.env" pull "$1" > "$PB/m.txt" 2>&1; }
pullm 2026-12-16
check "pull-backup ping success" test "$?" = 0 -a "$(pinged)" = "mac "
pullm 2026-12-19
check "pull-backup STALE: mã 3 + ping fail" test "$?" = 3 -a "$(pinged)" = "mac/fail " -a -n "$(grep 'quá cũ' "$HM/pings")"
check "pull-backup: URL không lên argv / output" test -z "$(grep PLANTED "$HM/argv" "$PB/m.txt")"
FAKE_PING_RC=28 pullm 2026-12-16
check "pull-backup: ping lỗi không làm job lỗi" test "$?" = 0
pull 2026-12-16 > "$PB/o1.txt" 2>&1
check "bản hôm nay: OK, users: 3" contains "$PB/o1.txt" "OK (integrity_check ok, users: 3)"
pull 2026-12-18 > "$PB/o2.txt" 2>&1
check "bản 2 ngày tuổi vẫn chấp nhận" test "$?" = 0
pull 2026-12-19 > "$PB/o3.txt" 2>&1
check "bản 3 ngày tuổi: thoát mã 3" test "$?" = 3
check "bản 3 ngày tuổi: nói rõ STALE" contains "$PB/o3.txt" "STALE"
check "thư mục backup quyền 700" test "$(stat -c %a "$PB/local" 2> /dev/null || stat -f %Lp "$PB/local")" = 700
printf 'garbage' > "$PB/remote/prod-2026-12-17.db.gz"
pull 2026-12-17 > "$PB/o4.txt" 2>&1
check "bản mới nhất hỏng: thất bại" test "$?" != 0

# ---------------------------------------------------------------- 5. secrets.sh
echo "== secrets.sh (thư mục tạm; ssh + sudo + systemctl + curl giả)"
SC="$W/sec"
SD="$SC/dir"
mkdir -p "$SC"
mac_of() { case "$1" in *-fcm.json) echo "${1%-fcm.json}/fcm.json" ;; *) echo "${1%.env}/backend.env" ;; esac; } # tên trên VPS -> trên Mac
mode_of() { stat -c %a "$1" 2> /dev/null || stat -f %Lp "$1"; }
# htpasswd giả: ghi argv, đọc mật khẩu từ stdin, trả một chuỗi đúng dạng bcrypt
# shellcheck disable=SC2016 # cố ý: chuỗi nguyên văn cho script giả
FAKE_HASH='$2y$12$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234'
cat > "$SC/htpasswd" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$HT_LOG"
read -r pw
[ -n "$pw" ] || exit 1
printf 'admin:%s\n\n' "$FAKE_HASH"
FAKE
chmod +x "$SC/htpasswd"
sec() { # sec <args...>
  POKEPOKE_SECRETS_DIR="$SD" HTPASSWD="$SC/htpasswd" HT_LOG="$SC/ht.log" FAKE_HASH="$FAKE_HASH" "$SCRIPTS/secrets/secrets.sh" "$@"
}
env_get() { grep "^$2=" "$SD/$1/backend.env" | tail -n 1 | cut -d= -f2-; }
env_set() { # env_set <file> <TÊN> <giá trị> (chỉ cho test)
  grep -v "^$2=" "$SD/$1" > "$SC/tmp.env" || true
  printf '%s=%s\n' "$2" "$3" >> "$SC/tmp.env"
  cp "$SC/tmp.env" "$SD/$1"
  chmod 600 "$SD/$1"
}
fill_secrets() { # dựng thư mục secret hợp lệ, có giá trị "cài cắm" để soi output
  rm -rf "$SD"
  sec init > "$SC/init.txt" 2>&1
  local e
  for e in dev qa prod; do
    env_set "$e/backend.env" GOOGLE_CLIENT_IDS "PLANTEDCLIENT-$e"
    sec gen-jwt "$e" >> "$SC/init.txt" 2>&1
    printf 'matkhau-PLANTEDPW\nmatkhau-PLANTEDPW\n' | sec gen-admin "$e" >> "$SC/init.txt" 2>&1
    printf '{"type":"service_account","client_email":"a@b","private_key":"PLANTEDPRIVATE-%s"}\n' "$e" > "$SD/$e/fcm.json"
    chmod 600 "$SD/$e/fcm.json"
  done
  env_set duckdns.env DUCKDNS_TOKEN "PLANTEDTOKEN-0000-1111-2222"
  env_set monitoring.env HC_BACKUP_URL "$HC_B"
  env_set monitoring.env HC_VPS_HEALTH_URL "$HC_V"
  env_set monitoring.env HC_MAC_BACKUP_URL "$HC_M"
}
HC_B=https://hc-ping.com/PLANTEDpingkey000000/backup
HC_V=https://hc-ping.com/PLANTEDpingkey000000/vps-health
HC_M=https://hc-ping.com/1a2b3c4d-0000-1111-2222-0123456789ab
no_secrets() { # no_secrets <file output...>: không lộ giá trị đã cài cắm hay khóa đã sinh
  local f k
  for f in "$@"; do
    ! grep -q -e PLANTED -e "$FAKE_HASH" "$f" || { grep -n -e PLANTED "$f" >&2; return 1; }
    for k in $(cat "$SD"/*/backend.env 2> /dev/null | grep '^JWT_SIGNING_KEYS=' | cut -d= -f2- | tr ',' '\n' | cut -d: -f2); do
      [ "$k" = CHANGE_ME ] || ! grep -qF -- "$k" "$f" || return 1
    done
  done
}

sec init > "$SC/o0.txt" 2>&1
check "secrets init: thoát 0" test "$?" = 0
check "secrets init: thư mục 700, file 600" test "$(mode_of "$SD")" = 700 -a "$(mode_of "$SD/dev")" = 700 -a "$(mode_of "$SD/dev/backend.env")" = 600 -a "$(mode_of "$SD/duckdns.env")" = 600
echo "# của tôi" >> "$SD/qa/backend.env"
sec init > /dev/null 2>&1
check "secrets init: không ghi đè" contains "$SD/qa/backend.env" "# của tôi"
sec check > "$SC/o1.txt" 2>&1
check "check mẫu chưa điền: đỏ" test "$?" != 0
for item in "dev/backend.env: GOOGLE_CLIENT_IDS: còn giá trị mẫu" "prod/backend.env: JWT_SIGNING_KEYS: còn giá trị mẫu" \
  "qa/backend.env: ADMIN_PASSWORD_HASH: còn giá trị mẫu" "duckdns.env: DUCKDNS_TOKEN: chưa điền" "dev/fcm.json: không có file"; do
  check "check mẫu: báo $item" contains "$SC/o1.txt" "$item"
done

fill_secrets
sec check > "$SC/o2.txt" 2>&1
check "check thư mục hợp lệ: xanh" test "$?" = 0
check "init / gen-jwt / gen-admin / check: không in secret" no_secrets "$SC/init.txt" "$SC/o2.txt"
for e in dev qa prod; do
  check "gen-jwt $e: kid theo giờ + 32 byte base64" grep -qE '^JWT_SIGNING_KEYS=k[0-9]{14}:[A-Za-z0-9+/]{43}=$' "$SD/$e/backend.env"
  check "gen-admin $e: bcrypt trong nháy đơn, một dòng" test "$(grep -c '^ADMIN_PASSWORD_HASH=' "$SD/$e/backend.env")" = 1 -a "$(env_get "$e" ADMIN_PASSWORD_HASH)" = "'$FAKE_HASH'"
done
check "gen-admin: mật khẩu không lên dòng lệnh, cost 12" test "$(sort -u "$SC/ht.log")" = "-niBC 12 admin"
printf 'mot-mat-khau\nkhac-mat-khau\n' | sec gen-admin dev > "$SC/o3.txt" 2>&1
check "gen-admin: hai lần khác nhau -> lỗi" test "$?" != 0
printf 'ngan\nngan\n' | sec gen-admin dev > /dev/null 2>&1
check "gen-admin: mật khẩu ngắn -> lỗi" test "$?" != 0
if command -v htpasswd > /dev/null; then
  cp "$SD/dev/backend.env" "$SC/dev.keep"
  printf 'matkhau-that-123\nmatkhau-that-123\n' | POKEPOKE_SECRETS_DIR="$SD" "$SCRIPTS/secrets/secrets.sh" gen-admin dev > /dev/null 2>&1
  sec check dev > "$SC/o4.txt" 2>&1
  check "gen-admin với htpasswd thật: check xanh" test "$?" = 0
  cp "$SC/dev.keep" "$SD/dev/backend.env"
fi
sec gen-jwt dev > "$SC/o5.txt" 2>&1
check "gen-jwt khi đã có khóa (không --rotate): từ chối" test "$?" != 0
old=$(env_get dev JWT_SIGNING_KEYS)
sec gen-jwt dev --rotate > "$SC/o6.txt" 2>&1
check "gen-jwt --rotate: khóa mới đứng đầu, khóa cũ giữ sau" test "$?" = 0 -a "$(env_get dev JWT_SIGNING_KEYS | cut -d, -f2)" = "$old" -a "$(env_get dev JWT_SIGNING_KEYS | cut -d, -f1)" != "$old"
check "gen-jwt --rotate: check vẫn xanh, không in khóa" no_secrets "$SC/o6.txt"
sec check dev > /dev/null 2>&1
check "sau rotate: check xanh" test "$?" = 0
new=$(env_get dev JWT_SIGNING_KEYS | cut -d, -f1)
sec gen-jwt dev --prune > "$SC/o7.txt" 2>&1
check "gen-jwt --prune: chỉ còn khóa mới, nhắc 16 phút" test "$(env_get dev JWT_SIGNING_KEYS)" = "$new" -a -n "$(grep '16 phút' "$SC/o7.txt")"
before=$(cksum "$SD/dev/backend.env")
sec gen-jwt dev --rotate --dry-run > /dev/null 2>&1
check "gen-jwt --dry-run: không ghi" test "$before" = "$(cksum "$SD/dev/backend.env")"

# bad <tên> <chuỗi mong đợi>: sau khi test đã phá một thứ, check phải đỏ, nêu đúng lỗi, không lộ giá trị
bad() {
  sec check > "$SC/bad.txt" 2>&1
  local rc=$?
  check "check bắt $1" test "$rc" != 0 -a -n "$(grep -F -- "$2" "$SC/bad.txt")"
  check "check bắt $1: không in giá trị" no_secrets "$SC/bad.txt"
  cp -R "$SC/good/." "$SD/"
  chmod 600 "$SD"/*.env "$SD"/*/*
}
cp -R "$SD" "$SC/good"
sec check monitoring > "$SC/mon0.txt" 2>&1
check "check monitoring hợp lệ (key/slug + uuid): xanh, không in URL" test "$?" = 0 -a -z "$(grep hc-ping.com/ "$SC/mon0.txt" | grep PLANTED)"
grep -v '^DB_PATH=' "$SC/good/dev/backend.env" > "$SD/dev/backend.env"
bad "thiếu biến" "dev/backend.env: DB_PATH: thiếu"
env_set qa/backend.env PUSH_TOPICS 'CHANGE_ME'
bad "giá trị mẫu" "qa/backend.env: PUSH_TOPICS: còn giá trị mẫu"
env_set qa/backend.env ENV prod
bad "ENV sai file" "qa/backend.env: ENV: không khớp"
env_set prod/backend.env ADDR 127.0.0.1:9999
bad "cổng khác mẫu" "prod/backend.env: ADDR: khác file mẫu"
env_set prod/backend.env ADMIN_PASSWORD_HASH "'PLANTEDNOTBCRYPT'"
bad "bcrypt sai" "prod/backend.env: ADMIN_PASSWORD_HASH: không phải bcrypt"
env_set dev/backend.env JWT_SIGNING_KEYS "k1:$(printf 'ngan' | base64)"
bad "khóa JWT ngắn" "mục 1 có 4 byte"
env_set dev/backend.env JWT_SIGNING_KEYS "$(env_get dev JWT_SIGNING_KEYS),$(env_get dev JWT_SIGNING_KEYS)"
bad "kid trùng" "mục 2 trùng kid"
env_set qa/backend.env JWT_SIGNING_KEYS "$(env_get dev JWT_SIGNING_KEYS)"
bad "hai env chung khóa" "trùng khóa với dev/backend.env"
env_set dev/backend.env TRUSTED_PROXY 'true   # ghi chú PLANTEDCOMMENT'
bad "comment cuối dòng" "dev/backend.env: TRUSTED_PROXY: có comment cuối dòng"
echo 'PLANTEDGARBAGE' >> "$SD/dev/backend.env"
bad "dòng rác (không in dòng)" "không có dạng TÊN=giá trị"
echo '{PLANTEDBROKEN' > "$SD/dev/fcm.json"
bad "JSON hỏng" "dev/fcm.json: không phải JSON"
echo '{"type":"authorized_user","x":"PLANTEDX"}' > "$SD/dev/fcm.json"
bad "JSON không phải service account" "không phải key service account"
chmod 644 "$SD/qa/backend.env"
bad "quyền rộng (env)" "qa/backend.env: quyền 644 quá rộng"
chmod 640 "$SD/prod/fcm.json"
bad "quyền rộng (fcm)" "prod/fcm.json: quyền 640 quá rộng"
env_set duckdns.env DUCKDNS_DOMAINS hanzi-khang
bad "thiếu tên miền" "duckdns.env: DUCKDNS_DOMAINS: thiếu pokepoke-khang"
env_set prod/backend.env PUBLIC_IMAGE_BASE_URL https://pokepoke-prod.duckdns.org/images
bad "URL ảnh tên miền cũ" "prod/backend.env: PUBLIC_IMAGE_BASE_URL: không đúng tên miền của prod"
env_set qa/backend.env PUBLIC_BASE_URL https://pokepoke-qa.duckdns.org
bad "PUBLIC_BASE_URL tên miền cũ" "qa/backend.env: PUBLIC_BASE_URL: không đúng tên miền của qa"
env_set duckdns.env DUCKDNS_DOMAINS pokepoke-khang,pokepoke-dev
sec check duckdns > "$SC/legacy.txt" 2>&1
check "check: tên cũ chỉ cảnh báo" test "$?" = 0 -a -n "$(grep 'CẢNH BÁO.*tên cũ pokepoke-dev' "$SC/legacy.txt")"
cp "$SC/good/duckdns.env" "$SD/duckdns.env"
chmod 600 "$SD/duckdns.env"

env_set monitoring.env HC_BACKUP_URL https://example.com/PLANTEDurl
bad "URL ping sai máy chủ" "monitoring.env: HC_BACKUP_URL: phải dạng"
env_set monitoring.env HC_VPS_HEALTH_URL https://hc-ping.com/PLANTEDshort
bad "URL ping thiếu slug" "monitoring.env: HC_VPS_HEALTH_URL: phải dạng"
env_set monitoring.env HC_MAC_BACKUP_URL CHANGE_ME
bad "URL ping còn giá trị mẫu" "monitoring.env: HC_MAC_BACKUP_URL: còn giá trị mẫu"
env_set monitoring.env HC_VPS_HEALTH_URL "$HC_B"
bad "hai check chung URL" "trùng URL với HC_BACKUP_URL"
chmod 644 "$SD/monitoring.env"
bad "quyền rộng (monitoring)" "monitoring.env: quyền 644 quá rộng"
env_set monitoring.env HC_MAC_BACKUP_URL ''
sec check monitoring > "$SC/mon.txt" 2>&1
check "check monitoring: URL trống chỉ cảnh báo" test "$?" = 0 -a -n "$(grep 'HC_MAC_BACKUP_URL trống' "$SC/mon.txt")"
rm "$SD/monitoring.env"
sec check > "$SC/mon2.txt" 2>&1
check "check: không có monitoring.env vẫn xanh + cảnh báo" test "$?" = 0 -a -n "$(grep 'CẢNH BÁO monitoring.env: không có file' "$SC/mon2.txt")"
cp "$SC/good/monitoring.env" "$SD/"
chmod 600 "$SD/monitoring.env"

# set-urls: chỉ đổi 2 biến URL, giữ mọi thứ khác
env_set dev/backend.env PUBLIC_IMAGE_BASE_URL https://pokepoke-dev.duckdns.org/images
env_set dev/backend.env PUBLIC_BASE_URL https://pokepoke-dev.duckdns.org
others() { grep -v -E '^PUBLIC_(IMAGE_)?BASE_URL=' "$1"; }
others "$SD/dev/backend.env" > "$SC/others.before"
before=$(cksum "$SD/dev/backend.env")
sec set-urls --dry-run > "$SC/u0.txt" 2>&1
check "set-urls --dry-run: không ghi" test "$?" = 0 -a "$before" = "$(cksum "$SD/dev/backend.env")" -a -n "$(grep 'dry-run.*dev/backend.env' "$SC/u0.txt")"
sec set-urls > "$SC/u1.txt" 2>&1
check "set-urls: thoát 0, không in secret" no_secrets "$SC/u1.txt" "$SC/u0.txt"
check "set-urls: đặt đúng 2 URL" test "$(env_get dev PUBLIC_IMAGE_BASE_URL)" = https://dev.pokepoke-khang.duckdns.org/images -a "$(env_get dev PUBLIC_BASE_URL)" = https://dev.pokepoke-khang.duckdns.org
others "$SD/dev/backend.env" > "$SC/others.after"
check "set-urls: dòng khác giữ nguyên, quyền 600" test -z "$(cmp "$SC/others.before" "$SC/others.after" 2>&1)" -a "$(mode_of "$SD/dev/backend.env")" = 600
check "set-urls: không thêm PUBLIC_BASE_URL khi chưa có" test -z "$(grep '^PUBLIC_BASE_URL=' "$SD/prod/backend.env")"
sec check > /dev/null 2>&1
check "sau set-urls: check xanh" test "$?" = 0
cp -R "$SC/good/." "$SD/"
sec check > /dev/null 2>&1
check "sau khi khôi phục: check xanh lại" test "$?" = 0

# install / pull: "VPS" là thư mục tạm
SV="$SC/vps"
cat > "$SC/curl" <<'FAKE'
#!/usr/bin/env bash
echo "curl $*" >> "$SC/sys.log"
[ "${FAKE_HEALTH_FAIL:-0}" = 0 ]
FAKE
chmod +x "$SC/curl"
vps_reset() {
  rm -rf "$SV"
  mkdir -p "$SV/h/etc" "$SV/h/opt/dev/current" "$SV/h/opt/qa/current" "$SV/h/opt/prod/current"
  : > "$SC/sys.log"
  : > "$SC/ssh.log"
}
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
inst() { # inst <mật khẩu sudo gõ vào> <args...>
  local pw=$1
  shift
  printf '%s\n' "$pw" | PATH="$FB:$PATH" SSH="$FB/ssh" FAKE_ROOT="$SV" FAKE_LOG="$SC/ssh.log" FAKE_SYSTEMCTL_LOG="$SC/sys.log" \
    SECRETS_REMOTE_DIR=etc/pokepoke SECRETS_CURRENT_ROOT=opt SECRETS_SYSTEMCTL="$FB/systemctl" SECRETS_CURL="$SC/curl" SECRETS_HEALTH_TRIES=1 SC="$SC" \
    POKEPOKE_SECRETS_DIR="$SD" "$SCRIPTS/secrets/secrets.sh" "$@"
}
vps_reset
FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO install h --dry-run > "$SC/i0.txt" 2>&1
check "install --dry-run: thoát 0, 7 file 'sẽ đổi', không ghi" test "$?" = 0 -a "$(grep -c 'sẽ đổi' "$SC/i0.txt")" = 7 -a ! -e "$SV/h/etc/pokepoke"
: > "$SC/ssh.log"
FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO install h > "$SC/i1.txt" 2>&1
check "install (sudo cần mật khẩu): thành công" test "$?" = 0
check "install: 7 file 'đổi'" test "$(grep -c ': đổi$' "$SC/i1.txt")" = 7
for f in dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json; do
  check "install: $f đúng nội dung, 600" test -z "$(cmp "$SD/$(mac_of "$f")" "$SV/h/etc/pokepoke/$f" 2>&1)" -a "$(mode_of "$SV/h/etc/pokepoke/$f")" = 600
done
check "install: monitoring.env chỉ có 2 URL của VPS, 600" test "$(cat "$SV/h/etc/pokepoke/monitoring.env")" = "$(printf 'HC_BACKUP_URL=%s\nHC_VPS_HEALTH_URL=%s' "$HC_B" "$HC_V")" -a "$(mode_of "$SV/h/etc/pokepoke/monitoring.env")" = 600
check "install: thư mục 700" test "$(mode_of "$SV/h/etc/pokepoke")" = 700
check "install: một phiên ssh duy nhất" test "$(grep -c '^ssh h ' "$SC/ssh.log")" = 1
check "install: không restart khi không --restart" lacks "$SC/sys.log" "restart"
check "install: không in secret / mật khẩu sudo" no_secrets "$SC/i1.txt" "$SC/i0.txt"
check "install: secret không lên dòng lệnh ssh" no_secrets "$SC/ssh.log"
FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO install h --restart > "$SC/i2.txt" 2>&1
check "install lần 2: 7 file 'không đổi', không restart" test "$?" = 0 -a "$(grep -c 'không đổi' "$SC/i2.txt")" = 7 -a -z "$(grep restart "$SC/sys.log")"
sec gen-jwt qa --rotate > /dev/null 2>&1
FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO install h --restart > "$SC/i3.txt" 2>&1
check "install --restart: chỉ restart env có file đổi" test "$?" = 0 -a "$(grep '^restart' "$SC/sys.log")" = "restart pokepoke-backend@qa"
check "install --restart: chờ /health/ready đúng cổng" contains "$SC/sys.log" "http://127.0.0.1:8082/health/ready"
sec gen-jwt qa --prune > /dev/null 2>&1
FAKE_HEALTH_FAIL=1 FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO install h qa --restart > "$SC/i4.txt" 2>&1
check "install --restart: health không lên -> lỗi" test "$?" != 0 -a -n "$(grep 'health/ready không lên' "$SC/i4.txt")"
vps_reset
FAKE_SUDO_PW='' inst '' install h > "$SC/i5.txt" 2>&1
check "install (sudo không mật khẩu): dòng mật khẩu bị bỏ qua, đúng nội dung" test "$?" = 0 -a -z "$(cmp "$SD/prod/backend.env" "$SV/h/etc/pokepoke/prod.env" 2>&1)"
vps_reset
FAKE_SUDO_PW=dung inst sai install h > "$SC/i6.txt" 2>&1
check "install: sai mật khẩu -> lỗi, không cài gì, không in secret" test "$?" != 0 -a ! -e "$SV/h/etc/pokepoke"
check "install sai mật khẩu: output sạch" no_secrets "$SC/i6.txt"
chmod 644 "$SD/qa/backend.env"
: > "$SC/ssh.log"
inst '' install h > "$SC/i7.txt" 2>&1
check "install: check đỏ -> không ssh, không cài gì" test "$?" != 0 -a ! -s "$SC/ssh.log" -a ! -e "$SV/h/etc/pokepoke"
chmod 600 "$SD/qa/backend.env"

FAKE_SUDO_PW=pw inst pw install h > /dev/null 2>&1
cp -R "$SD" "$SC/mac.orig"
rm -r "${SD:?}"/dev "${SD:?}"/qa "${SD:?}"/prod "${SD:?}"/monitoring.env
FAKE_SUDO_PW=PLANTEDSUDO inst PLANTEDSUDO pull h > "$SC/p1.txt" 2>&1
check "pull: thành công, check xanh" test "$?" = 0 -a -n "$(grep 'check OK' "$SC/p1.txt")"
for f in dev/backend.env prod/backend.env qa/fcm.json; do
  check "pull: $f giống VPS, 600" test -z "$(cmp "$SC/mac.orig/$f" "$SD/$f" 2>&1)" -a "$(mode_of "$SD/$f")" = 600
done
check "pull: monitoring.env có 2 URL từ VPS" test "$(grep -c '^HC_' "$SD/monitoring.env")" = 2
check "pull: không in secret" no_secrets "$SC/p1.txt"
check "pull: không còn file tạm" test -z "$(find "$SD" -name '.pull-*' -o -name '.tmp-*')"
echo "# bản sửa trên Mac" >> "$SD/dev/backend.env"
FAKE_SUDO_PW=pw inst pw pull h > "$SC/p2.txt" 2>&1
check "pull: file đã có -> từ chối, giữ nguyên" test "$?" != 0 -a -n "$(grep -- '--force' "$SC/p2.txt")" -a -n "$(grep 'bản sửa trên Mac' "$SD/dev/backend.env")"
FAKE_SUDO_PW=pw inst pw pull h --force > "$SC/p3.txt" 2>&1
check "pull --force: ghi đè" test "$?" = 0 -a -z "$(grep 'bản sửa trên Mac' "$SD/dev/backend.env")"

check "pull --force: giữ HC_MAC_BACKUP_URL đang có" test -z "$(env_set monitoring.env HC_MAC_BACKUP_URL "$HC_M"; FAKE_SUDO_PW=pw inst pw pull h --force > "$SC/p4.txt" 2>&1; grep -qxF "HC_MAC_BACKUP_URL=$HC_M" "$SD/monitoring.env" || echo mất)"

echo "== secrets.sh migrate (file kiểu cũ -> folder từng env)"
rm -rf "$SC/new"
cp -Rp "$SD" "$SC/new"
to_old() { # đưa $SD về kiểu cũ: dev.env, dev-fcm.json... nằm cùng một chỗ
  rm -rf "$SD"
  cp -Rp "$SC/new" "$SD"
  local e
  for e in dev qa prod; do
    mv "$SD/$e/backend.env" "$SD/$e.env"
    mv "$SD/$e/fcm.json" "$SD/$e-fcm.json"
    rmdir "$SD/$e"
  done
}
to_old
cp -Rp "$SD" "$SC/old"
for c in init check "gen-jwt dev --rotate" "set-urls" "install h" "pull h --force"; do
  # shellcheck disable=SC2086 # cố ý tách từ
  inst '' $c > "$SC/g.txt" 2>&1
  check "còn file kiểu cũ: '$c' dừng, chỉ lệnh migrate, không đổi gì" test "$?" != 0 -a -n "$(grep 'secrets.sh migrate' "$SC/g.txt")" -a -z "$(diff -r "$SC/old" "$SD" 2>&1)"
done
sec migrate --dry-run > "$SC/m0.txt" 2>&1
check "migrate --dry-run: báo 6 file, không đổi gì" test "$?" = 0 -a "$(grep -c 'sẽ chuyển' "$SC/m0.txt")" = 6 -a -z "$(diff -r "$SC/old" "$SD" 2>&1)"
mkdir "$SD/qa"
echo "bản khác" > "$SD/qa/backend.env"
sec migrate > "$SC/m1.txt" 2>&1
check "migrate: file đích đã có -> từ chối, chưa chuyển file nào" test "$?" != 0 -a -f "$SD/dev.env" -a -f "$SD/qa.env" -a "$(cat "$SD/qa/backend.env")" = "bản khác"
rm -r "$SD/qa"
chmod 640 "$SD/qa.env"
sec migrate > "$SC/m2.txt" 2>&1
check "migrate: thành công, nội dung giữ nguyên" test "$?" = 0 -a -z "$(diff -r "$SC/new" "$SD" 2>&1)"
check "migrate: folder 700; file giữ quyền cũ để check báo" test "$(mode_of "$SD/qa")" = 700 -a "$(mode_of "$SD/dev/backend.env")" = 600 -a "$(mode_of "$SD/qa/backend.env")" = 640
chmod 600 "$SD/qa/backend.env"
check "migrate: không in secret" no_secrets "$SC/m0.txt" "$SC/m1.txt" "$SC/m2.txt" "$SC/g.txt"
sec check > /dev/null 2>&1
check "sau migrate: check xanh" test "$?" = 0
FAKE_SUDO_PW=pw inst pw install h > "$SC/m3.txt" 2>&1
check "sau migrate: install thấy 7 file không đổi so với VPS" test "$?" = 0 -a "$(grep -c 'không đổi' "$SC/m3.txt")" = 7
sec migrate > "$SC/m4.txt" 2>&1
check "migrate lần 2: không làm gì" test "$?" = 0 -a -n "$(grep 'không cần chuyển' "$SC/m4.txt")"

# ---------------------------------------------------------------- 6. duckdns.sh
echo "== duckdns.sh (curl + dig giả)"
DK="$W/duck"
mkdir -p "$DK"
cat > "$DK/curl" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$DK/argv"
cat >> "$DK/stdin"
printf '%s' "${DK_BODY:-OK}"
FAKE
cat > "$DK/dig" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$DK/dig.log"
n=$(wc -l < "$DK/dig.log" | tr -d ' ')
if [ "$n" -le "${DK_STALE:-0}" ]; then echo 9.9.9.9; else echo "${DK_IP:-10.1.2.3}"; fi
FAKE
chmod +x "$DK"/*
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
duck() { : > "$DK/argv"; : > "$DK/stdin"; : > "$DK/dig.log"; DK="$DK" CURL="$DK/curl" DIG="$DK/dig" DUCKDNS_INTERVAL=0 POKEPOKE_SECRETS_DIR="$SD" "$SCRIPTS/setup/duckdns.sh" "$@"; }
DK_STALE=3 duck 10.1.2.3 > "$DK/o1.txt" 2>&1
check "duckdns: OK + chờ tới khi DNS đúng" test "$?" = 0 -a "$(wc -l < "$DK/dig.log" | tr -d ' ')" -gt 4
check "duckdns: hỏi cả 8.8.8.8 và 1.1.1.1, đủ 2 tên" test "$(grep -c '@1.1.1.1 hanzi-khang.duckdns.org' "$DK/dig.log")" -ge 1 -a "$(grep -c '@8.8.8.8 pokepoke-khang.duckdns.org' "$DK/dig.log")" -ge 1
check "duckdns: token không lên argv của curl" lacks "$DK/argv" "PLANTEDTOKEN"
check "duckdns: argv chỉ dùng -K -" grep -q -- '-K -' "$DK/argv"
check "duckdns: token + ip đi qua stdin" grep -q 'domains=pokepoke-khang,hanzi-khang&token=PLANTEDTOKEN-0000-1111-2222&ip=10.1.2.3' "$DK/stdin"
check "duckdns: không in token" lacks "$DK/o1.txt" "PLANTEDTOKEN"
DK_BODY=KO duck 10.1.2.3 > "$DK/o2.txt" 2>&1
check "duckdns: KO -> lỗi, không in token, không chờ DNS" test "$?" != 0 -a ! -s "$DK/dig.log" -a -z "$(grep PLANTEDTOKEN "$DK/o2.txt")"
DK_STALE=999 DUCKDNS_TIMEOUT=0 duck 10.1.2.3 > "$DK/o3.txt" 2>&1
check "duckdns: quá hạn -> lỗi rõ" test "$?" != 0 -a -n "$(grep 'chưa thấy IP mới' "$DK/o3.txt")"
duck 10.1.2.3 --no-wait > /dev/null 2>&1
check "duckdns --no-wait: không dig" test "$?" = 0 -a ! -s "$DK/dig.log"
duck 10.1.2.3 --dry-run > "$DK/o4.txt" 2>&1
check "duckdns --dry-run: không gọi curl" test "$?" = 0 -a ! -s "$DK/argv"
for badip in 1.2.3 1.2.3.256 pokepoke "1.2.3.4&x=1"; do
  duck "$badip" > /dev/null 2>&1
  check "duckdns: từ chối IP '$badip'" test "$?" = 2 -a ! -s "$DK/argv"
done

# ---------------------------------------------------------------- 7. provision.sh
echo "== provision.sh (ssh / git / script con giả)"
PV="$W/prov"
mkdir -p "$PV/bin" "$PV/secrets/ci"
for e in dev qa prod; do : > "$PV/secrets/ci/ci_$e"; : > "$PV/secrets/ci/ci_$e.pub"; done
: > "$PV/restore.db.gz"
cat > "$PV/bin/ssh" <<'FAKE'
#!/usr/bin/env bash
if [ "$1" = -G ]; then echo "hostname 10.0.0.9"; exit 0; fi
while [ $# -gt 0 ]; do case "$1" in -o) shift 2 ;; -t) shift ;; *) break ;; esac; done
host=$1
shift
echo "ssh $host $*" >> "$PV/log"
case "$*" in
  true) case " ${PV_DOWN:-} " in *" $host "*) exit 255 ;; esac ;;
  "passwd -S deploy") echo "deploy ${PV_PWSTATE:-P} x" ;;
  "sudo -S"*)
    IFS= read -r pw || true
    echo "$pw" >> "$PV/sudo-stdin"
    case "$*" in *bootstrap.sh*) exit "${PV_BOOT_RC:-0}" ;; esac
    ;;
  *--password-stdin*)
    IFS= read -r pw || true
    echo "$pw" >> "$PV/root-stdin"
    exit "${PV_BOOT_RC:-0}"
    ;;
  *bootstrap.sh*) exit "${PV_BOOT_RC:-0}" ;;
esac
FAKE
cat > "$PV/bin/scp" <<'FAKE'
#!/usr/bin/env bash
echo "scp $*" >> "$PV/log"
FAKE
cat > "$PV/bin/git" <<'FAKE'
#!/usr/bin/env bash
case "$*" in
  "tag -l v*") [ -n "${PV_NOTAG:-}" ] || printf 'v1.9.0\nv1.10.0\nv1.2.0\nv2.0.0-rc1\nvnext\n' ;;
  "rev-parse --abbrev-ref HEAD") echo "${PV_BRANCH:-main}" ;;
  "rev-parse --short HEAD") echo abc1234 ;;
  "rev-parse "*) echo abc1234full ;;
  "status --porcelain") printf '%s' "${PV_DIRTY:-}" ;;
  fetch*) : ;;
esac
FAKE
# script con giả: ghi tên + tham số; nếu được đưa mật khẩu qua fd thì ghi riêng (kiểm: không qua argv / env)
cat > "$PV/bin/child" <<'FAKE'
#!/usr/bin/env bash
name=$(basename "$0")
echo "$name $*" >> "$PV/log"
if [ -n "${POKEPOKE_SUDO_PW_FD:-}" ]; then
  IFS= read -r pw <&"$POKEPOKE_SUDO_PW_FD" || true
  echo "$name $pw" >> "$PV/fd-pw"
fi
[ "$name" != deploy ] || echo "env SSH_HOST=${SSH_HOST:-} SMOKE_RESOLVE_IP=${SMOKE_RESOLVE_IP:-}" >> "$PV/log"
env > "$PV/env.$name"
case " ${PV_FAIL:-} " in *" $name:$1 "* | *" $name "*) exit "${PV_RC:-1}" ;; esac
FAKE
cat > "$PV/bin/curl" <<'FAKE'
#!/usr/bin/env bash
echo "curl $*" >> "$PV/log"
n=$(grep -c '^curl ' "$PV/log")
[ "$n" -gt "${PV_CERT_FAIL:-0}" ]
FAKE
for n in secrets ci-keys duckdns deploy restore; do cp "$PV/bin/child" "$PV/bin/$n"; done
chmod +x "$PV/bin"/*
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
pv() { # pv <stdin> <args...>
  local input=$1
  shift
  : > "$PV/log"
  : > "$PV/fd-pw"
  : > "$PV/sudo-stdin"
  : > "$PV/root-stdin"
  printf '%b' "$input" | PV="$PV" SSH="$PV/bin/ssh" SCP="$PV/bin/scp" GIT="$PV/bin/git" CURL="$PV/bin/curl" DIG=true \
    SECRETS_SH="$PV/bin/secrets" CI_KEYS_SH="$PV/bin/ci-keys" DUCKDNS_SH="$PV/bin/duckdns" DEPLOY_SH="$PV/bin/deploy" RESTORE_SH="$PV/bin/restore" \
    POKEPOKE_SECRETS_DIR="$PV/secrets" PROVISION_CERT_SLEEP=0 PROVISION_CERT_TRIES=6 "$SCRIPTS/setup/provision.sh" "$@"
}
calls() { grep -E '^(secrets|ci-keys|duckdns|deploy|restore|scp) |bootstrap\.sh' "$PV/log" | grep -v 'rm -rf' | sed -E 's/^scp .*/scp/; s/^ssh ([^ ]*) .*bootstrap\.sh.*/bootstrap \1/' | tr '\n' ';'; }

pv 'PLANTEDPW1\n' fakehost > "$PV/o1.txt" 2>&1
check "provision (máy đang chạy): thoát 0" test "$?" = 0
want="secrets check;scp;bootstrap fakehost;secrets install fakehost --restart;ci-keys fakehost --install-only;duckdns 10.0.0.9;deploy dev;deploy qa --ref v1.10.0;deploy prod v1.10.0;ci-keys fakehost --github-host;"
check "provision: đúng thứ tự bước, tag mới nhất theo số (được: $(calls))" test "$(calls)" = "$want"
check "provision: deploy tới host + smoke thẳng IP" contains "$PV/log" "env SSH_HOST=fakehost SMOKE_RESOLVE_IP=10.0.0.9"
check "provision: curl chứng chỉ dùng --resolve đúng IP" contains "$PV/log" "--resolve pokepoke-khang.duckdns.org:443:10.0.0.9"
check "provision: hỏi mật khẩu một lần, đưa cho script con qua fd" test "$(sort "$PV/fd-pw" | tr '\n' ';')" = "ci-keys PLANTEDPW1;deploy PLANTEDPW1;deploy PLANTEDPW1;deploy PLANTEDPW1;secrets PLANTEDPW1;"
check "provision: bootstrap nhận mật khẩu qua stdin" contains "$PV/sudo-stdin" "PLANTEDPW1"
check "provision: mật khẩu không ở argv / output" test -z "$(grep PLANTEDPW1 "$PV/log" "$PV/o1.txt")"
check "provision: mật khẩu không ở biến môi trường script con" test -z "$(grep PLANTEDPW1 "$PV"/env.*)"
pv 'matkhaumoi1\nmatkhaumoi1\n' 10.0.0.7 > "$PV/o2.txt" 2>&1
check "provision <ip> đã có deploy: dùng deploy@ip, không đặt mật khẩu mới" test "$?" = 0 -a -n "$(grep '^secrets install deploy@10.0.0.7' "$PV/log")" -a ! -s "$PV/root-stdin"
PV_DOWN="deploy@10.0.0.7" PV_PWSTATE=L pv 'matkhaumoi1\nmatkhaumoi1\n' 10.0.0.7 --to bootstrap > "$PV/o3.txt" 2>&1
check "provision máy trắng: deploy chưa vào được sau bootstrap (giả) -> lỗi nói giữ phiên SSH" test "$?" = 1 -a -n "$(grep 'GIỮ các phiên SSH' "$PV/o3.txt")"
check "provision máy trắng: bootstrap bằng root@ip, mật khẩu mới qua stdin" test -n "$(grep '^ssh root@10.0.0.7 bash .*bootstrap.sh --password-stdin' "$PV/log")" -a "$(cat "$PV/root-stdin")" = matkhaumoi1
check "provision máy trắng: không dùng sudo" lacks "$PV/log" "sudo -S"
PV_DOWN="deploy@10.0.0.7" PV_PWSTATE=L pv 'matkhaumoi1\nkhac12345678\n' 10.0.0.7 > "$PV/o4.txt" 2>&1
check "provision máy trắng: hai lần gõ khác nhau -> dừng trước khi đụng VPS" test "$?" = 1 -a -z "$(grep -E '^scp|bootstrap.sh' "$PV/log")"
pv 'pw\n' fakehost --root-host fakeroot --to bootstrap > "$PV/o5.txt" 2>&1
check "provision --root-host: bootstrap qua root" test "$?" = 0 -a -n "$(grep '^ssh fakeroot bash .*bootstrap.sh' "$PV/log")"
PV_BOOT_RC=3 pv 'pw\n' fakehost > "$PV/o6.txt" 2>&1
check "provision: bootstrap mã 3 (thiếu secret) -> vẫn chạy tiếp bước secrets" test "$?" = 0 -a -n "$(grep '^secrets install' "$PV/log")"
PV_BOOT_RC=3 pv 'pw\n' fakehost --to bootstrap > "$PV/o7.txt" 2>&1
check "provision --to bootstrap: mã 3, in lệnh --from secrets" test "$?" = 3 -a -n "$(grep -- '--from secrets' "$PV/o7.txt")" -a -z "$(grep '^secrets install' "$PV/log")"
PV_BOOT_RC=1 pv 'pw\n' fakehost > "$PV/o8.txt" 2>&1
check "provision: bootstrap lỗi -> thoát 1, in --from bootstrap" test "$?" = 1 -a -n "$(grep -- '--from bootstrap' "$PV/o8.txt")"
pv 'pw\n' fakehost --from ci-keys --to dns > "$PV/o9.txt" 2>&1
check "provision --from ci-keys --to dns: đúng 2 bước" test "$?" = 0 -a "$(calls)" = "ci-keys fakehost --install-only;duckdns 10.0.0.9;"
PV_FAIL="duckdns" pv 'pw\n' fakehost > "$PV/o10.txt" 2>&1
check "provision: dns lỗi -> dừng, in --from dns, chưa deploy" test "$?" = 1 -a -n "$(grep -- '--from dns' "$PV/o10.txt")" -a -z "$(grep '^deploy' "$PV/log")"
PV_CERT_FAIL=12 pv 'pw\n' fakehost --from certs --to certs > "$PV/o11.txt" 2>&1
check "provision certs: thử lại, restart caddy đúng một lần" test "$?" = 0 -a "$(grep -c 'systemctl restart caddy' "$PV/log")" = 1
PV_CERT_FAIL=999 pv 'pw\n' fakehost --from certs > "$PV/o12.txt" 2>&1
check "provision certs: hết lần thử -> lỗi, chưa deploy" test "$?" = 1 -a -z "$(grep '^deploy' "$PV/log")" -a -n "$(grep -- '--from certs' "$PV/o12.txt")"
pv 'pw\n' fakehost --restore "$PV/restore.db.gz" --from deploy --to restore > "$PV/o13.txt" 2>&1
check "provision --restore: restore prod sau deploy" test "$?" = 0 -a "$(calls)" = "deploy dev;deploy qa --ref v1.10.0;deploy prod v1.10.0;restore fakehost prod $PV/restore.db.gz;"
PV_FAIL="ci-keys:fakehost" PV_RC=4 pv '' fakehost --from github > "$PV/o14.txt" 2>&1
check "provision github thiếu quyền (mã 4): cảnh báo, vẫn thoát 0, không hỏi mật khẩu" test "$?" = 0 -a -n "$(grep 'github-manual.txt' "$PV/o14.txt")" -a -z "$(grep 'Mật khẩu' "$PV/o14.txt")"
pv 'pw\n' fakehost --dry-run > "$PV/o15.txt" 2>&1
check "provision --dry-run: thoát 0" test "$?" = 0
want="secrets check;scp;bootstrap fakehost;secrets install fakehost --dry-run;ci-keys fakehost --install-only --dry-run;duckdns 10.0.0.9 --dry-run;"
check "provision --dry-run: chỉ kiểm, không deploy / GitHub (được: $(calls))" test "$(calls)" = "$want" -a -n "$(grep 'bootstrap.sh --dry-run' "$PV/log")"
PV_NOTAG=1 pv 'pw\n' fakehost > "$PV/o19.txt" 2>&1
check "provision: chưa có tag release -> báo rõ, chưa đụng VPS" test "$?" = 1 -a -n "$(grep 'chưa có tag' "$PV/o19.txt")" -a -z "$(grep -E '^scp' "$PV/log")"
PV_DIRTY=" M x" pv '' fakehost > "$PV/o16.txt" 2>&1
check "provision preflight: working tree bẩn -> dừng" test "$?" = 1 -a -z "$(grep -E '^scp' "$PV/log")"
PV_BRANCH=task/x pv '' fakehost > "$PV/o17.txt" 2>&1
check "provision preflight: không ở main -> dừng" test "$?" = 1
PV_FAIL="secrets:check" pv '' fakehost > "$PV/o18.txt" 2>&1
check "provision preflight: check đỏ -> dừng" test "$?" = 1 -a -z "$(grep -E '^scp' "$PV/log")"
pv '' fakehost --from dns --to bootstrap > /dev/null 2>&1
check "provision: --from sau --to bị từ chối" test "$?" = 2
pv '' fakehost --from nope > /dev/null 2>&1
check "provision: tên bước sai bị từ chối" test "$?" = 2

# ---------------------------------------------------------------- 7b. deploy.sh --ref, smoke SMOKE_RESOLVE_IP
echo "== deploy.sh --ref (repo git tạm)"
DP="$W/deployref"
mkdir -p "$DP/repo/deploy/scripts/release" "$DP/repo/deploy/scripts/lib" "$DP/bin"
cp "$SCRIPTS/release/deploy.sh" "$DP/repo/deploy/scripts/release/"
cp "$SCRIPTS/lib/lib-sudo.sh" "$SCRIPTS/lib/env-url.sh" "$DP/repo/deploy/scripts/lib/"
# shellcheck disable=SC2016 # cố ý: chuỗi nguyên văn cho script giả
printf '#!/bin/sh\necho "smoke $*" >> "$DP/log"\n' > "$DP/repo/deploy/scripts/release/smoke.sh"
chmod +x "$DP/repo/deploy/scripts/release/smoke.sh"
# shellcheck disable=SC2016 # cố ý: chuỗi nguyên văn cho script giả
printf 'build-linux:\n\t@mkdir -p dist; echo "$(VERSION) $$(cat marker)" > dist/pokepoke-backend\n' > "$DP/repo/Makefile"
echo dist/ > "$DP/repo/.gitignore"
dg() { git -C "$DP/repo" -c user.name=t -c user.email=t@t -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
git init -q -b main "$DP/repo"
echo tagged > "$DP/repo/marker"
dg add -A
dg commit -qm one
dg tag v1.0.0
echo newer > "$DP/repo/marker"
dg commit -qam two
cat > "$DP/bin/ssh" <<'FAKE'
#!/usr/bin/env bash
while [ $# -gt 0 ]; do case "$1" in -o) shift 2 ;; -t) shift ;; *) break ;; esac; done
shift
echo "ssh $*" >> "$DP/log"
case "$*" in
  "test -x /opt/pokepoke/releases/"*) [ "${DP_HAS:-0}" = 1 ] ;;
  "sudo -S"*) read -r pw; echo "$pw" >> "$DP/pw" ;;
esac
FAKE
cat > "$DP/bin/scp" <<'FAKE'
#!/usr/bin/env bash
echo "scp $2 | $(cat "$1")" >> "$DP/log"
FAKE
chmod +x "$DP/bin"/*
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
dref() { : > "$DP/log"; DP="$DP" PATH="$DP/bin:$PATH" SSH=ssh SSH_HOST=h "$DP/repo/deploy/scripts/release/deploy.sh" "$@"; }
dref qa --ref v1.0.0 > "$DP/o1.txt" 2>&1
check "deploy --ref: thoát 0" test "$?" = 0
check "deploy --ref: build từ tag, tên bản = tag" contains "$DP/log" "scp h:/tmp/pokepoke-backend-v1.0.0 | v1.0.0 tagged"
check "deploy --ref: install + activate đúng tên" contains "$DP/log" "pokepoke-release activate qa v1.0.0"
check "deploy --ref: dọn worktree, repo sạch" test "$(dg worktree list | wc -l | tr -d ' ')" = 1 -a -z "$(dg status --porcelain)"
DP_HAS=1 dref qa --ref v1.0.0 > "$DP/o2.txt" 2>&1
check "deploy --ref: VPS đã có bản -> không build đè" test "$?" = 0 -a -z "$(grep '^scp' "$DP/log")" -a -n "$(grep 'activate qa v1.0.0' "$DP/log")"
dref qa --ref v9.9.9 > /dev/null 2>&1
check "deploy --ref: tag không có -> lỗi" test "$?" != 0 -a ! -s "$DP/log"
dref qa --ref main > /dev/null 2>&1
check "deploy --ref: chỉ nhận vX.Y.Z" test "$?" = 2
: > "$DP/pw"
exec 7< <(printf 'PLANTEDPW2\n')
POKEPOKE_SUDO_PW_FD=7 dref dev > "$DP/o3.txt" 2>&1
check "deploy với mật khẩu qua fd: sudo -S, không -t, không lộ" test "$?" = 0 -a "$(cat "$DP/pw")" = PLANTEDPW2 -a -z "$(grep PLANTEDPW2 "$DP/log" "$DP/o3.txt")"
exec 7<&-
check "deploy với mật khẩu qua fd: lệnh không còn sudo lồng" test -n "$(grep "^ssh sudo -S -k -p '' sh -c " "$DP/log")"
cat > "$DP/bin/curl" <<'FAKE'
#!/usr/bin/env bash
echo "curl $*" >> "$DP/curl.log"
echo 000
FAKE
chmod +x "$DP/bin/curl"
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
DP="$DP" PATH="$DP/bin:$PATH" SMOKE_TRIES=1 SMOKE_SYNC_TRIES=1 SMOKE_SLEEP=0 SMOKE_RESOLVE_IP=10.0.0.5 "$SCRIPTS/release/smoke.sh" https://qa.pokepoke-khang.duckdns.org > /dev/null 2>&1
check "smoke SMOKE_RESOLVE_IP: mọi curl có --resolve đúng tên miền" test -s "$DP/curl.log" -a -z "$(grep -v -- '--resolve qa.pokepoke-khang.duckdns.org:443:10.0.0.5' "$DP/curl.log")"

# ---------------------------------------------------------------- 7c. D22: tên miền khớp env-url.sh
echo "== D22: env-url.sh, Caddy, file env mẫu"
check "env-url: 3 env" test "$("$SCRIPTS/lib/env-url.sh" dev) $("$SCRIPTS/lib/env-url.sh" qa) $("$SCRIPTS/lib/env-url.sh" prod --host)" = \
  "https://dev.pokepoke-khang.duckdns.org https://qa.pokepoke-khang.duckdns.org pokepoke-khang.duckdns.org"
"$SCRIPTS/lib/env-url.sh" staging > /dev/null 2>&1
check "env-url: env sai -> mã 2" test "$?" = 2
for e in dev qa prod; do
  h=$("$SCRIPTS/lib/env-url.sh" "$e" --host)
  check "Caddy: khối $h đúng env $e" test "$(grep -A1 -xF "$h {" "$CONFIG/caddy/sites/pokepoke.caddy" | tail -n 1 | awk '{print $3}')" = "$e"
  check "mẫu $e.env: URL ảnh khớp env-url" grep -qxF "PUBLIC_IMAGE_BASE_URL=https://$h/images" "$CONFIG/env/$e.env.example"
done

# Mã của trang trả tiền /pay/<mã> (B35) không được vào log nào của Caddy.
SITE="$CONFIG/caddy/sites/pokepoke.caddy"
check "Caddy: log truy cập che mã /pay/ trong URI" grep -qF 'request>uri regexp (?i)/pay(/|%2f)[^?]* /pay/***' "$SITE"
check "Caddy: log truy cập che mã /pay/ trong Location" grep -qF 'resp_headers>Location regexp (?i)/pay(/|%2f)[^?]* /pay/***' "$SITE"
check "Caddy: log truy cập bỏ Referer" grep -qF 'request>headers>Referer delete' "$SITE"
check "Caddy: handle_errors (không ghi URI vào journald)" grep -qF 'handle_errors {' "$SITE"
if command -v caddy > /dev/null; then
  check "Caddy: cú pháp (caddy adapt)" caddy adapt --adapter caddyfile --config "$CONFIG/caddy/sites/pokepoke.caddy" > /dev/null 2>&1
fi

# ---------------------------------------------------------------- 8. D16: cấu hình CI
echo "== D16: authorized_keys.template + sudoers"
T="$CONFIG/ci/authorized_keys.template"
for e in dev qa prod; do
  check "template: khóa $e gắn đúng gate + restrict" grep -qxF "command=\"/usr/local/bin/pokepoke-ci-gate $e\",restrict __PUBKEY_$(echo $e | tr '[:lower:]' '[:upper:]')__" "$T"
done
check "template: đúng 3 khóa" test "$(grep -c '^command=' "$T")" = 3
check "sudoers: chỉ một dòng quyền, đúng script" test "$(grep -v '^#' "$CONFIG/ci/sudoers")" = "ci-deploy ALL=(root) NOPASSWD: /usr/local/bin/pokepoke-release"
if command -v visudo > /dev/null; then
  check "sudoers: visudo -c" visudo -cf "$CONFIG/ci/sudoers" > /dev/null
fi

# ---------------------------------------------------------------- 9. D16: gate
echo "== pokepoke-ci-gate"
GT="$W/gate"
mkdir -p "$GT/incoming"
cat > "$GT/release" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$GT_LOG"
if [ "$1" = install ]; then cp "$4" "$GT_LOG.payload"; fi
FAKE
cat > "$GT/logger" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$GT_LOG.syslog"
FAKE
chmod +x "$GT/release" "$GT/logger"
gate() { # gate <env> <lệnh client>
  SSH_ORIGINAL_COMMAND=$2 GT_LOG="$GT/log" POKEPOKE_CI_INCOMING="$GT/incoming" POKEPOKE_SUDO="$FB/sudo" \
    POKEPOKE_RELEASE_BIN="$GT/release" POKEPOKE_LOGGER="$GT/logger" POKEPOKE_MAX_BYTES=100 "$SCRIPTS/vps/pokepoke-ci-gate" "$1"
}
refused() { # refused <tên> <env> <lệnh>
  : > "$GT/log"
  : > "$GT/log.syslog"
  echo payload | gate "$2" "$3" > "$GT/out.txt" 2>&1
  local rc=$?
  check "gate từ chối $1 (mã 2, không gọi release, có log)" test "$rc" = 2 -a ! -s "$GT/log" -a -s "$GT/log.syslog"
}
: > "$GT/log"
gate dev status > /dev/null 2>&1
check "gate status -> release status <env của khóa>" test "$(cat "$GT/log")" = "status dev"
: > "$GT/log"
gate qa rollback > /dev/null 2>&1
check "gate rollback -> env qa" test "$(cat "$GT/log")" = "rollback qa"
: > "$GT/log"
gate prod "activate v1.2.3" > /dev/null 2>&1
check "gate activate -> env prod" test "$(cat "$GT/log")" = "activate prod v1.2.3"
: > "$GT/log"
printf 'BINARY' | gate dev "upload abc1234" > "$GT/out.txt" 2>&1
check "gate upload: install env dev + nội dung stdin" test "$(cat "$GT/log.payload")" = BINARY -a -n "$(grep -E "^install dev abc1234 $GT/incoming/upload\.[A-Za-z0-9]+$" "$GT/log")"
check "gate upload: dọn file incoming" test -z "$(ls -A "$GT/incoming")"
printf 'x' | gate prod "upload v1.0.0" > /dev/null 2>&1
check "gate upload: prod nhận vX.Y.Z" test "$?" = 0
refused "shell" dev ""
refused "lệnh lạ" dev "bash"
refused "scp" dev "scp -t /tmp"
refused "env trong lệnh (status prod)" dev "status prod"
refused "env trong lệnh (rollback prod)" dev "rollback prod"
refused "env trong lệnh (activate prod v1)" dev "activate prod v1.0.0"
refused "thừa tham số" dev "upload abc1234 extra"
refused "thiếu version" dev "activate"
refused "version .." dev "activate .."
refused "version có /" dev "activate ../../etc"
refused "version bắt đầu bằng -" dev "activate -rf"
refused "chấm phẩy" dev "status; id"
refused "pipe" dev "status | cat"
# shellcheck disable=SC2016 # cố ý: chuỗi nguyên văn kẻ tấn công gửi
refused "thay thế lệnh" dev 'activate $(id)'
# shellcheck disable=SC2016
refused "backtick" dev 'activate `id`'
refused "glob" dev 'activate *'
refused "xuống dòng" dev "status
id"
refused "dev upload tên release" dev "upload v1.0.0"
refused "prod upload tên sha" prod "upload abc1234"
refused "env lạ trong authorized_keys" staging "status"
: > "$GT/log"
printf '%0101d' 0 | gate dev "upload abc1234" > /dev/null 2>&1
check "gate upload: quá giới hạn -> từ chối, không install" test "$?" = 2 -a ! -s "$GT/log"
gate dev "upload abc1234" < /dev/null > /dev/null 2>&1
check "gate upload: stdin rỗng -> từ chối" test "$?" = 2 -a ! -s "$GT/log"
check "gate: không để lại file tạm" test -z "$(ls -A "$GT/incoming")"

# ---------------------------------------------------------------- 10. D16: pokepoke-release + ci-deploy
if [ "$(id -u)" = 0 ]; then
  echo "== BỎ QUA pokepoke-release / ci-deploy: đang chạy bằng root (override chỉ có tác dụng khi không phải root)"
else
echo "== pokepoke-release (root tạm)"
RL="$W/rel"
RR="$RL/root"
mkelf() { # mkelf <file> <nhãn>: đầu file ELF x86-64 + nhãn
  printf '\177ELF\002\001\001\000\000\000\000\000\000\000\000\000\002\000\076\000%s' "$2" > "$1"
}
rl_setup() {
  rm -rf "$RL"
  mkdir -p "$RR/opt/pokepoke/releases" "$RR/opt/pokepoke/dev" "$RR/opt/pokepoke/qa" "$RR/opt/pokepoke/prod" "$RR/home/ci-deploy/incoming" "$RR/tmp"
  : > "$RL/systemctl.txt"
}
rel() { SUDO_USER=${AS:-} POKEPOKE_TEST_ROOT="$RR" POKEPOKE_SYSTEMCTL="$FB/systemctl" FAKE_SYSTEMCTL_LOG="$RL/systemctl.txt" "$SCRIPTS/vps/pokepoke-release" "$@"; }
inc() { mkelf "$RR/home/ci-deploy/incoming/upload.$1" "$2"; echo "$RR/home/ci-deploy/incoming/upload.$1"; }
cur() { readlink "$RR/opt/pokepoke/$1/current"; }
prv() { readlink "$RR/opt/pokepoke/$1/previous"; }
rl_setup
f=$(inc a1 one)
AS=ci-deploy rel install dev aaaaaaa "$f" > "$RL/o1.txt" 2>&1
check "release install: thành công" test "$?" = 0 -a -x "$RR/opt/pokepoke/releases/aaaaaaa/pokepoke-backend"
check "release install: quyền 755 cho thư mục + file, xóa file nguồn" test "$(mode_of "$RR/opt/pokepoke/releases/aaaaaaa")" = 755 -a "$(mode_of "$RR/opt/pokepoke/releases/aaaaaaa/pokepoke-backend")" = 755 -a ! -e "$f"
rel activate dev aaaaaaa > /dev/null 2>&1
check "release activate: current, restart đúng env" test "$(cur dev)" = ../releases/aaaaaaa -a "$(grep '^restart' "$RL/systemctl.txt")" = "restart pokepoke-backend@dev"
rel rollback dev > /dev/null 2>&1
check "release rollback khi chưa có previous: lỗi" test "$?" != 0
rel install dev bbbbbbb "$(inc a2 two)" > /dev/null 2>&1
rel activate dev bbbbbbb > /dev/null 2>&1
check "release activate lần 2: previous = bản cũ" test "$(cur dev)" = ../releases/bbbbbbb -a "$(prv dev)" = ../releases/aaaaaaa
rel activate dev bbbbbbb > /dev/null 2>&1
check "release activate lại cùng bản: previous giữ nguyên" test "$(prv dev)" = ../releases/aaaaaaa
rel rollback dev > /dev/null 2>&1
check "release rollback: hoán đổi" test "$?" = 0 -a "$(cur dev)" = ../releases/aaaaaaa -a "$(prv dev)" = ../releases/bbbbbbb
rel status dev > "$RL/st.txt" 2>&1
check "release status: current / previous" test "$(grep -E '^(env|current|previous)=' "$RL/st.txt" | tr '\n' ' ')" = "env=dev current=aaaaaaa previous=bbbbbbb "
rel status qa > "$RL/st.txt" 2>&1
check "release status env trống: none" contains "$RL/st.txt" "current=none"

AS=ci-deploy rel install dev aaaaaaa "$(inc a3 one)" > "$RL/o2.txt" 2>&1
check "release install lại cùng nội dung: ok (chạy lại CI)" test "$?" = 0 -a -n "$(grep 'cùng nội dung' "$RL/o2.txt")"
AS=ci-deploy rel install dev aaaaaaa "$(inc a4 evil)" > "$RL/o3.txt" 2>&1
check "CI không ghi đè được release đã có" test "$?" != 0 -a -n "$(grep -a 'one' "$RR/opt/pokepoke/releases/aaaaaaa/pokepoke-backend")"
mkelf "$RR/tmp/pokepoke-backend-aaaaaaa" fromsudo
rel install dev aaaaaaa "$RR/tmp/pokepoke-backend-aaaaaaa" > /dev/null 2>&1
check "deploy tay (sudo) từ /tmp ghi đè được như trước" test "$?" = 0 -a -n "$(grep -a fromsudo "$RR/opt/pokepoke/releases/aaaaaaa/pokepoke-backend")"
mkelf "$RR/tmp/pokepoke-backend-ccccccc" x
AS=ci-deploy rel install dev ccccccc "$RR/tmp/pokepoke-backend-ccccccc" > /dev/null 2>&1
check "CI không dùng được đường /tmp" test "$?" != 0
mkelf "$RL/outside" x
rel install dev ccccccc "$RL/outside" > /dev/null 2>&1
check "file ngoài incoming bị từ chối" test "$?" != 0
rel install dev ccccccc "$RR/home/ci-deploy/incoming/../incoming/upload.a1" > /dev/null 2>&1
check "đường dẫn có .. bị từ chối" test "$?" != 0
ln -s "$RL/outside" "$RR/home/ci-deploy/incoming/upload.link"
rel install dev ccccccc "$RR/home/ci-deploy/incoming/upload.link" > /dev/null 2>&1
check "symlink trong incoming bị từ chối" test "$?" != 0
printf '#!/bin/sh\necho hi\n' > "$RR/home/ci-deploy/incoming/upload.sh1"
rel install dev ccccccc "$RR/home/ci-deploy/incoming/upload.sh1" > /dev/null 2>&1
check "file không phải ELF bị từ chối" test "$?" != 0
printf '\177ELF\002\001\001\000\000\000\000\000\000\000\000\000\002\000\267\000arm' > "$RR/home/ci-deploy/incoming/upload.arm"
rel install dev ccccccc "$RR/home/ci-deploy/incoming/upload.arm" > /dev/null 2>&1
check "ELF arm64 bị từ chối" test "$?" != 0
POKEPOKE_MAX_BYTES=10 rel install dev ccccccc "$(inc big x)" > /dev/null 2>&1
check "file quá lớn bị từ chối" test "$?" != 0
for bad in .. . -x a/b 'a b' ''; do
  rel install dev "$bad" "$(inc v x)" > /dev/null 2>&1
  check "version '$bad' bị từ chối" test "$?" != 0
done
rel activate dev nope123 > /dev/null 2>&1
check "activate bản không có: lỗi, current giữ nguyên" test "$?" != 0 -a "$(cur dev)" = ../releases/aaaaaaa
rel status staging > /dev/null 2>&1
check "env sai bị từ chối" test "$?" != 0
check "không để lại release ccccccc / file staged" test ! -e "$RR/opt/pokepoke/releases/ccccccc" -a -z "$(find "$RR/opt/pokepoke" -maxdepth 1 -name '.staged.*')"
env -u POKEPOKE_TEST_ROOT "$SCRIPTS/vps/pokepoke-release" status dev > /dev/null 2>&1
check "không root, không test root: từ chối" test "$?" != 0

rl_setup
for i in 1 2 3 4 5 6 7 8; do
  rel install dev "000000$i" "$(inc p$i $i)" > /dev/null 2>&1
  touch -t "20200101000$i" "$RR/opt/pokepoke/releases/000000$i"
  [ "$i" != 1 ] || rel activate qa 0000001 > /dev/null 2>&1
done
rel activate dev 0000008 > /dev/null 2>&1
left=$(find "$RR/opt/pokepoke/releases" -mindepth 1 -maxdepth 1 | sed 's|.*/||' | sort | tr '\n' ' ')
check "prune: giữ 5 bản mới + bản env khác đang dùng (được: $left)" test "$left" = "0000001 0000004 0000005 0000006 0000007 0000008 "

echo "== ci-deploy.sh đầu-cuối (ssh giả -> gate -> sudo giả -> pokepoke-release)"
CD="$W/cideploy"
mkdir -p "$CD"
# ssh giả: env = tên file khóa (như authorized_keys gắn khóa với env); lệnh cuối là SSH_ORIGINAL_COMMAND
cat > "$CD/ssh" <<'FAKE'
#!/usr/bin/env bash
key=""
while [ $# -gt 0 ]; do
  case "$1" in
    -i) key=$2; shift 2 ;;
    -o) shift 2 ;;
    *) break ;;
  esac
done
shift # ci-deploy@host
SSH_ORIGINAL_COMMAND="$*" exec "$GATE" "${key##*_}"
FAKE
cat > "$CD/smoke" <<'FAKE'
#!/usr/bin/env bash
echo "smoke $*" >> "$CD/smoke.log"
n=$(wc -l < "$CD/smoke.log" | tr -d ' ')
case " ${FAIL_ON:-} " in *" $n "*) exit 1 ;; esac
FAKE
chmod +x "$CD/ssh" "$CD/smoke"
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
cirun() { # cirun <env> <args...>
  : > "$CD/smoke.log"
  CD="$CD" SSH="$CD/ssh" SMOKE_SH="$CD/smoke" GATE="$SCRIPTS/vps/pokepoke-ci-gate" SSH_HOST=h SSH_KEY_FILE="$CD/key_$1" SSH_KNOWN_HOSTS_FILE=/dev/null \
    POKEPOKE_CI_INCOMING="$RR/home/ci-deploy/incoming" POKEPOKE_SUDO="$FB/sudo" POKEPOKE_RELEASE_BIN="$SCRIPTS/vps/pokepoke-release" \
    POKEPOKE_LOGGER=true POKEPOKE_TEST_ROOT="$RR" POKEPOKE_SYSTEMCTL="$FB/systemctl" FAKE_SYSTEMCTL_LOG="$RL/systemctl.txt" SUDO_USER=ci-deploy \
    "$SCRIPTS/ci/ci-deploy.sh" "$@"
}
rl_setup
mkelf "$CD/bin1" one
mkelf "$CD/bin2" two
cirun dev deploy 1111111 "$CD/bin1" > "$CD/o1.txt" 2>&1
check "ci-deploy lần đầu: thành công" test "$?" = 0 -a "$(cur dev)" = ../releases/1111111
cirun dev deploy 2222222 "$CD/bin2" > "$CD/o2.txt" 2>&1
check "ci-deploy lần 2: current mới, smoke URL dev" test "$?" = 0 -a "$(cur dev)" = ../releases/2222222 -a "$(cat "$CD/smoke.log")" = "smoke https://dev.pokepoke-khang.duckdns.org"
mkelf "$CD/bin3" three
FAIL_ON=1 cirun dev deploy 3333333 "$CD/bin3" > "$CD/o3.txt" 2>&1
check "smoke đỏ: mã lỗi + rollback về bản trước + smoke lại" test "$?" = 1 -a "$(cur dev)" = ../releases/2222222 -a "$(wc -l < "$CD/smoke.log" | tr -d ' ')" = 2
FAIL_ON="1 2" cirun dev activate 3333333 > "$CD/o4.txt" 2>&1
check "smoke đỏ cả sau rollback: lỗi + báo rõ" test "$?" = 1 -a -n "$(grep 'vẫn đỏ sau rollback' "$CD/o4.txt")"
before=$(cur dev)
SIMULATE_SMOKE_FAILURE=true cirun dev activate "${before##*/}" > "$CD/o5.txt" 2>&1
check "giả lập smoke đỏ (dev): đỏ, rollback sang bản previous" test "$?" = 1 -a "$(cur dev)" != "$before" -a "$(prv dev)" = "$before"
SIMULATE_SMOKE_FAILURE=true cirun prod activate 1111111 > "$CD/o6.txt" 2>&1
check "giả lập smoke đỏ bị từ chối ngoài dev" test "$?" = 2
before=$(cur dev)
cirun dev activate 9999999 > "$CD/o7.txt" 2>&1
check "activate bản không có: đỏ, không rollback, current giữ" test "$?" = 1 -a "$(cur dev)" = "$before" -a ! -s "$CD/smoke.log"
cirun dev rollback > "$CD/o8.txt" 2>&1
check "ci-deploy rollback: hoán đổi + smoke" test "$?" = 0 -a "$(cur dev)" != "$before" -a -s "$CD/smoke.log"
check "ci-deploy: env khóa dev không đụng qa / prod" test ! -e "$RR/opt/pokepoke/qa/current" -a ! -e "$RR/opt/pokepoke/prod/current"
fi

# ---------------------------------------------------------------- 11. D16: release-plan
echo "== release-plan.sh (git tạm)"
RP="$W/plan"
g() { git -C "$RP" -c user.name=t -c user.email=t@t -c commit.gpgsign=false -c tag.gpgsign=false "$@"; }
# rp_case <VERSION ở nhánh PR | -> <sửa file khác 0|1> <tag...>: dựng repo có nhánh release, merge nhánh PR (commit merge)
rp_case() {
  local newv=$1 other=$2 t
  shift 2
  rm -rf "$RP"
  mkdir -p "$RP"
  git init -q -b release "$RP"
  echo 0.0.0 > "$RP/VERSION"
  echo a > "$RP/code"
  g add -A
  g commit -qm base
  for t in "$@"; do g tag "$t"; done
  g switch -qc pr
  [ "$newv" = - ] || printf '%s\n' "$newv" > "$RP/VERSION"
  [ "$other" = 0 ] || echo b > "$RP/code"
  g add -A
  g commit -qm change
  g switch -q release
  g merge -q --no-ff pr -m merge
}
rp() { (cd "$RP" && GITHUB_OUTPUT="$W/plan.out" GITHUB_STEP_SUMMARY="$W/plan.sum" "$SCRIPTS/ci/release-plan.sh" "$@"); }
# plan <tên> <bump|code|red> <VERSION|-> <other> <tag...>
plan() {
  local name=$1 want=$2 rc d
  shift 2
  rp_case "$@"
  : > "$W/plan.out"
  : > "$W/plan.sum"
  rp check > "$W/plan.check" 2>&1
  rc=$?
  : > "$W/plan.out"
  rp detect > "$W/plan.detect" 2>&1
  d=$?
  case "$want" in
    bump) check "plan $name: bump" test "$rc" = 0 -a -n "$(grep 'PR bump: merge sẽ release' "$W/plan.check")" -a "$d" = 0 -a -n "$(grep -x 'release=true' "$W/plan.out")" -a -n "$(grep -x "version=v$1" "$W/plan.out")" ;;
    code) check "plan $name: code, không deploy" test "$rc" = 0 -a -n "$(grep 'PR code: merge không deploy' "$W/plan.check")" -a "$d" = 0 -a -n "$(grep -x 'release=false' "$W/plan.out")" ;;
    red) check "plan $name: check đỏ, không deploy" test "$rc" = 1 -a "$d" = 0 -a -n "$(grep -x 'release=false' "$W/plan.out")" ;;
  esac
}
plan "release đầu tiên chưa có tag (1.0.0)" bump 1.0.0 0
plan "chỉ bump" bump 1.1.0 0 v1.0.0
plan "so số không so chuỗi (1.10.0 > 1.9.0)" bump 1.10.0 0 v1.9.0
plan "so với tag LỚN NHẤT" red 1.5.0 0 v1.4.0 v2.0.0
plan "tag không đúng dạng bị bỏ qua" bump 1.0.0 0 v9 vnext v2.0.0-rc1
plan "chỉ code" code - 1 v1.0.0
plan "trộn VERSION + code" red 1.1.0 1 v1.0.0
plan "bằng tag mới nhất" red 1.0.0 0 v1.0.0
plan "thấp hơn" red 0.9.0 0 v1.0.0
for bad in v1.0.0 1.0 1.0.0-rc1 01.0.0 "1.0.0 " abc; do
  plan "VERSION sai định dạng '$bad'" red "$bad" 0
done
rp_case 1.0.0 0
g tag v1.0.0 HEAD
: > "$W/plan.out"
rp detect > /dev/null 2>&1
check "detect chạy lại sau khi tag đã trỏ vào chính commit: vẫn release" grep -qx 'release=true' "$W/plan.out"
rp_case 1.0.0 0
: > "$W/plan.out"
BRANCH_CREATED=true rp detect > /dev/null 2>&1
check "detect lúc tạo nhánh: không release" grep -qx 'release=false' "$W/plan.out"
echo 1.1.0 > "$RP/VERSION"
g commit -qam "push thẳng"
: > "$W/plan.out"
rp detect > /dev/null 2>&1
check "detect commit không phải merge (squash / push thẳng): không release" grep -qx 'release=false' "$W/plan.out"
rp_case 1.0.0 0
rp guard-main > "$W/plan.guard" 2>&1
check "guard-main: sửa VERSION -> đỏ" test "$?" = 1
rp_case - 1
rp guard-main > "$W/plan.guard" 2>&1
check "guard-main: không sửa VERSION -> xanh" test "$?" = 0
for v in 0.0.0:0 1.0.0:1; do
  rm -rf "$RP"
  git init -q -b release "$RP"
  echo a > "$RP/code"
  g add -A
  g commit -qm base
  g switch -qc pr
  echo "${v%:*}" > "$RP/VERSION"
  g add -A
  g commit -qm add
  g switch -q release
  g merge -q --no-ff pr -m merge
  rp guard-main > "$W/plan.guard" 2>&1
  check "guard-main: tạo VERSION ${v%:*} -> mã ${v#*:}" test "$?" = "${v#*:}"
done
check "VERSION ở repo đúng định dạng" grep -qxE '[0-9]+\.[0-9]+\.[0-9]+' "$REPO/VERSION"

# ---------------------------------------------------------------- 12. D16: ci-keys.sh
echo "== ci-keys.sh (ssh / scp / gh / ssh-keyscan giả)"
CK="$W/cikeys"
mkdir -p "$CK/vps" "$CK/bin"
ssh-keygen -q -t ed25519 -N '' -f "$CK/hostkey"
ssh-keygen -q -t ed25519 -N '' -f "$CK/otherkey"
printf '10.0.0.1 %s\n' "$(cut -d' ' -f1,2 "$CK/hostkey.pub")" > "$CK/known_hosts"
printf 'GITHUB_TOKEN=ghp_TOKENSECRET\n' > "$CK/env"
cat > "$CK/bin/ssh" <<'FAKE'
#!/usr/bin/env bash
if [ "$1" = -G ]; then echo "hostname 10.0.0.1"; exit 0; fi
while [ $# -gt 0 ]; do case "$1" in -o) shift 2 ;; -t) shift ;; *) break ;; esac; done
shift
echo "$*" >> "$CK/ssh.log"
case "$*" in
  "id ci-deploy"*) [ "${NO_USER:-0}" = 0 ] ;;
  "cat "*) cat "$CK/vps/authorized_keys" 2> /dev/null ;;
  "sudo sh -c"* | "sudo -S"*) cp "$CK/vps/uploaded" "$CK/vps/authorized_keys" ;;
esac
FAKE
cat > "$CK/bin/scp" <<'FAKE'
#!/usr/bin/env bash
cp "$2" "$CK/vps/uploaded"
FAKE
cat > "$CK/bin/keyscan" <<'FAKE'
#!/usr/bin/env bash
echo "# 10.0.0.1:22 SSH-2.0"
printf '10.0.0.1 %s\n' "$(cut -d' ' -f1,2 "$SCAN_KEY")"
FAKE
cat > "$CK/bin/gh" <<'FAKE'
#!/usr/bin/env bash
echo "$* token=${GH_TOKEN:+set}" >> "$CK/gh.log"
case "$1" in
  secret) cat > /dev/null; [ "${GH_DENY:-0}" = 0 ] ;;
  variable) [ "${GH_DENY:-0}" = 0 ] ;;
esac
FAKE
chmod +x "$CK/bin"/*
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
cikeys() {
  CK="$CK" SSH="$CK/bin/ssh" SCP="$CK/bin/scp" GH="$CK/bin/gh" SSH_KEYSCAN="$CK/bin/keyscan" SCAN_KEY="${SCAN_KEY:-$CK/hostkey.pub}" \
    CI_KEYS_DIR="$CK/keys" CRED_ENV="$CK/env" KNOWN_HOSTS="$CK/known_hosts" "$SCRIPTS/ci/ci-keys.sh" "$@"
}
: > "$CK/ssh.log"
: > "$CK/gh.log"
cikeys fakehost --dry-run --github > "$CK/o0.txt" 2>&1
check "ci-keys --dry-run: thoát 0, không sinh khóa, không ssh / gh" test "$?" = 0 -a ! -e "$CK/keys" -a ! -s "$CK/ssh.log" -a ! -s "$CK/gh.log"
NO_USER=1 cikeys fakehost > "$CK/o1.txt" 2>&1
check "ci-keys: VPS chưa bootstrap -> lỗi rõ" test "$?" != 0 -a -n "$(grep 'chạy bootstrap trước' "$CK/o1.txt")"
cikeys fakehost > "$CK/o2.txt" 2>&1
check "ci-keys: thành công, cài authorized_keys" test "$?" = 0 -a -f "$CK/vps/authorized_keys"
check "ci-keys: thư mục 700, khóa 600" test "$(mode_of "$CK/keys")" = 700 -a "$(mode_of "$CK/keys/ci_dev")" = 600 -a "$(mode_of "$CK/keys/ci_prod.pub")" = 600
for e in dev qa prod; do
  check "ci-keys: khóa $e gắn gate $e" grep -qxF "command=\"/usr/local/bin/pokepoke-ci-gate $e\",restrict $(cat "$CK/keys/ci_$e.pub")" "$CK/vps/authorized_keys"
done
no_private() { ! grep -qF -e 'PRIVATE KEY' -e "$(sed -n 2p "$CK/keys/ci_prod")" "$@"; }
check "ci-keys: không in khóa riêng" no_private "$CK/o2.txt"
first=$(cat "$CK/keys/ci_dev.pub")
: > "$CK/ssh.log"
cikeys fakehost > "$CK/o3.txt" 2>&1
check "ci-keys chạy lại: giữ khóa, không sudo" test "$first" = "$(cat "$CK/keys/ci_dev.pub")" -a -z "$(grep sudo "$CK/ssh.log")"
cikeys fakehost --rotate > "$CK/o4.txt" 2>&1
check "ci-keys --rotate: khóa mới, cài lại, nhắc --github" test "$first" != "$(cat "$CK/keys/ci_dev.pub")" -a -n "$(grep -- '--github' "$CK/o4.txt")" -a -n "$(grep -F "$(cat "$CK/keys/ci_dev.pub")" "$CK/vps/authorized_keys")"
: > "$CK/gh.log"
cikeys fakehost --github > "$CK/o5.txt" 2>&1
check "ci-keys --github: thành công" test "$?" = 0
check "ci-keys --github: 6 secret environment + 1 biến" test "$(grep -c '^secret set' "$CK/gh.log")" = 6 -a "$(grep -c '^variable set SSH_HOST .*--body 10.0.0.1' "$CK/gh.log")" = 1
check "ci-keys --github: dùng token từ file, không in token" test -z "$(grep -v 'token=set' "$CK/gh.log")" -a -z "$(grep TOKENSECRET "$CK/o5.txt" "$CK/gh.log")"
check "ci-keys --github: không in khóa riêng" no_private "$CK/o5.txt" "$CK/gh.log"
: > "$CK/gh.log"
GH_DENY=1 cikeys fakehost --github > "$CK/o6.txt" 2>&1
check "ci-keys thiếu quyền: lỗi, có file hướng dẫn, chưa đặt SSH_HOST" test "$?" != 0 -a -f "$CK/keys/github-manual.txt" -a -z "$(grep '^variable' "$CK/gh.log")"
check "ci-keys hướng dẫn: không chứa khóa" no_private "$CK/keys/github-manual.txt" "$CK/o6.txt"
SCAN_KEY="$CK/otherkey.pub" cikeys fakehost --github > "$CK/o7.txt" 2>&1
check "ci-keys: khóa host khác known_hosts -> dừng" test "$?" != 0 -a -n "$(grep 'KHÁC' "$CK/o7.txt")"

: > "$CK/gh.log"
cikeys fakehost --github-host > "$CK/o8.txt" 2>&1
check "ci-keys --github-host: 3 SSH_KNOWN_HOSTS + SSH_HOST, không đụng CI_SSH_KEY" test "$?" = 0 -a "$(grep -c '^secret set SSH_KNOWN_HOSTS' "$CK/gh.log")" = 3 -a "$(grep -c '^variable set SSH_HOST' "$CK/gh.log")" = 1 -a -z "$(grep CI_SSH_KEY "$CK/gh.log")"
# shellcheck disable=SC2016 # cố ý: chuỗi nguyên văn cho script giả
printf '#!/bin/sh\necho "open $*" >> "$CK/open.log"\n' > "$CK/bin/open"
chmod +x "$CK/bin/open"
: > "$CK/open.log"
GH_DENY=1 OPEN="$CK/bin/open" cikeys fakehost --github-host > "$CK/o9.txt" 2>&1
check "ci-keys --github-host bị 403: mã 4, mở file làm tay không có khóa" test "$?" = 4 -a -n "$(grep github-manual.txt "$CK/open.log")" -a -z "$(grep CI_SSH_KEY "$CK/keys/github-manual.txt")"
: > "$CK/ssh.log"
mv "$CK/keys/ci_qa" "$CK/ci_qa.bak"
cikeys fakehost --install-only > "$CK/o10.txt" 2>&1
check "ci-keys --install-only thiếu khóa: lỗi, không sinh, không ssh" test "$?" != 0 -a ! -e "$CK/keys/ci_qa" -a ! -s "$CK/ssh.log"
mv "$CK/ci_qa.bak" "$CK/keys/ci_qa"
rm "$CK/vps/authorized_keys"
exec 7< <(printf 'PLANTEDPW3\n')
POKEPOKE_SUDO_PW_FD=7 cikeys fakehost --install-only > "$CK/o11.txt" 2>&1
check "ci-keys --install-only với mật khẩu qua fd: cài bằng sudo -S" test "$?" = 0 -a -f "$CK/vps/authorized_keys" -a -n "$(grep '^sudo -S' "$CK/ssh.log")" -a -z "$(grep PLANTEDPW3 "$CK/o11.txt" "$CK/ssh.log")"
exec 7<&-

# ---------------------------------------------------------------- 13. D16: github-setup.sh
echo "== github-setup.sh (gh giả)"
GS="$W/ghsetup"
mkdir -p "$GS"
cat > "$GS/gh" <<'FAKE'
#!/usr/bin/env bash
echo "$*" >> "$GS/gh.log"
case "$*" in
  *"--method"*) cat >> "$GS/bodies"; echo >> "$GS/bodies"; [ "${GH_DENY:-0}" = 0 ] ;;
  *git/ref/heads/release*) exit 1 ;;
  *git/ref/heads/main*) echo abc123 ;;
  *users/*) echo 42 ;;
  *) : ;;
esac
FAKE
chmod +x "$GS/gh"
# shellcheck disable=SC2097,SC2098 # biến cùng tên được truyền lại cho script giả
ghs() { GS="$GS" GH="$GS/gh" CRED_ENV="$CK/env" "$SCRIPTS/ci/github-setup.sh" "$@"; }
: > "$GS/gh.log"
ghs --dry-run > "$GS/o0.txt" 2>&1
check "github-setup --dry-run: thoát 0, không ghi" test "$?" = 0 -a -z "$(grep -- '--method' "$GS/gh.log")"
: > "$GS/gh.log"
: > "$GS/bodies"
ghs > "$GS/o1.txt" 2>&1
check "github-setup: thành công" test "$?" = 0
check "github-setup: tạo nhánh release từ main" grep -qF '{"ref":"refs/heads/release","sha":"abc123"}' "$GS/bodies"
check "github-setup: prod cần user duyệt" grep -qF '"reviewers":[{"type":"User","id":42}]' "$GS/bodies"
check "github-setup: release chỉ merge commit" grep -qF '"allowed_merge_methods":["merge"]' "$GS/bodies"
check "github-setup: main cũng bắt buộc PR, cấm force push" test "$(grep '"name":"pokepoke-main"' "$GS/bodies" | grep '"type":"pull_request"' | grep -c '"type":"non_fast_forward"')" = 1
check "github-setup: tắt squash / rebase" grep -qF '"allow_squash_merge":false,"allow_rebase_merge":false' "$GS/bodies"
check "github-setup: release cần check release-plan" grep -qF '"context":"release-plan"' "$GS/bodies"
json_ok() {
  command -v python3 > /dev/null || return 0
  python3 -I -c 'import json,sys
for line in open(sys.argv[1]):
    if line.strip(): json.loads(line)' "$GS/bodies"
}
check "github-setup: mọi body là JSON hợp lệ" json_ok
GH_DENY=1 ghs > "$GS/o2.txt" 2>&1
check "github-setup thiếu quyền: mã 1 + hướng dẫn làm tay" test "$?" = 1 -a -n "$(grep 'Làm tay' "$GS/o2.txt")"
check "github-setup: không in token" test -z "$(grep TOKENSECRET "$GS/o1.txt" "$GS/o2.txt")"

echo
echo "kết quả: $PASS ok, $FAIL lỗi"
[ "$FAIL" -eq 0 ]
