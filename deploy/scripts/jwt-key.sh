#!/usr/bin/env bash
# Khóa ký JWT (JWT_SIGNING_KEYS) trong /etc/pokepoke/<env>.env trên VPS. Chạy trên Mac (hướng dẫn: docs/ops/runbook.md §5).
#   deploy/scripts/jwt-key.sh <host> [dev] [qa] [prod]          thêm khóa cho env CHƯA có (mặc định cả 3); đã có thì giữ nguyên
#   deploy/scripts/jwt-key.sh <host> [env...] --check           chỉ kiểm: đủ khóa, đúng dạng, mỗi env một khóa, file 600
#   deploy/scripts/jwt-key.sh <host> [env...] --rotate          thêm khóa mới LÊN ĐẦU (giữ khóa cũ để kiểm token), restart
#   deploy/scripts/jwt-key.sh <host> [env...] --prune           chỉ giữ khóa đầu tiên (>= 15 phút sau --rotate), restart
#   deploy/scripts/jwt-key.sh <host> [env...] --replace         nghi lộ: bỏ hết khóa cũ, đặt khóa mới, restart
#   deploy/scripts/jwt-key.sh <host> <env> --copy               chép dòng khóa của MỘT env vào clipboard Mac (để lưu password manager)
#   --dry-run  (mọi chế độ) chỉ báo việc sẽ làm, không ghi, không restart
#
# Khóa sinh ngay TRÊN VPS (openssl rand) và ghi thẳng vào env file: không in ra màn hình, không đi qua Mac
# (trừ --copy), không nằm trong lịch sử shell hay danh sách tiến trình. File giữ root:root 600.
#
# Biến (chỉ để test): SSH, PBCOPY, JWT_KEY_DIR (mặc định /etc/pokepoke), JWT_SYSTEMCTL (mặc định systemctl).
set -euo pipefail

SSH=${SSH:-ssh}
PBCOPY=${PBCOPY:-pbcopy}
DIR=${JWT_KEY_DIR:-/etc/pokepoke}
SYSTEMCTL=${JWT_SYSTEMCTL:-systemctl}

usage() {
  echo "usage: $0 <host> [dev] [qa] [prod] [--check|--rotate|--prune|--replace|--copy] [--dry-run]" >&2
  exit 2
}

HOST=""
ENVS=""
MODE=add
DRY=0
set_mode() {
  [ "$MODE" = add ] || usage
  MODE=$1
}
for a in "$@"; do
  case "$a" in
    --check) set_mode check ;;
    --rotate) set_mode rotate ;;
    --prune) set_mode prune ;;
    --replace) set_mode replace ;;
    --copy) set_mode copy ;;
    --dry-run) DRY=1 ;;
    -*) usage ;;
    dev | qa | prod)
      [ -n "$HOST" ] || usage
      ENVS="$ENVS $a"
      ;;
    *)
      [ -z "$HOST" ] || usage
      HOST=$a
      ;;
  esac
done
[ -n "$HOST" ] || usage
if [ "$MODE" = copy ]; then
  # shellcheck disable=SC2086
  set -- $ENVS
  [ $# -eq 1 ] || { echo "--copy cần đúng một env (dev, qa hoặc prod)" >&2; exit 2; }
fi
[ -n "$ENVS" ] || ENVS="dev qa prod"

# ---------- --copy: dòng khóa đi thẳng vào clipboard, không hiện trên màn hình ----------
if [ "$MODE" = copy ]; then
  env=${ENVS# }
  if [ "$DRY" = 1 ]; then
    echo "[dry-run] sẽ chép dòng JWT_SIGNING_KEYS của $env trên $HOST vào clipboard"
    exit 0
  fi
  if [ -t 0 ]; then
    read -rs -p "Mật khẩu sudo trên $HOST (không hiện khi gõ): " pw < /dev/tty
    echo >&2
  else
    read -r pw
  fi
  remote="grep '^JWT_SIGNING_KEYS=.' $(printf '%q' "$DIR/$env.env") | tail -n 1"
  # shellcheck disable=SC2086
  line=$(printf '%s\n' "$pw" | $SSH -o BatchMode=yes "$HOST" "sudo -S -k -p '' sh -c $(printf '%q' "$remote")") \
    || { echo "không đọc được (sai mật khẩu sudo?)" >&2; exit 1; }
  [ -n "$line" ] || { echo "$env chưa có JWT_SIGNING_KEYS" >&2; exit 1; }
  printf '%s' "$line" | $PBCOPY
  echo "đã chép dòng JWT_SIGNING_KEYS của $env vào clipboard. Dán vào password manager, rồi nhấn Enter để xóa clipboard."
  read -r _ || true
  printf '' | $PBCOPY
  echo "đã xóa clipboard."
  exit 0
fi

# Script chạy trên VPS bằng root. Tham số: $1=mode $2=dry(0|1) $3=thư mục env $4=systemctl, còn lại là các env.
read -r -d '' REMOTE <<'REMOTE_EOF' || true
set -euo pipefail
mode=$1 dry=$2 dir=$3 systemctl=$4
shift 4
umask 077
tmp=""
trap '[ -z "$tmp" ] || rm -f "$tmp"' EXIT

entry='[A-Za-z0-9_-]{1,32}:[A-Za-z0-9+/_-]{43,}={0,2}'
list_re="^$entry(,$entry)*\$"

# value_of <file>: giá trị hiện tại (dòng cuối thắng, như systemd), bỏ dấu nháy / khoảng trắng. KHÔNG bao giờ in ra màn hình.
value_of() {
  local v
  v=$(grep '^JWT_SIGNING_KEYS=' "$1" | tail -n 1 | cut -d= -f2- || true)
  v=${v//[[:space:]]/}
  v=${v//\"/}
  v=${v//\'/}
  printf '%s' "${v%,}"
}

# new_entry <giá trị cũ>: "kid:khóa" mới, kid chưa dùng
new_entry() {
  local kid secret
  secret=$(openssl rand -base64 32)
  [ "${#secret}" -ge 43 ] || { echo "openssl rand lỗi" >&2; return 1; }
  kid="k$(date -u +%Y%m%d%H%M%S)"
  while [[ ",$1" == *",$kid:"* ]]; do kid="${kid}x"; done
  printf '%s:%s' "$kid" "$secret"
}

# write_value <file> <giá trị>: viết file mới cạnh file cũ rồi mv (không bao giờ để file dở dang).
# printf là lệnh sẵn của bash nên khóa không lên danh sách tiến trình.
write_value() {
  local rc=0
  tmp=$(mktemp "$1.tmp.XXXXXX")
  grep -v '^JWT_SIGNING_KEYS=' "$1" > "$tmp" || rc=$?
  [ "$rc" -le 1 ] || return 1
  printf 'JWT_SIGNING_KEYS=%s\n' "$2" >> "$tmp"
  chmod 600 "$tmp"
  if [ "$(id -u)" = 0 ]; then chown root:root "$tmp"; fi
  mv -f "$tmp" "$1"
  tmp=""
}

# kiểm hết trước khi sửa bất kỳ file nào
bad=0
for env in "$@"; do
  f="$dir/$env.env"
  if [ ! -f "$f" ]; then
    echo "LỖI $env: không có file $f" >&2
    bad=1
    continue
  fi
  v=$(value_of "$f")
  if [ -z "$v" ]; then
    case "$mode" in
      check | rotate | prune) echo "LỖI $env: chưa có JWT_SIGNING_KEYS" >&2; bad=1 ;;
    esac
  elif [ "$mode" != replace ] && ! [[ $v =~ $list_re ]]; then
    echo "LỖI $env: JWT_SIGNING_KEYS sai dạng kid:base64(32 byte)[,...] (sửa bằng --replace)" >&2
    bad=1
  fi
done
[ "$bad" = 0 ] || { echo "chưa đổi gì." >&2; exit 1; }

seen=","
for env in "$@"; do
  f="$dir/$env.env"
  v=$(value_of "$f")
  restart=0
  case "$mode" in
    check)
      n=0
      IFS=, read -r -a entries <<< "$v"
      for e in "${entries[@]}"; do
        n=$((n + 1))
        secret=${e#*:}
        if [[ $seen == *",$secret,"* ]]; then
          echo "LỖI $env: khóa trùng với env khác (mỗi env một khóa: --replace)" >&2
          bad=1
        fi
      done
      for e in "${entries[@]}"; do seen="$seen${e#*:},"; done
      perm=$(stat -c '%a %U:%G' "$f" 2> /dev/null || stat -f '%Lp %Su:%Sg' "$f")
      if [ "${perm%% *}" != 600 ]; then
        echo "LỖI $env: quyền file là $perm (cần 600 root:root)" >&2
        bad=1
      fi
      echo "ok: $env có $n khóa, file $perm"
      ;;
    add)
      if [ -n "$v" ]; then
        echo "ok: $env đã có khóa, giữ nguyên"
      elif [ "$dry" = 1 ]; then
        echo "change: $env: thêm khóa mới"
      else
        e=$(new_entry "")
        write_value "$f" "$e"
        echo "change: $env: đã thêm khóa mới"
      fi
      ;;
    rotate | replace)
      if [ "$dry" = 1 ]; then
        echo "change: $env: $mode khóa rồi restart pokepoke-backend@$env"
      else
        e=$(new_entry "$v")
        if [ "$mode" = rotate ]; then e="$e,$v"; fi
        write_value "$f" "$e"
        echo "change: $env: đã $mode khóa"
        restart=1
      fi
      ;;
    prune)
      if [[ $v != *,* ]]; then
        echo "ok: $env chỉ có một khóa, giữ nguyên"
      elif [ "$dry" = 1 ]; then
        echo "change: $env: bỏ khóa cũ rồi restart pokepoke-backend@$env"
      else
        write_value "$f" "${v%%,*}"
        echo "change: $env: đã bỏ khóa cũ"
        restart=1
      fi
      ;;
  esac
  if [ "$restart" = 1 ]; then
    "$systemctl" restart "pokepoke-backend@$env"
    sleep 2
    state=$("$systemctl" is-active "pokepoke-backend@$env" || true)
    if [ "$state" != active ]; then
      echo "LỖI: pokepoke-backend@$env không active sau restart ($state). Xem: journalctl -u pokepoke-backend@$env -n 30" >&2
      exit 1
    fi
    echo "ok: pokepoke-backend@$env đã restart, active"
  fi
done
if [ "$mode" = check ]; then
  [ "$bad" = 0 ] || exit 1
  echo "kiểm khóa JWT: OK"
fi
REMOTE_EOF

args=""
# shellcheck disable=SC2086
for a in "$MODE" "$DRY" "$DIR" "$SYSTEMCTL" $ENVS; do args+=" $(printf '%q' "$a")"; done
[ "$DRY" != 1 ] || echo "== DRY-RUN: chỉ kiểm, không ghi, không restart =="
# shellcheck disable=SC2086
$SSH -t "$HOST" "sudo bash -c $(printf '%q' "$REMOTE") _$args"
