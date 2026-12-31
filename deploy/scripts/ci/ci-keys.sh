#!/usr/bin/env bash
# Khóa SSH của CI (docs/ops/deploy.md §9a.2, runbook §6). Chạy trên Mac.
#
#   deploy/scripts/ci/ci-keys.sh <host>                sinh khóa còn thiếu (3 env) + cài authorized_keys lên VPS
#   deploy/scripts/ci/ci-keys.sh <host> --github       như trên + đặt secret / biến trên GitHub
#   deploy/scripts/ci/ci-keys.sh <host> --rotate       sinh lại CẢ 3 khóa (nên kèm --github)
#   deploy/scripts/ci/ci-keys.sh <host> --install-only chỉ cài authorized_keys từ khóa ĐÃ CÓ (thiếu khóa = lỗi)
#   deploy/scripts/ci/ci-keys.sh <host> --github-host  chỉ cập nhật GitHub phần gắn với VPS: SSH_KNOWN_HOSTS (3 env)
#                                                   + biến SSH_HOST (dùng khi đổi VPS); thiếu quyền -> mã 4
#   thêm --dry-run: chỉ in việc sẽ làm, không sinh, không ssh sửa, không gọi GitHub
#
# <host>: alias SSH của user deploy (vd. pokepoke). Cài authorized_keys hỏi mật khẩu sudo một lần (bỏ qua nếu
# file trên VPS đã đúng). Khóa riêng nằm ở configs/credentials/pokepoke/ci/ (gitignore, 700 / 600),
# KHÔNG BAO GIỜ in ra màn hình.
# --github cần: environment dev / qa / prod đã có (deploy/scripts/ci/github-setup.sh) và token trong
# configs/credentials/.env có quyền Secrets / Variables; thiếu quyền thì ghi github-manual.txt để làm tay.
# provision.sh đưa mật khẩu sudo qua POKEPOKE_SUDO_PW_FD (lib-sudo.sh).
# Biến (chỉ để test): SSH, SCP, GH, SSH_KEYSCAN, CI_KEYS_DIR, CRED_ENV, KNOWN_HOSTS, OPEN.
set -euo pipefail

SSH=${SSH:-ssh}
SCP=${SCP:-scp}
GH=${GH:-gh}
SSH_KEYSCAN=${SSH_KEYSCAN:-ssh-keyscan}
OPEN=${OPEN:-open}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=/dev/null
. "$HERE/../lib/lib-sudo.sh"
REPO_DIR=$(cd "$HERE/../../.." && pwd)
DIR=${CI_KEYS_DIR:-$REPO_DIR/configs/credentials/pokepoke/ci}
CRED_ENV=${CRED_ENV:-$REPO_DIR/configs/credentials/.env}
KNOWN_HOSTS=${KNOWN_HOSTS:-$HOME/.ssh/known_hosts}
TEMPLATE=$REPO_DIR/deploy/config/ci/authorized_keys.template
GITHUB_REPO=${GITHUB_REPO:-KhangTranMinh/pokepoke-backend}
REMOTE_AK=/home/ci-deploy/.ssh/authorized_keys
ENVS="dev qa prod"

die() { echo "LỖI: $*" >&2; exit 1; }
usage() {
  echo "usage: $0 <host> [--rotate] [--github] [--install-only | --github-host] [--dry-run]" >&2
  exit 2
}

HOST=""
ROTATE=0
GITHUB=0
DRY=0
INSTALL_ONLY=0
HOST_ONLY=0
while [ $# -gt 0 ]; do
  case "$1" in
    --rotate) ROTATE=1 ;;
    --github) GITHUB=1 ;;
    --dry-run) DRY=1 ;;
    --install-only) INSTALL_ONLY=1 ;;
    --github-host) HOST_ONLY=1; GITHUB=1 ;;
    -*) usage ;;
    *) [ -z "$HOST" ] || usage; HOST=$1 ;;
  esac
  shift
done
[ -n "$HOST" ] || usage
[ "$INSTALL_ONLY$HOST_ONLY" != 11 ] || usage
if [ "$INSTALL_ONLY$HOST_ONLY" != 00 ] && [ "$ROTATE" = 1 ]; then usage; fi
if [ "$INSTALL_ONLY" = 1 ] && [ "$GITHUB" = 1 ]; then usage; fi

umask 077
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

if [ "$HOST_ONLY" = 0 ]; then
  # ---- 1. khóa ----
  if [ "$DRY" != 1 ]; then
    mkdir -p "$DIR"
    chmod 700 "$DIR"
  fi
  for e in $ENVS; do
    key=$DIR/ci_$e
    if [ "$INSTALL_ONLY" = 1 ] && { [ ! -f "$key" ] || [ ! -f "$key.pub" ]; }; then
      die "thiếu khóa CI $key: chạy deploy/scripts/ci/ci-keys.sh $HOST trước"
    fi
    if [ -f "$key" ] && [ -f "$key.pub" ] && [ "$ROTATE" = 0 ]; then
      echo "ok: khóa $e đã có ($key)"
    else
      echo "change: sinh khóa ed25519 cho $e ($key)"
      if [ "$DRY" != 1 ]; then
        rm -f "$key" "$key.pub"
        ssh-keygen -q -t ed25519 -N '' -C "pokepoke-ci-$e" -f "$key"
        chmod 600 "$key" "$key.pub"
      fi
    fi
  done

  # ---- 2. authorized_keys trên VPS ----
  render() {
    local line e
    while IFS= read -r line; do
      for e in $ENVS; do
        case "$line" in
          *"__PUBKEY_$(echo "$e" | tr '[:lower:]' '[:upper:]')__"*) line=${line%__PUBKEY_*}$(cat "$DIR/ci_$e.pub") ;;
        esac
      done
      printf '%s\n' "$line"
    done < "$TEMPLATE"
  }
  if [ "$DRY" = 1 ]; then
    echo "change: (dry-run) cài $REMOTE_AK trên $HOST (root:root 644) nếu khác"
  else
    render > "$TMP/authorized_keys"
    grep -q '__PUBKEY' "$TMP/authorized_keys" && die "template còn __PUBKEY__"
    "$SSH" -o BatchMode=yes "$HOST" 'id ci-deploy > /dev/null 2>&1' \
      || die "trên $HOST chưa có user ci-deploy (hoặc không ssh được): chạy bootstrap trước (deploy/scripts/setup/provision.sh $HOST --to bootstrap)"
    if "$SSH" -o BatchMode=yes "$HOST" "cat $REMOTE_AK 2> /dev/null" > "$TMP/remote" && cmp -s "$TMP/authorized_keys" "$TMP/remote"; then
      echo "ok: authorized_keys trên $HOST đã đúng"
    else
      echo "change: cài authorized_keys lên $HOST (hỏi mật khẩu sudo)"
      remote_tmp=".pokepoke-authorized_keys" # trong $HOME của user ssh; chỉ chứa khóa công khai
      "$SCP" -q "$TMP/authorized_keys" "$HOST:$remote_tmp"
      install_cmd="install -d -m 755 -o root -g root /home/ci-deploy/.ssh && install -m 644 -o root -g root $remote_tmp $REMOTE_AK && rm -f $remote_tmp"
      if [ "$SUDO_PW_GIVEN" = 1 ]; then
        sudo_ssh "$HOST" "sh -c $(printf '%q' "$install_cmd")" < /dev/null
      else
        "$SSH" -t "$HOST" "sudo sh -c $(printf '%q' "$install_cmd")"
      fi
      echo "ok: đã cài authorized_keys"
    fi
  fi

  if [ "$GITHUB" = 0 ]; then
    if [ "$ROTATE" = 1 ]; then
      echo "LƯU Ý: khóa mới chưa có trên GitHub, CI sẽ lỗi tới khi chạy: deploy/scripts/ci/ci-keys.sh $HOST --github"
    fi
    exit 0
  fi
fi

# ---- 3. GitHub ----
ip=$("$SSH" -G "$HOST" | awk '$1 == "hostname" {print $2}')
[ -n "$ip" ] || die "không đọc được HostName của $HOST từ ~/.ssh/config"
if [ "$DRY" = 1 ]; then
  what="secret CI_SSH_KEY + SSH_KNOWN_HOSTS"
  [ "$HOST_ONLY" = 0 ] || what="secret SSH_KNOWN_HOSTS"
  echo "change: (dry-run) GitHub: $what cho environment dev / qa / prod, biến repo SSH_HOST=$ip"
  exit 0
fi

# Khóa host: lấy bằng ssh-keyscan rồi CHỈ nhận dòng trùng với known_hosts của bạn (đã tin từ trước).
"$SSH_KEYSCAN" -T 15 -t ed25519,ecdsa,rsa "$ip" 2> /dev/null > "$TMP/scan" || true
ssh-keygen -F "$ip" -f "$KNOWN_HOSTS" 2> /dev/null | grep -v '^#' > "$TMP/trusted" || true
[ -s "$TMP/trusted" ] || die "$ip chưa có trong $KNOWN_HOSTS: chạy 'ssh $HOST' một lần, kiểm dấu vân tay, rồi chạy lại"
: > "$TMP/known_hosts"
while read -r _ type blob _; do
  trusted=$(awk -v t="$type" '{ for (i = 1; i < NF; i++) if ($i == t) print $(i + 1) }' "$TMP/trusted")
  [ -n "$trusted" ] || continue
  printf '%s\n' "$trusted" | grep -qxF -- "$blob" \
    || die "khóa host $type của $ip KHÁC khóa trong known_hosts (có thể bị giả mạo, hoặc VPS đã cài lại). Dừng."
  echo "$ip $type $blob" >> "$TMP/known_hosts"
done < <(grep -v '^#' "$TMP/scan")
[ -s "$TMP/known_hosts" ] || die "ssh-keyscan $ip không trả khóa nào khớp known_hosts"
mkdir -p "$DIR"
cp "$TMP/known_hosts" "$DIR/known_hosts"

token=$(grep '^GITHUB_TOKEN=' "$CRED_ENV" 2> /dev/null | cut -d= -f2- | tr -d "\r\"'") || true
[ -n "$token" ] || die "không có GITHUB_TOKEN trong $CRED_ENV"
gh_() { GH_TOKEN=$token GH_HOST=github.com "$GH" "$@"; }

failed=""
for e in $ENVS; do
  if ! gh_ api "repos/$GITHUB_REPO/environments/$e" > /dev/null 2>&1; then
    echo "environment '$e' chưa có (hoặc token không đọc được): chạy deploy/scripts/ci/github-setup.sh trước" >&2
    failed="$failed env:$e"
    continue
  fi
  if [ "$HOST_ONLY" = 0 ]; then
    if gh_ secret set CI_SSH_KEY --repo "$GITHUB_REPO" --env "$e" < "$DIR/ci_$e"; then
      echo "ok: secret CI_SSH_KEY ($e)"
    else
      failed="$failed CI_SSH_KEY:$e"
    fi
  fi
  if gh_ secret set SSH_KNOWN_HOSTS --repo "$GITHUB_REPO" --env "$e" < "$DIR/known_hosts"; then
    echo "ok: secret SSH_KNOWN_HOSTS ($e)"
  else
    failed="$failed SSH_KNOWN_HOSTS:$e"
  fi
done
# SSH_HOST đặt SAU CÙNG: deploy-dev.yml bỏ qua deploy khi chưa có biến này.
if [ -z "$failed" ]; then
  if gh_ variable set SSH_HOST --repo "$GITHUB_REPO" --body "$ip"; then
    echo "ok: biến repo SSH_HOST=$ip"
  else
    failed="$failed SSH_HOST"
  fi
fi

if [ -n "$failed" ]; then
  manual=$DIR/github-manual.txt
  {
    echo "Đặt tay trên https://github.com/$GITHUB_REPO/settings (đã lỗi:$failed)"
    echo
    echo "Environments (Settings > Environments > dev / qa / prod > Add environment secret):"
    for e in $ENVS; do
      echo "  env $e:"
      [ "$HOST_ONLY" = 1 ] || echo "    CI_SSH_KEY      = nội dung file $DIR/ci_$e      (chép vào clipboard: pbcopy < '$DIR/ci_$e')"
      echo "    SSH_KNOWN_HOSTS = nội dung file $DIR/known_hosts (pbcopy < '$DIR/known_hosts')"
    done
    echo
    echo "Biến repo (Settings > Secrets and variables > Actions > Variables > New repository variable), đặt SAU CÙNG:"
    echo "    SSH_HOST = $ip"
    echo
    echo "Dán xong thì xóa clipboard: pbcopy < /dev/null"
  } > "$manual"
  echo "Một số mục chưa đặt được:$failed" >&2
  echo "Hướng dẫn làm tay (không chứa giá trị bí mật): $manual" >&2
  if [ "$HOST_ONLY" = 1 ]; then
    "$OPEN" -e "$manual" 2> /dev/null || true
    exit 4
  fi
  exit 1
fi
echo "GitHub đã cấu hình xong."
