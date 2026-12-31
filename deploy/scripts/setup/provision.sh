#!/usr/bin/env bash
# Một lệnh dựng / đồng bộ VPS từ Mac (docs/ops/deploy.md §9a.4, runbook §1–2).
#
#   deploy/scripts/setup/provision.sh <ip|alias> [--root-host H] [--restore <file.db.gz>] [--from <bước>] [--to <bước>]
#                               [--dry-run] [--full-upgrade] [--identity <key>]
#
#   <ip>        VPS theo địa chỉ IPv4: deploy@<ip> cho mọi bước; máy trắng thì bootstrap chạy bằng root@<ip>.
#               Khóa SSH: --identity, mặc định ~/.ssh/pokepoke_vps; khóa host mới được nhận (accept-new).
#   <alias>     alias SSH của user deploy (vd. pokepoke); máy trắng cần thêm --root-host <alias root>
#   --restore   sau khi deploy, restore DB prod từ file backup (phải gõ lại "prod")
#   --from/--to chạy từ bước / dừng sau bước. Các bước theo thứ tự:
#               preflight bootstrap secrets ci-keys dns certs deploy restore github
#   --dry-run   preflight + bootstrap --dry-run + so secret / khóa CI trên VPS; không đổi DNS, không deploy, không GitHub
#   --full-upgrade  truyền cho bootstrap.sh (apt full-upgrade; nên dùng với máy trắng)
#
# Việc tay duy nhất: gõ mật khẩu sudo của deploy một lần (máy trắng: đặt mật khẩu mới, gõ 2 lần); --restore hỏi thêm "prod".
# Chạy lại an toàn. Lỗi ở bước nào thì in lệnh chạy lại từ đúng bước đó.
# Biến (chỉ để test): SSH, SCP, GIT, CURL, DIG, SECRETS_SH, CI_KEYS_SH, DUCKDNS_SH, DEPLOY_SH, RESTORE_SH,
# POKEPOKE_SECRETS_DIR, PROVISION_CERT_TRIES, PROVISION_CERT_SLEEP.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../.." && pwd)
# shellcheck source=/dev/null
. "$HERE/../lib/lib-sudo.sh"
SCP=${SCP:-scp}
GIT=${GIT:-git}
CURL=${CURL:-curl}
DIG=${DIG:-dig}
SECRETS_SH=${SECRETS_SH:-$HERE/../secrets/secrets.sh}
CI_KEYS_SH=${CI_KEYS_SH:-$HERE/../ci/ci-keys.sh}
DUCKDNS_SH=${DUCKDNS_SH:-$HERE/duckdns.sh}
DEPLOY_SH=${DEPLOY_SH:-$HERE/../release/deploy.sh}
RESTORE_SH=${RESTORE_SH:-$HERE/../backup/restore.sh}
SECRETS_DIR=${POKEPOKE_SECRETS_DIR:-$REPO/configs/credentials/pokepoke}
CERT_TRIES=${PROVISION_CERT_TRIES:-36}
CERT_SLEEP=${PROVISION_CERT_SLEEP:-10}
REMOTE_DIR=.pokepoke-bootstrap # trong $HOME của user ssh (root hoặc deploy)
STEPS="preflight bootstrap secrets ci-keys dns certs deploy restore github"

usage() {
  sed -n '2,19p' "${BASH_SOURCE[0]}" >&2
  exit 2
}

TARGET=""
ROOT_HOST=""
RESTORE_FILE=""
FROM=preflight
TO=github
DRY=0
UPGRADE=""
IDENTITY=""
while [ $# -gt 0 ]; do
  case "$1" in
    --root-host) ROOT_HOST=${2:?--root-host cần giá trị}; shift 2 ;;
    --restore) RESTORE_FILE=${2:?--restore cần đường dẫn file}; shift 2 ;;
    --from) FROM=${2:?--from cần giá trị}; shift 2 ;;
    --to) TO=${2:?--to cần giá trị}; shift 2 ;;
    --identity) IDENTITY=${2:?--identity cần giá trị}; shift 2 ;;
    --dry-run) DRY=1; shift ;;
    --full-upgrade) UPGRADE=--full-upgrade; shift ;;
    -h | --help) usage ;;
    -*) echo "tùy chọn lạ: $1" >&2; usage ;;
    *) [ -z "$TARGET" ] || usage; TARGET=$1; shift ;;
  esac
done
[ -n "$TARGET" ] || usage

step_index() {
  local i=0 s
  for s in $STEPS; do
    if [ "$s" = "$1" ]; then echo "$i"; return 0; fi
    i=$((i + 1))
  done
  return 1
}
FROM_I=$(step_index "$FROM") || { echo "--from phải là một trong: $STEPS" >&2; usage; }
TO_I=$(step_index "$TO") || { echo "--to phải là một trong: $STEPS" >&2; usage; }
[ "$FROM_I" -le "$TO_I" ] || { echo "--from $FROM nằm sau --to $TO" >&2; usage; }
[ -z "$RESTORE_FILE" ] || [ -f "$RESTORE_FILE" ] || { echo "không thấy file $RESTORE_FILE" >&2; exit 2; }
# restore.sh chạy sau khi đã cd về gốc repo
case "$RESTORE_FILE" in "" | /*) ;; *) RESTORE_FILE=$PWD/$RESTORE_FILE ;; esac

wants() { # wants <bước>: bước nằm trong khoảng --from..--to
  local i
  i=$(step_index "$1")
  [ "$i" -ge "$FROM_I" ] && [ "$i" -le "$TO_I" ]
}

rerun() { # rerun <bước>
  local cmd="deploy/scripts/setup/provision.sh $TARGET"
  [ -z "$ROOT_HOST" ] || cmd="$cmd --root-host $ROOT_HOST"
  [ -z "$IDENTITY" ] || cmd="$cmd --identity $IDENTITY"
  [ -z "$RESTORE_FILE" ] || cmd="$cmd --restore $(printf '%q' "$RESTORE_FILE")"
  [ "$DRY" = 0 ] || cmd="$cmd --dry-run"
  [ "$TO" = github ] || cmd="$cmd --to $TO"
  echo "  $cmd --from $1" >&2
}
STEP=""
fail() {
  echo >&2
  echo "LỖI ở bước '${STEP:-chuẩn bị}': $1" >&2
  if [ -n "$STEP" ]; then
    echo "Sửa xong, chạy lại từ đúng bước này:" >&2
    rerun "$STEP"
  fi
  exit 1
}
SUMMARY=""
WARNINGS=""
done_step() { SUMMARY="$SUMMARY
  $1"; }
warn() {
  echo "CẢNH BÁO: $1" >&2
  WARNINGS="$WARNINGS
  $1"
}
begin() {
  STEP=$1
  echo
  echo "== [$1] $2"
}

# with_pw <lệnh...>: chạy script con, đưa mật khẩu sudo qua fd 3 (pipe trong RAM)
with_pw() {
  if [ "$SUDO_PW_GIVEN" = 1 ]; then
    POKEPOKE_SUDO_PW_FD=3 "$@" 3< <(printf '%s\n' "$SUDO_PW")
  else
    "$@"
  fi
}

cd "$REPO"

# ---------- địa chỉ máy ----------
is_ipv4() { [[ $1 =~ ^[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}\.[0-9]{1,3}$ ]]; }
SHIM=""
trap '[ -z "$SHIM" ] || rm -rf "$SHIM"' EXIT
if is_ipv4 "$TARGET"; then
  IP=$TARGET
  HOST=deploy@$TARGET
  [ -n "$IDENTITY" ] || [ ! -f "$HOME/.ssh/pokepoke_vps" ] || IDENTITY=$HOME/.ssh/pokepoke_vps
else
  HOST=$TARGET
  IP=""
fi
# Với IP trần không có khối nào trong ~/.ssh/config: bọc ssh / scp (cho cả script con) để dùng đúng khóa.
if is_ipv4 "$TARGET" || [ -n "$IDENTITY" ] || [ -n "$ROOT_HOST" ]; then
  SHIM=$(mktemp -d)
  opts="-o StrictHostKeyChecking=accept-new"
  [ -z "$IDENTITY" ] || opts="$opts -o IdentitiesOnly=yes -o IdentityFile=$(printf '%q' "$IDENTITY")"
  for tool in ssh scp; do
    real=$(command -v "$tool") || { echo "thiếu công cụ: $tool" >&2; exit 2; }
    printf '#!/bin/sh\nexec %s %s "$@"\n' "$(printf '%q' "$real")" "$opts" > "$SHIM/$tool"
    chmod +x "$SHIM/$tool"
  done
  export PATH="$SHIM:$PATH"
fi
if [ -z "$IP" ]; then
  # shellcheck disable=SC2086
  IP=$($SSH -G "$HOST" 2> /dev/null | awk '$1 == "hostname" {print $2}') || IP=""
  if ! is_ipv4 "$IP"; then
    IP=$("$DIG" +short "$IP" A 2> /dev/null | tail -n 1) || IP=""
  fi
  is_ipv4 "$IP" || { echo "LỖI: không tìm được IPv4 của '$HOST' (kiểm ~/.ssh/config)" >&2; exit 2; }
fi
echo "provision: $HOST ($IP), bước $FROM -> $TO$([ "$DRY" = 0 ] || echo " (dry-run)")"

# ---------- 1. preflight ----------
TAG=""
latest_tag() {
  "$GIT" tag -l 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1 | sed 's/^/v/'
}
if wants preflight; then
  begin preflight "kiểm trên Mac"
  for tool in ssh scp "$GIT" make go "$CURL" "$DIG" python3 ssh-keygen; do
    command -v "$tool" > /dev/null 2>&1 || fail "thiếu công cụ: $tool"
  done
  command -v gh > /dev/null 2>&1 || warn "không thấy gh: bước github sẽ chỉ ghi hướng dẫn làm tay"
  "$SECRETS_SH" check || fail "secrets.sh check đỏ (xem trên)"
  for e in dev qa prod; do
    [ -f "$SECRETS_DIR/ci/ci_$e" ] && [ -f "$SECRETS_DIR/ci/ci_$e.pub" ] \
      || fail "thiếu khóa CI trong $SECRETS_DIR/ci/: chạy deploy/scripts/ci/ci-keys.sh <host> trước"
  done
  branch=$("$GIT" rev-parse --abbrev-ref HEAD)
  [ "$branch" = main ] || fail "đang ở nhánh '$branch': git switch main && git pull --ff-only (dev được build từ main)"
  [ -z "$("$GIT" status --porcelain)" ] || fail "working tree có thay đổi chưa commit (git status)"
  if "$GIT" fetch -q --tags origin main; then
    [ "$("$GIT" rev-parse HEAD)" = "$("$GIT" rev-parse origin/main)" ] \
      || warn "main trên Mac khác origin/main (git pull --ff-only để deploy dev bản mới nhất)"
  else
    warn "không git fetch được: dùng tag và main đang có trên Mac"
  fi
  done_step "preflight: secret, công cụ, khóa CI, git OK"
fi
if wants deploy && [ "$DRY" = 0 ]; then
  TAG=$(latest_tag) && [ -n "$TAG" ] || fail "chưa có tag vX.Y.Z (qa / prod build từ tag release)"
  echo "sẽ deploy: dev = $("$GIT" rev-parse --short HEAD) (HEAD), qa + prod = $TAG"
fi

# ---------- mật khẩu sudo: hỏi MỘT lần ----------
needs_sudo=0
for s in bootstrap secrets ci-keys certs deploy restore; do
  if wants "$s"; then
    [ "$s" = restore ] && [ -z "$RESTORE_FILE" ] && continue
    needs_sudo=1
  fi
done

reachable() { # reachable <host>
  # shellcheck disable=SC2086
  $SSH -o BatchMode=yes -o ConnectTimeout=15 "$1" true > /dev/null 2>&1 < /dev/null
}
has_password() { # has_password <host>: tài khoản deploy đã đặt mật khẩu chưa
  # shellcheck disable=SC2086
  [ "$($SSH -o BatchMode=yes "$1" 'passwd -S deploy' 2> /dev/null < /dev/null | awk '{print $2}')" = P ]
}

BOOT_AS=deploy # deploy | root
ROOT_CANDIDATE=""
NEW_PASSWORD=0
STEP=""
if [ "$needs_sudo" = 1 ]; then
  ROOT_CANDIDATE=$ROOT_HOST
  if [ -z "$ROOT_CANDIDATE" ] && is_ipv4 "$TARGET"; then ROOT_CANDIDATE=root@$IP; fi
  deploy_ok=0
  if reachable "$HOST" && has_password "$HOST"; then deploy_ok=1; fi
  # --root-host nêu rõ thì ưu tiên nó (nếu còn vào được: bootstrap xong root bị khóa)
  if [ -n "$ROOT_CANDIDATE" ] && { [ -n "$ROOT_HOST" ] || [ "$deploy_ok" = 0 ]; } && wants bootstrap && reachable "$ROOT_CANDIDATE"; then
    BOOT_AS=root
    has_password "$ROOT_CANDIDATE" || NEW_PASSWORD=1
  elif [ "$deploy_ok" = 0 ]; then
    fail "không vào được $HOST bằng user deploy đã có mật khẩu$([ -z "$ROOT_CANDIDATE" ] || echo ", cũng không vào được $ROOT_CANDIDATE").
Kiểm khóa SSH (ssh-add --apple-use-keychain ~/.ssh/pokepoke_vps), IP, tường lửa; IP từng dùng cho máy khác: ssh-keygen -R $IP"
  fi
  if [ "$DRY" = 1 ] && [ "$BOOT_AS" = root ]; then
    : # dry-run bằng root: không cần mật khẩu
  elif [ "$NEW_PASSWORD" = 1 ]; then
    wants bootstrap || fail "deploy chưa có mật khẩu: chạy từ bước bootstrap"
    echo "Máy mới: ĐẶT mật khẩu sudo cho user deploy (>= 8 ký tự; lưu ngay vào password manager)."
    read_secret "Mật khẩu mới"
    first=$REPLY_SECRET
    read_secret "Gõ lại"
    [ "$first" = "$REPLY_SECRET" ] || fail "hai lần gõ khác nhau"
    [ "${#first}" -ge 8 ] || fail "mật khẩu phải >= 8 ký tự"
    SUDO_PW=$first
    SUDO_PW_GIVEN=1
    unset first REPLY_SECRET
  else
    need_sudo_pw "$HOST"
    if [ "$deploy_ok" = 1 ]; then
      sudo_ssh "$HOST" true < /dev/null > /dev/null 2>&1 || fail "mật khẩu sudo sai (chưa đổi gì)"
    fi
  fi
fi

# ---------- 2. bootstrap ----------
if wants bootstrap; then
  if [ "$BOOT_AS" = root ]; then BOOT_HOST=$ROOT_CANDIDATE; else BOOT_HOST=$HOST; fi
  begin bootstrap "chép file + bootstrap.sh trên $BOOT_HOST"
  # shellcheck disable=SC2086
  $SSH "$BOOT_HOST" "rm -rf $REMOTE_DIR && mkdir -m 700 $REMOTE_DIR" < /dev/null || fail "không ssh được vào $BOOT_HOST"
  $SCP deploy/scripts/vps/bootstrap.sh deploy/config/caddy/Caddyfile deploy/config/caddy/sites/pokepoke.caddy \
    deploy/config/systemd/pokepoke-backend@.service deploy/scripts/vps/backup-prod.sh \
    deploy/scripts/vps/pokepoke-release deploy/scripts/vps/pokepoke-ci-gate deploy/config/ci/sudoers \
    deploy/scripts/lib/lib-ping.sh deploy/scripts/lib/env-url.sh deploy/scripts/vps/vps-health.sh \
    deploy/config/systemd/pokepoke-vps-health.service deploy/config/systemd/pokepoke-vps-health.timer \
    "$BOOT_HOST:$REMOTE_DIR/" || fail "scp lỗi"
  flags=""
  [ "$DRY" = 0 ] || flags="--dry-run"
  [ -z "$UPGRADE" ] || flags="$flags $UPGRADE"
  set +e
  if [ "$BOOT_AS" = root ] && [ "$NEW_PASSWORD" = 1 ] && [ "$DRY" = 0 ]; then
    # shellcheck disable=SC2086
    printf '%s\n' "$SUDO_PW" | $SSH "$BOOT_HOST" "bash $REMOTE_DIR/bootstrap.sh --password-stdin $flags"
  elif [ "$BOOT_AS" = root ]; then
    # shellcheck disable=SC2086
    $SSH "$BOOT_HOST" "bash $REMOTE_DIR/bootstrap.sh $flags" < /dev/null
  else
    sudo_ssh "$BOOT_HOST" "bash $REMOTE_DIR/bootstrap.sh $flags" < /dev/null
  fi
  rc=$?
  set -e
  [ "$rc" = 0 ] || [ "$rc" = 3 ] || fail "bootstrap.sh thoát mã $rc (xem dòng LỖI ở trên)"
  # shellcheck disable=SC2086
  $SSH "$BOOT_HOST" "rm -rf $REMOTE_DIR" < /dev/null > /dev/null 2>&1 || true
  if [ "$DRY" = 0 ]; then
    reachable "$HOST" || fail "bootstrap xong nhưng không vào được $HOST. GIỮ các phiên SSH đang mở; kiểm authorized_keys của deploy (console nhà cung cấp)"
  fi
  if [ "$rc" = 3 ]; then
    if [ "$TO" = bootstrap ]; then
      echo >&2
      echo "Bootstrap xong phần hệ thống nhưng THIẾU secret. Đưa secret lên:" >&2
      rerun secrets
      exit 3
    fi
    echo "(VPS chưa có secret: bước secrets sẽ cài)"
  fi
  done_step "bootstrap: xong$([ "$DRY" = 0 ] || echo " (dry-run)")"
fi

# ---------- 3. secrets ----------
if wants secrets; then
  begin secrets "secrets.sh install"
  if [ "$DRY" = 1 ]; then
    if reachable "$HOST"; then
      with_pw "$SECRETS_SH" install "$HOST" --dry-run || fail "secrets.sh install --dry-run lỗi"
    else
      echo "(dry-run) chưa vào được $HOST: bỏ qua so secret"
    fi
  else
    # --restart: env đã chạy mà secret đổi thì dùng ngay; env chưa deploy thì bỏ qua
    with_pw "$SECRETS_SH" install "$HOST" --restart || fail "secrets.sh install lỗi"
  fi
  done_step "secrets: xong"
fi

# ---------- 4. khóa CI ----------
if wants ci-keys; then
  begin ci-keys "authorized_keys của ci-deploy"
  if [ "$DRY" = 1 ]; then
    "$CI_KEYS_SH" "$HOST" --install-only --dry-run || fail "ci-keys.sh --dry-run lỗi"
  else
    with_pw "$CI_KEYS_SH" "$HOST" --install-only || fail "ci-keys.sh lỗi"
  fi
  done_step "ci-keys: xong"
fi

# ---------- 5. DNS ----------
if wants dns; then
  begin dns "DuckDNS -> $IP"
  if [ "$DRY" = 1 ]; then
    "$DUCKDNS_SH" "$IP" --dry-run || fail "duckdns.sh lỗi"
  else
    "$DUCKDNS_SH" "$IP" || fail "duckdns.sh lỗi"
  fi
  done_step "dns: tên miền -> $IP"
fi

if [ "$DRY" = 1 ]; then
  STEP=""
  echo
  echo "dry-run xong: không đổi DNS, không deploy, không restore, không đụng GitHub.$SUMMARY"
  [ -z "$WARNINGS" ] || echo "Cảnh báo:$WARNINGS"
  exit 0
fi

# ---------- 6. chứng chỉ ----------
# --resolve: kiểm đúng VPS này kể cả khi Mac còn cache IP cũ. Chưa deploy nên 502 cũng được: chỉ cần TLS hợp lệ.
cert_ok() { "$CURL" -sS -o /dev/null --max-time 15 --resolve "$1:443:$IP" "https://$1/health/live" > /dev/null 2>&1; }
if wants certs; then
  begin certs "chờ Caddy có chứng chỉ"
  restarted=0
  for ((i = 1; i <= CERT_TRIES; i++)); do
    missing=""
    for e in dev qa prod; do
      name=$("$HERE/../lib/env-url.sh" "$e" --host)
      cert_ok "$name" || missing="$missing $name"
    done
    [ -n "$missing" ] || break
    [ "$i" != "$CERT_TRIES" ] || fail "chưa có chứng chỉ cho:$missing. Kiểm tường lửa nhà cung cấp (80, 443); log: ssh $HOST 'sudo journalctl -u caddy -n 50'"
    if [ "$i" -ge 4 ] && [ "$restarted" = 0 ]; then
      echo "vẫn chưa có (${missing# }): restart Caddy một lần để xin lại ngay"
      sudo_ssh "$HOST" "systemctl restart caddy" < /dev/null || fail "không restart được Caddy"
      restarted=1
    fi
    sleep "$CERT_SLEEP"
  done
  done_step "certs: 3 tên miền có chứng chỉ hợp lệ"
fi

# ---------- 7. deploy ----------
if wants deploy; then
  begin deploy "dev (main), qa + prod ($TAG)"
  export SSH_HOST=$HOST SMOKE_RESOLVE_IP=$IP
  with_pw "$DEPLOY_SH" dev || fail "deploy dev lỗi"
  with_pw "$DEPLOY_SH" qa --ref "$TAG" || fail "deploy qa lỗi"
  with_pw "$DEPLOY_SH" prod "$TAG" || fail "deploy prod lỗi"
  done_step "deploy: dev = $("$GIT" rev-parse --short HEAD), qa + prod = $TAG, smoke xanh"
fi

# ---------- 8. restore ----------
if wants restore && [ -n "$RESTORE_FILE" ]; then
  begin restore "DB prod từ $(basename "$RESTORE_FILE")"
  export SMOKE_RESOLVE_IP=$IP
  with_pw "$RESTORE_SH" "$HOST" prod "$RESTORE_FILE" || fail "restore lỗi"
  done_step "restore: prod từ $(basename "$RESTORE_FILE")"
fi

# ---------- 9. GitHub ----------
if wants github; then
  begin github "SSH_KNOWN_HOSTS + SSH_HOST cho CI"
  rc=0
  "$CI_KEYS_SH" "$HOST" --github-host || rc=$?
  case "$rc" in
    0) done_step "github: đã cập nhật SSH_KNOWN_HOSTS + SSH_HOST" ;;
    4) warn "chưa cập nhật được GitHub (gh lỗi, vd. 403): làm tay theo $SECRETS_DIR/ci/github-manual.txt, nếu IP đổi" ;;
    *) fail "ci-keys.sh --github-host lỗi (mã $rc)" ;;
  esac
fi

STEP=""
echo
echo "provision xong ($HOST, $IP):$SUMMARY"
[ -z "$WARNINGS" ] || echo "Cảnh báo:$WARNINGS"
