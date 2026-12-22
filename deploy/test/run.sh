#!/usr/bin/env bash
# Kiểm local cho mọi script trong deploy/ (không cần VPS, không cần mạng): `make deploy-check`.
#   - shellcheck + bash -n cho mọi *.sh
#   - plutil -lint cho plist launchd (bỏ qua nếu không có plutil, vd. Linux)
#   - bootstrap.sh --dry-run trên thư mục tạm (BOOTSTRAP_ROOT): không ghi gì, nhận ra file đã đúng
#   - restore.sh, pull-backup.sh, provision.sh, copy-secrets.sh, jwt-key.sh với ssh / scp / sudo / systemctl GIẢ và SQLite tạm
# Cần: bash, shellcheck, sqlite3, gzip, tar, openssl.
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

pass() { PASS=$((PASS + 1)); echo "  ok   $1"; }
fail() { FAIL=$((FAIL + 1)); echo "  FAIL $1"; }
check() { # check <tên> <lệnh test...>
  local name=$1
  shift
  if "$@"; then pass "$name"; else fail "$name"; fi
}
contains() { grep -qF -- "$2" "$1"; }
lacks() { ! grep -qF -- "$2" "$1"; }

for tool in shellcheck sqlite3 gzip tar openssl; do
  command -v "$tool" > /dev/null || { echo "thiếu công cụ: $tool" >&2; exit 2; }
done

# ---------------------------------------------------------------- 1. tĩnh
echo "== shellcheck + bash -n"
scripts=$(find "$DEPLOY" -name '*.sh' | sort)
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
  "$SCRIPTS/launchd-install.sh" --print > "$W/rendered.plist"
  check "plist đã thay đường dẫn, không còn __" lacks "$W/rendered.plist" "__"
  check "plist đã render hợp lệ" plutil -lint "$W/rendered.plist" > /dev/null
else
  echo "  skip plutil (không có; chỉ macOS)"
fi

check "plist trỏ tới pull-backup.sh có thật" grep -qF "<string>$SCRIPTS/pull-backup.sh</string>" <("$SCRIPTS/launchd-install.sh" --print)

# ---------------------------------------------------------------- đường dẫn được nhắc tới
echo "== đường dẫn deploy/... và docs/...md được nhắc trong script / config / Makefile / CI / CLAUDE.md đều tồn tại"
# 3 file được chép nguyên lên VPS (bootstrap so từng byte) giữ comment cũ, nên bỏ qua.
# (/home/deploy/... là home của user deploy trên VPS, không phải đường dẫn trong repo)
refs=$(cd "$REPO" && grep -rh '' \
  --exclude='pokepoke-backend@.service' --exclude=pokepoke.caddy --exclude=backup-prod.sh \
  deploy/scripts deploy/config Makefile .github/workflows CLAUDE.md .env.example | sed 's|/home/deploy[^ ]*||g' |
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
cp "$SCRIPTS/bootstrap.sh" "$CONFIG/caddy/Caddyfile" "$CONFIG/systemd/pokepoke-backend@.service" "$SCRIPTS/backup-prod.sh" "$B/src/"
cp "$CONFIG/caddy/sites/pokepoke.caddy" "$B/src/pokepoke.caddy"

BOOTSTRAP_ROOT="$B/root" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out1.txt" 2>&1
rc=$?
check "máy trống: thoát mã 3 (thiếu secret)" test "$rc" = 3
check "máy trống: in change:" contains "$B/out1.txt" "change: unit systemd"
check "máy trống: in hướng dẫn thiếu secret" contains "$B/out1.txt" "THIẾU secret"
check "dry-run không ghi gì vào thư mục gốc giả" test -z "$(find "$B/root" -mindepth 1 | head -n 1)"
BOOTSTRAP_ROOT="$B/root" bash "$B/src/bootstrap.sh" > "$B/out2.txt" 2>&1
check "không --dry-run với BOOTSTRAP_ROOT bị từ chối (mã 2)" test "$?" = 2
if [ "$(id -u)" != 0 ]; then
  bash "$B/src/bootstrap.sh" --dry-run > "$B/out3.txt" 2>&1
  check "không root và không BOOTSTRAP_ROOT: mã 2, nói cần sudo" test "$?" = 2
  check "thông báo nhắc sudo" contains "$B/out3.txt" "sudo"
fi

mkdir -p "$B/root-repo"
BOOTSTRAP_ROOT="$B/root-repo" bash "$SCRIPTS/bootstrap.sh" --dry-run > "$B/out-repo.txt" 2>&1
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
cp "$SCRIPTS/backup-prod.sh" "$R/usr/local/bin/pokepoke-backup"
chmod 755 "$R/usr/local/bin/pokepoke-backup" "$R/etc/caddy/sites" "$R/var/log/caddy" "$R/opt/pokepoke/releases"
chmod 644 "$R/etc/caddy/Caddyfile" "$R/etc/caddy/sites/pokepoke.caddy" "$R/etc/systemd/system/pokepoke-backend@.service"
printf '0 3 * * * root /usr/local/bin/pokepoke-backup >> /var/log/pokepoke-backup.log 2>&1\n' > "$R/etc/cron.d/pokepoke-backup"
chmod 644 "$R/etc/cron.d/pokepoke-backup"
chmod 700 "$R/etc/pokepoke"
chmod 750 "$R/var/backups/pokepoke"
for e in dev qa prod; do
  mkdir -p "$R/opt/pokepoke/$e" "$R/var/lib/pokepoke/$e" "$R/srv/pokepoke/$e/images"
  chmod 755 "$R/opt/pokepoke/$e" "$R/srv/pokepoke/$e/images"
  chmod 700 "$R/var/lib/pokepoke/$e"
  printf 'ENV=%s\nJWT_SIGNING_KEYS=k1:TOPSECRET-%s\n' "$e" "$e" > "$R/etc/pokepoke/$e.env"
  : > "$R/etc/pokepoke/$e-fcm.json"
  chmod 600 "$R/etc/pokepoke/$e.env" "$R/etc/pokepoke/$e-fcm.json"
done
before=$(find "$R" | sort | xargs ls -ld 2> /dev/null | awk '{print $1, $NF}' | md5 2> /dev/null || find "$R" | sort | md5sum)
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out4.txt" 2>&1
check "máy đã đúng: thoát 0 (đủ secret)" test "$?" = 0
for item in "unit systemd" "Caddy site pokepoke" "Caddyfile gốc đã import" "script backup prod" "cron backup 03:00 UTC" \
  "secret /etc/pokepoke/prod.env (root:root 600)" "secret /etc/pokepoke/dev-fcm.json" "/var/backups/pokepoke (750 root:deploy)" \
  "/etc/pokepoke (700 root:root)" "/var/lib/pokepoke/qa (700" "dev.env có JWT_SIGNING_KEYS" "prod.env có JWT_SIGNING_KEYS"; do
  check "máy đã đúng: ok $item" contains "$B/out4.txt" "ok: $item"
done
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
  check "JWT thiếu ($bad): nêu env và cách thêm" contains "$B/out8.txt" "deploy/scripts/jwt-key.sh <host> qa "
done
printf "JWT_SIGNING_KEYS='k1:TOPSECRET-qa'\n" > "$R/etc/pokepoke/qa.env"
BOOTSTRAP_ROOT="$R" BOOTSTRAP_SRC="$B/src" bash "$B/src/bootstrap.sh" --dry-run > "$B/out9.txt" 2>&1
check "JWT có (trong nháy đơn): mã 0" test "$?" = 0
check "JWT có: không in khóa" lacks "$B/out9.txt" "TOPSECRET"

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
    RESTORE_SYSTEMCTL="$FB/systemctl" RESTORE_SLEEP=0 "$SCRIPTS/restore.sh" "$@"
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
check "restore dev: smoke đúng URL dev" contains "$FAKE_LOG" "smoke https://pokepoke-dev.duckdns.org"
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

mkdir -p "$RS/data/prod"
mkdb "$RS/data/prod/pokepoke.db" 3
echo nope | renv fakehost prod "$RS/prod-2026-12-18.db.gz" > "$RS/out-prod-no.txt" 2>&1
check "prod: không gõ đúng tên thì dừng, chưa đụng gì" test "$?" != 0 -a "$(users "$RS/data/prod/pokepoke.db")" = 3
echo prod | renv fakehost prod "$RS/prod-2026-12-18.db.gz" > "$RS/out-prod-yes.txt" 2>&1
check "prod: gõ 'prod' thì restore" test "$?" = 0 -a "$(users "$RS/data/prod/pokepoke.db")" = 5
check "prod: smoke URL prod" contains "$FAKE_LOG" "smoke https://pokepoke-prod.duckdns.org"
renv fakehost staging "$RS/prod-2026-12-18.db.gz" > /dev/null 2>&1
check "env sai bị từ chối" test "$?" = 2

# ---------------------------------------------------------------- backup-prod.sh
echo "== backup-prod.sh (SQLite tạm)"
BK="$W/backup"
mkdir -p "$BK/db" "$BK/out" "$BK/status"
sqlite3 "$BK/db/pokepoke.db" "CREATE TABLE t(x); INSERT INTO t VALUES (1);"
bk() { # bk <file trạng thái>
  BACKUP_DB="$BK/db/pokepoke.db" BACKUP_DIR="$BK/out" BACKUP_RUN_AS='' BACKUP_GROUP='' BACKUP_STATUS_FILE=$1 bash "$SCRIPTS/backup-prod.sh"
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
printf 'not a database' > "$BK/db/pokepoke.db"
bk "$st" > "$BK/o4.txt" 2>&1
check "backup lỗi: thất bại" test "$?" != 0
check "backup lỗi: không ghi trạng thái" test ! -e "$st"

# ---------------------------------------------------------------- 4. pull-backup.sh
echo "== pull-backup.sh (rsync giả)"
PB="$W/pull"
mkdir -p "$PB/remote"
mkdb "$PB/x.db" 3
gzip -c "$PB/x.db" > "$PB/remote/prod-2026-12-16.db.gz"
pull() { # pull <PULL_TODAY>
  PATH="$FB:$PATH" RSYNC="$FB/rsync" FAKE_REMOTE_DIR="$PB/remote" LOCAL_DIR="$PB/local" PULL_TODAY=$1 "$SCRIPTS/pull-backup.sh"
}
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

# ---------------------------------------------------------------- 5. provision.sh
echo "== provision.sh (ssh giả, chỉ ghi log)"
PV="$W/prov"
mkdir -p "$PV"
pv() { # pv <log> <args...>
  local log=$1
  shift
  : > "$log"
  PATH="$FB:$PATH" SSH="$FB/ssh" SCP="$FB/scp" DEPLOY_SH="$FB/deploy" SMOKE_SH="$FB/smoke" FAKE_LOG="$log" FAKE_SSH_LOG_ONLY=1 \
    "$SCRIPTS/provision.sh" "$@"
}
pv "$PV/l1" fakehost --skip-dns-check > "$PV/o1.txt" 2>&1
check "provision: thoát 0" test "$?" = 0
check "provision: scp bootstrap.sh" contains "$PV/l1" "scp deploy/scripts/bootstrap.sh"
scp_missing=""
for f in $(grep '^scp ' "$PV/l1" | tr ' ' '\n' | grep '^deploy/'); do [ -f "$REPO/$f" ] || scp_missing="$scp_missing $f"; done
check "provision: mọi file scp đều có thật${scp_missing:+:$scp_missing}" test -z "$scp_missing" -a "$(grep '^scp ' "$PV/l1" | tr ' ' '\n' | grep -c '^deploy/')" = 5
check "provision: bootstrap qua sudo" contains "$PV/l1" "sudo bash .pokepoke-bootstrap/bootstrap.sh"
check "provision: deploy dev rồi qa, prod" test "$(grep -c '^deploy ' "$PV/l1")" = 3
check "provision: deploy dùng SSH_HOST=fakehost" contains "$PV/l1" "SSH_HOST=fakehost"
check "provision: smoke đủ 3 env" test "$(grep -c '^smoke ' "$PV/l1")" = 3
pv "$PV/l2" fakehost --root-host fakeroot --skip-dns-check > "$PV/o2.txt" 2>&1
check "provision --root-host: bootstrap qua root, không sudo" contains "$PV/l2" "ssh fakeroot bash .pokepoke-bootstrap/bootstrap.sh"
check "provision --root-host: không có sudo" lacks "$PV/l2" "sudo"
FAKE_BOOT_RC=3 pv "$PV/l3" fakehost --skip-dns-check > "$PV/o3.txt" 2>&1
check "provision: bootstrap mã 3 -> thoát 3" test "$?" = 3
check "provision: mã 3 in lệnh chạy lại --from bootstrap" contains "$PV/o3.txt" "--from bootstrap"
check "provision: mã 3 chưa deploy" lacks "$PV/l3" "deploy dev"
FAKE_BOOT_RC=1 pv "$PV/l4" fakehost --skip-dns-check > "$PV/o4.txt" 2>&1
check "provision: bootstrap lỗi -> thoát 1, in bước chạy lại" test "$?" = 1 -a -n "$(grep -- '--from bootstrap' "$PV/o4.txt")"
pv "$PV/l5" fakehost --from deploy --skip-dns-check > "$PV/o5.txt" 2>&1
check "provision --from deploy: bỏ qua scp / bootstrap" test -z "$(grep -E 'scp|bootstrap.sh' "$PV/l5")"
pv "$PV/l6" fakehost --dry-run --skip-dns-check > "$PV/o6.txt" 2>&1
check "provision --dry-run: truyền --dry-run, không deploy / smoke" test "$?" = 0 -a -n "$(grep -- 'bootstrap.sh --dry-run' "$PV/l6")" -a -z "$(grep -E '^(deploy|smoke)' "$PV/l6")"
pv "$PV/l8" fakehost --from bootstrap --to bootstrap --skip-dns-check > "$PV/o8.txt" 2>&1
check "provision --from bootstrap --to bootstrap: chép lại file, chạy bootstrap, dừng trước deploy" test "$?" = 0 -a -n "$(grep '^scp' "$PV/l8")" -a -n "$(grep 'sudo bash' "$PV/l8")" -a -z "$(grep '^deploy' "$PV/l8")"
FAKE_SMOKE_FAIL=1 pv "$PV/l7" fakehost --from smoke --skip-dns-check > "$PV/o7.txt" 2>&1
check "provision: smoke đỏ -> thoát 1, in --from smoke" test "$?" = 1 -a -n "$(grep -- '--from smoke' "$PV/o7.txt")"

# ---------------------------------------------------------------- 6. copy-secrets.sh
echo "== copy-secrets.sh (ssh + sudo giả, hai 'máy' là hai thư mục)"
CS="$W/cs"
setup_cs() {
  rm -rf "$CS"
  mkdir -p "$CS/old/etc/pokepoke" "$CS/new/etc"
  chmod 700 "$CS/old/etc/pokepoke"
  for e in dev qa prod; do
    printf 'SECRET_%s=abc123\n' "$e" > "$CS/old/etc/pokepoke/$e.env"
    printf '{"key":"%s"}\n' "$e" > "$CS/old/etc/pokepoke/$e-fcm.json"
    chmod 600 "$CS/old/etc/pokepoke/$e.env" "$CS/old/etc/pokepoke/$e-fcm.json"
  done
}
csrun() { PATH="$FB:$PATH" SSH="$FB/ssh" FAKE_ROOT="$CS" COPY_SECRETS_ETC=etc "$SCRIPTS/copy-secrets.sh" "$@"; }
mode_of() { stat -c %a "$1" 2> /dev/null || stat -f %Lp "$1"; }

setup_cs
FAKE_SUDO_PW='' csrun old new > "$CS/o1.txt" 2>&1
check "copy-secrets (sudo không mật khẩu): thành công" test "$?" = 0
check "copy-secrets: đủ 6 file bên mới" test "$(find "$CS/new/etc/pokepoke" -type f | wc -l | tr -d ' ')" = 6
check "copy-secrets: nội dung giống" cmp -s "$CS/old/etc/pokepoke/prod.env" "$CS/new/etc/pokepoke/prod.env"
check "copy-secrets: quyền file 600 được giữ" test "$(mode_of "$CS/new/etc/pokepoke/dev-fcm.json")" = 600
check "copy-secrets: thư mục 700 được giữ" test "$(mode_of "$CS/new/etc/pokepoke")" = 700
check "copy-secrets: không in nội dung secret" lacks "$CS/o1.txt" "abc123"
check "copy-secrets: in tên + quyền" contains "$CS/o1.txt" "600"

csrun old new > "$CS/o2.txt" 2>&1
check "copy-secrets: VPS mới đã có file -> từ chối" test "$?" != 0
check "copy-secrets: nói cần --force" contains "$CS/o2.txt" "--force"

setup_cs
printf 'pw-old\npw-new\n' | FAKE_SUDO_PW=pw-old csrun old new > "$CS/o3.txt" 2>&1
check "copy-secrets: mật khẩu sai ở máy mới -> thất bại" test "$?" != 0
setup_cs
printf 'pw\npw\n' | FAKE_SUDO_PW=pw csrun old new > "$CS/o4.txt" 2>&1
check "copy-secrets (sudo cần mật khẩu qua stdin): thành công" test "$?" = 0
check "copy-secrets (mật khẩu): không lẫn mật khẩu vào dữ liệu" cmp -s "$CS/old/etc/pokepoke/qa.env" "$CS/new/etc/pokepoke/qa.env"
check "copy-secrets (mật khẩu): không in mật khẩu" lacks "$CS/o4.txt" "pw"

# ---------------------------------------------------------------- 7. jwt-key.sh
echo "== jwt-key.sh (ssh + sudo + systemctl giả)"
JK="$W/jwt"
JD="$JK/etc"
jk_setup() {
  rm -rf "$JK"
  mkdir -p "$JD"
  # không có newline cuối file: dòng khóa vẫn phải nằm riêng một dòng
  for e in dev qa prod; do printf 'ENV=%s\nDB_PATH=/x' "$e" > "$JD/$e.env"; chmod 600 "$JD/$e.env"; done
  : > "$JK/systemctl.txt"
}
jk() { PATH="$FB:$PATH" SSH="$FB/ssh" FAKE_ROOT='' FAKE_LOG='' FAKE_SYSTEMCTL_LOG="$JK/systemctl.txt" \
  JWT_KEY_DIR="$JD" JWT_SYSTEMCTL="$FB/systemctl" "$SCRIPTS/jwt-key.sh" fakehost "$@"; }
keys_of() { grep '^JWT_SIGNING_KEYS=' "$JD/$1.env" | cut -d= -f2-; }
first_secret() { keys_of "$1" | cut -d, -f1 | cut -d: -f2; }
no_key_printed() { local e s; for e in dev qa prod; do for s in $(keys_of "$e" | tr ',' '\n' | cut -d: -f2); do lacks "$1" "$s" || return 1; done; done; }
sum_all() { cat "$JD"/*.env | cksum; }

jk_setup
before=$(sum_all)
jk --dry-run > "$JK/o0.txt" 2>&1
check "jwt --dry-run: thoát 0, báo change" test "$?" = 0 -a -n "$(grep 'change: prod' "$JK/o0.txt")"
check "jwt --dry-run: không ghi" test "$before" = "$(sum_all)"
jk --check > "$JK/o1.txt" 2>&1
check "jwt --check khi chưa có khóa: lỗi" test "$?" != 0
jk > "$JK/o2.txt" 2>&1
check "jwt thêm khóa: thoát 0" test "$?" = 0
for e in dev qa prod; do
  check "jwt $e: đúng một dòng khóa đúng dạng" test "$(grep -cE '^JWT_SIGNING_KEYS=k[0-9]{14}:[A-Za-z0-9+/]{43}=$' "$JD/$e.env")" = 1
  check "jwt $e: dòng cũ còn nguyên" test "$(grep -c '^DB_PATH=/x$' "$JD/$e.env")" = 1
  check "jwt $e: quyền 600" test "$(mode_of "$JD/$e.env")" = 600
done
check "jwt: 3 env 3 khóa khác nhau" test "$(for e in dev qa prod; do first_secret $e; done | sort -u | wc -l | tr -d ' ')" = 3
check "jwt thêm khóa: không in khóa" no_key_printed "$JK/o2.txt"
check "jwt thêm khóa: không restart" lacks "$JK/systemctl.txt" "restart"
check "jwt: không để lại file tạm" test "$(find "$JD" -type f | wc -l | tr -d ' ')" = 3
before=$(sum_all)
jk > "$JK/o3.txt" 2>&1
check "jwt chạy lại: idempotent" test "$?" = 0 -a "$before" = "$(sum_all)"
jk --check > "$JK/o4.txt" 2>&1
check "jwt --check: OK" test "$?" = 0 -a -n "$(grep 'kiểm khóa JWT: OK' "$JK/o4.txt")"
check "jwt --check: không in khóa" no_key_printed "$JK/o4.txt"

old_dev=$(keys_of dev)
jk dev --rotate > "$JK/o5.txt" 2>&1
check "jwt --rotate: khóa mới đứng đầu, khóa cũ giữ sau" test "$?" = 0 -a "${old_dev}" = "$(keys_of dev | cut -d, -f2)"
check "jwt --rotate: kid khác nhau" test "$(keys_of dev | tr ',' '\n' | cut -d: -f1 | sort -u | wc -l | tr -d ' ')" = 2
check "jwt --rotate: restart đúng env" test "$(grep '^restart' "$JK/systemctl.txt")" = "restart pokepoke-backend@dev"
check "jwt --rotate: không in khóa" no_key_printed "$JK/o5.txt"
new_secret=$(first_secret dev)
jk dev --prune > "$JK/o6.txt" 2>&1
check "jwt --prune: chỉ còn khóa mới" test "$?" = 0 -a "$(keys_of dev | cut -d: -f2)" = "$new_secret"
jk dev --replace > "$JK/o7.txt" 2>&1
check "jwt --replace: một khóa mới khác" test "$?" = 0 -a "$(first_secret dev)" != "$new_secret" -a "$(keys_of dev | grep -c ,)" = 0
check "jwt --replace: không in khóa" no_key_printed "$JK/o7.txt"
FAKE_START_FAIL=1 jk dev --replace > "$JK/o8.txt" 2>&1
check "jwt: restart không lên -> lỗi" test "$?" != 0

grep '^JWT_SIGNING_KEYS=' "$JD/dev.env" >> "$JD/qa.env"
jk --check > "$JK/o9.txt" 2>&1
check "jwt --check: hai env trùng khóa -> lỗi" test "$?" != 0 -a -n "$(grep 'trùng' "$JK/o9.txt")"
jk_setup
printf '\nJWT_SIGNING_KEYS=broken-SECRETVALUE\n' >> "$JD/qa.env"
before=$(sum_all)
jk > "$JK/o10.txt" 2>&1
check "jwt: giá trị sai dạng -> lỗi, không đổi env nào" test "$?" != 0 -a "$before" = "$(sum_all)"
check "jwt: không in giá trị sai" lacks "$JK/o10.txt" "SECRETVALUE"
jk dev --rotate > "$JK/o11.txt" 2>&1
check "jwt --rotate khi chưa có khóa -> lỗi" test "$?" != 0
jk --rotate --prune > /dev/null 2>&1
check "jwt: hai chế độ cùng lúc bị từ chối" test "$?" = 2
jk --copy > /dev/null 2>&1
check "jwt --copy không nêu env bị từ chối" test "$?" = 2

jk_setup
jk > /dev/null 2>&1
cat > "$JK/pbcopy" <<'FAKE'
#!/usr/bin/env bash
cat >> "$CLIP_LOG"
echo "|" >> "$CLIP_LOG"
FAKE
chmod +x "$JK/pbcopy"
printf 'pw\n\n' | FAKE_SUDO_PW=pw CLIP_LOG="$JK/clip.txt" PBCOPY="$JK/pbcopy" jk prod --copy > "$JK/o12.txt" 2>&1
check "jwt --copy: thành công" test "$?" = 0
check "jwt --copy: clipboard nhận dòng khóa rồi bị xóa" test "$(cat "$JK/clip.txt")" = "$(grep '^JWT_SIGNING_KEYS=' "$JD/prod.env")|
|"
check "jwt --copy: không in khóa" no_key_printed "$JK/o12.txt"

echo
echo "kết quả: $PASS ok, $FAIL lỗi"
[ "$FAIL" -eq 0 ]
