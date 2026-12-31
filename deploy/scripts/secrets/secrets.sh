#!/usr/bin/env bash
# Secret của backend: NGUỒN GỐC là thư mục configs/credentials/pokepoke/ trên Mac (gitignore, 700 / 600), VPS chỉ là bản
# cài (docs/ops/deploy.md §9a.3, runbook §5). Chạy trên Mac. Không lệnh nào in giá trị secret.
# Trên Mac: <env>/backend.env, <env>/fcm.json, duckdns.env, monitoring.env. Trên VPS: <env>.env, <env>-fcm.json, monitoring.env.
#
#   secrets.sh init                      chép file mẫu -> <env>/backend.env, duckdns.env, monitoring.env còn thiếu (không ghi đè)
#   secrets.sh gen-jwt <env>             sinh khóa JWT cho env chưa có
#   secrets.sh gen-jwt <env> --rotate    thêm khóa mới LÊN ĐẦU, giữ khóa cũ
#   secrets.sh gen-jwt <env> --prune     chỉ giữ khóa đầu (>= 16 phút sau khi đã cài bản rotate)
#   secrets.sh gen-admin <env>           hỏi mật khẩu /admin 2 lần, ghi bcrypt vào ADMIN_PASSWORD_HASH
#   secrets.sh check [dev] [qa] [prod] [duckdns] [monitoring]   mặc định: tất cả (monitoring.env tùy chọn)
#   secrets.sh set-urls [dev] [qa] [prod]   sửa PUBLIC_IMAGE_BASE_URL / PUBLIC_BASE_URL theo env-url.sh (chỉ 2 biến này)
#   secrets.sh install <host> [env...] [--restart] check rồi đẩy lên /etc/pokepoke/ (một phiên ssh, một lần mật khẩu sudo)
#   secrets.sh pull <host> [--force]     MỘT LẦN khi chuyển sang cách này: kéo secret đang chạy trên VPS về thư mục trên
#   secrets.sh migrate                   MỘT LẦN: chuyển file kiểu cũ (dev.env, dev-fcm.json...) vào folder từng env
#   thêm --dry-run (init, gen-jwt, set-urls, install, pull, migrate): chỉ báo việc sẽ làm
#
# Biến (chỉ để test): SSH, HTPASSWD, POKEPOKE_SECRETS_DIR, SECRETS_REMOTE_DIR, SECRETS_CURRENT_ROOT, SECRETS_SYSTEMCTL,
# SECRETS_CURL, SECRETS_HEALTH_TRIES.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=/dev/null
. "$HERE/../lib/lib-sudo.sh"
DIR=${POKEPOKE_SECRETS_DIR:-$HERE/../../../configs/credentials/pokepoke}
EXAMPLES=$HERE/../../config/env
HTPASSWD=${HTPASSWD:-htpasswd}
MARK=POKEPOKE-SECRETS-V1
VPS_FILES="dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json monitoring.env" # tên trong /etc/pokepoke

usage() {
  sed -n '2,19p' "${BASH_SOURCE[0]}" >&2
  exit 2
}
die() {
  echo "LỖI: $*" >&2
  exit 1
}
py() { python3 -I "$HERE/secrets-env.py" "$@"; }

ensure_dir() {
  mkdir -p "$DIR"/dev "$DIR"/qa "$DIR"/prod
  chmod 700 "$DIR" "$DIR"/dev "$DIR"/qa "$DIR"/prod
}

mac_path() { # mac_path <tên trên VPS>: đường dẫn trong thư mục secret trên Mac
  case "$1" in
    *-fcm.json) echo "${1%-fcm.json}/fcm.json" ;;
    dev.env | qa.env | prod.env) echo "${1%.env}/backend.env" ;;
    *) echo "$1" ;;
  esac
}

old_files() { # file còn nằm kiểu cũ (ngay trong $DIR, tên giống trên VPS)
  local f
  for f in $VPS_FILES; do
    [ "$(mac_path "$f")" = "$f" ] || [ ! -e "$DIR/$f" ] || echo "$f"
  done
}

is_env() { case "$1" in dev | qa | prod) return 0 ;; *) return 1 ;; esac; }

CMD=""
HOST=""
ARGS=""
DRY=0
RESTART=0
FORCE=0
ROTATE=0
PRUNE=0
for a in "$@"; do
  case "$a" in
    --dry-run) DRY=1 ;;
    --restart) RESTART=1 ;;
    --force) FORCE=1 ;;
    --rotate) ROTATE=1 ;;
    --prune) PRUNE=1 ;;
    -*) usage ;;
    *)
      if [ -z "$CMD" ]; then
        CMD=$a
      elif [ -z "$HOST" ] && { [ "$CMD" = install ] || [ "$CMD" = pull ]; }; then
        HOST=$a
      else
        ARGS="$ARGS $a"
      fi
      ;;
  esac
done
# shellcheck disable=SC2086
set -- $ARGS

cmd_init() {
  [ $# -eq 0 ] || usage
  [ "$DRY" = 1 ] || ensure_dir
  local f to
  for f in dev.env qa.env prod.env duckdns.env monitoring.env; do
    to=$(mac_path "$f")
    if [ -e "$DIR/$to" ]; then
      echo "ok: $to đã có, giữ nguyên"
    elif [ "$DRY" = 1 ]; then
      echo "(dry-run) sẽ tạo $to từ file mẫu"
    else
      (umask 077 && cp "$EXAMPLES/$f.example" "$DIR/$to")
      chmod 600 "$DIR/$to"
      echo "change: đã tạo $DIR/$to (điền các chỗ CHANGE_ME)"
    fi
  done
}

env_file() { # env_file <env>: đường dẫn, phải có sẵn
  is_env "$1" || usage
  [ -f "$DIR/$1/backend.env" ] || die "không có $DIR/$1/backend.env (secrets.sh init hoặc pull)"
}

cmd_gen_jwt() {
  [ $# -eq 1 ] || usage
  [ "$ROTATE$PRUNE" != 11 ] || usage
  env_file "$1"
  local mode=new
  [ "$ROTATE" = 0 ] || mode=rotate
  [ "$PRUNE" = 0 ] || mode=prune
  py gen-jwt "$DIR/$1/backend.env" "$mode" "$DRY"
  [ "$DRY" = 1 ] && return 0
  echo "tiếp: secrets.sh install <host> $1 --restart"
  [ "$mode" != rotate ] || echo "LƯU Ý: đợi >= 16 phút sau khi cài (mọi access token cũ hết hạn) rồi mới: secrets.sh gen-jwt $1 --prune"
  [ "$mode" != prune ] || echo "LƯU Ý: chỉ prune khi bản rotate đã cài >= 16 phút trước, nếu không access token đang dùng chết ngay (app tự refresh)."
}

cmd_gen_admin() {
  [ $# -eq 1 ] || usage
  env_file "$1"
  command -v "$HTPASSWD" > /dev/null 2>&1 || die "không thấy htpasswd (macOS có sẵn ở /usr/sbin/htpasswd)"
  local first line
  read_secret "Mật khẩu /admin mới cho $1 (>= 8 ký tự, không hiện khi gõ)"
  first=$REPLY_SECRET
  read_secret "Gõ lại"
  [ "$first" = "$REPLY_SECRET" ] || die "hai lần gõ khác nhau, chưa đổi gì"
  [ "${#first}" -ge 8 ] || die "mật khẩu phải >= 8 ký tự, chưa đổi gì"
  [ "$(printf '%s' "$first" | wc -c)" -le 72 ] || die "bcrypt chỉ dùng 72 byte đầu: chọn mật khẩu ngắn hơn"
  # -i: mật khẩu đọc từ stdin (không lên danh sách tiến trình); -n: in ra stdout; -B -C 12: bcrypt cost 12
  line=$(printf '%s\n' "$first" | "$HTPASSWD" -niBC 12 admin) || die "htpasswd lỗi"
  line=${line#admin:}
  [[ $line == \$2* ]] || die "htpasswd không trả bcrypt"
  printf "'%s'\n" "$line" | py set "$DIR/$1/backend.env" ADMIN_PASSWORD_HASH
  echo "$1/backend.env: đã ghi ADMIN_PASSWORD_HASH. Lưu mật khẩu vào password manager; tiếp: secrets.sh install <host> $1 --restart"
}

cmd_check() {
  [ $# -gt 0 ] || set -- dev qa prod duckdns monitoring
  local i
  for i in "$@"; do is_env "$i" || [ "$i" = duckdns ] || [ "$i" = monitoring ] || usage; done
  [ -d "$DIR" ] || die "không có thư mục $DIR (secrets.sh init hoặc pull)"
  for i in "$DIR" "$DIR"/dev "$DIR"/qa "$DIR"/prod; do [ ! -d "$i" ] || chmod 700 "$i"; done
  py check "$DIR" "$EXAMPLES" "$@"
}

cmd_set_urls() {
  [ $# -gt 0 ] || set -- dev qa prod
  local e
  for e in "$@"; do env_file "$e"; done # đủ file rồi mới sửa file đầu tiên
  for e in "$@"; do
    py set-urls "$DIR/$e/backend.env" "$e" "$DRY"
  done
  [ "$DRY" = 1 ] || echo "tiếp: secrets.sh check, rồi secrets.sh install <host> --restart"
}

# ---------- install ----------
# Chạy trên VPS bằng root. Stdin: (dòng mật khẩu nếu sudo không đọc) MARK, mỗi file một dòng "<tên> <base64>", END.
# File mới ghi tạm NGAY trong /etc/pokepoke (không bao giờ /tmp), chỉ đổi tên khi đã nhận đủ tới END.
read -r -d '' REMOTE_INSTALL <<'REMOTE_EOF' || true
set -euo pipefail
umask 077
mark=$1 dry=$2 dir=$3 restart=$4 systemctl=$5 curl=$6 current_root=$7 tries=$8
shift 8
found=0
while IFS= read -r line; do
  if [ "$line" = "$mark" ]; then found=1; break; fi
done
[ "$found" = 1 ] || { echo "không nhận được dữ liệu" >&2; exit 1; }
trap 'rm -f "$dir"/.new-*' EXIT
root=0
[ "$(id -u)" != 0 ] || root=1
if [ "$dry" != 1 ]; then
  mkdir -p "$dir"
  chmod 700 "$dir"
  if [ "$root" = 1 ]; then chown root:root "$dir"; fi
fi
complete=0
names=""
changed=" "
while read -r name blob; do
  if [ "$name" = END ]; then complete=1; break; fi
  case "$name" in
    dev.env | qa.env | prod.env | dev-fcm.json | qa-fcm.json | prod-fcm.json | monitoring.env) ;;
    *) echo "tên file lạ, dừng" >&2; exit 1 ;;
  esac
  if [ "$dry" = 1 ]; then
    if printf '%s' "$blob" | base64 -d | cmp -s - "$dir/$name"; then echo "  $name: không đổi"; else echo "  $name: sẽ đổi"; fi
  else
    printf '%s' "$blob" | base64 -d > "$dir/.new-$name"
    names="$names $name"
  fi
done
[ "$complete" = 1 ] || { echo "dữ liệu bị cắt giữa chừng, chưa cài gì" >&2; exit 1; }
for name in $names; do
  tmp="$dir/.new-$name"
  chmod 600 "$tmp"
  if [ "$root" = 1 ]; then chown root:root "$tmp"; fi
  if cmp -s "$tmp" "$dir/$name"; then
    echo "  $name: không đổi"
    rm -f "$tmp"
    chmod 600 "$dir/$name"
    if [ "$root" = 1 ]; then chown root:root "$dir/$name"; fi
  else
    mv -f "$tmp" "$dir/$name"
    echo "  $name: đổi"
    env=${name%.env}
    env=${env%-fcm.json}
    changed="$changed$env "
  fi
done
[ "$dry" != 1 ] || exit 0
bad=0
for pair in "$@"; do
  env=${pair%:*}
  port=${pair#*:}
  case "$changed" in *" $env "*) ;; *) continue ;; esac
  if [ "$restart" != 1 ]; then
    echo "  $env có file đổi: chưa restart (dùng --restart, hoặc deploy)"
    continue
  fi
  if [ ! -e "$current_root/$env/current" ]; then
    echo "  $env: chưa deploy bản nào, bỏ qua restart"
    continue
  fi
  "$systemctl" restart "pokepoke-backend@$env" || true
  ok=0
  for ((i = 0; i < tries; i++)); do
    if "$curl" -fsS -o /dev/null --max-time 3 "http://127.0.0.1:$port/health/ready" 2> /dev/null; then ok=1; break; fi
    sleep 2
  done
  if [ "$ok" = 1 ]; then
    echo "  $env: đã restart, /health/ready OK"
  else
    echo "LỖI $env: restart xong nhưng /health/ready không lên. Xem: journalctl -u pokepoke-backend@$env -n 30" >&2
    bad=1
  fi
done
exit "$bad"
REMOTE_EOF

port_of() { # port_of <env>: cổng trong ADDR của file mẫu (check đã ép file thật giống mẫu)
  sed -n 's/^ADDR=.*:\([0-9]*\)$/\1/p' "$EXAMPLES/$1.env.example"
}

payload() { # payload <env...>: dữ liệu cho REMOTE_INSTALL
  local e f
  printf '%s\n' "$MARK"
  for e in "$@"; do
    for f in "$e.env" "$e-fcm.json"; do
      printf '%s %s\n' "$f" "$(base64 < "$DIR/$(mac_path "$f")" | tr -d '\n')"
    done
  done
  # chỉ hai URL VPS cần (HC_MAC_BACKUP_URL ở lại Mac)
  if [ -f "$DIR/monitoring.env" ]; then
    printf 'monitoring.env %s\n' "$({ grep -E '^HC_(BACKUP|VPS_HEALTH)_URL=' "$DIR/monitoring.env" || true; } | base64 | tr -d '\n')"
  fi
  printf 'END\n'
}

cmd_install() {
  [ -n "$HOST" ] || usage
  [ $# -gt 0 ] || set -- dev qa prod
  local e pairs="" args="" a
  for e in "$@"; do
    is_env "$e" || usage
    pairs="$pairs $e:$(port_of "$e")"
  done
  local extra=""
  if [ -f "$DIR/monitoring.env" ]; then
    extra=monitoring
  else
    echo "chú ý: không có monitoring.env, không cài URL giám sát (secrets.sh init)"
  fi
  # shellcheck disable=SC2086
  cmd_check "$@" $extra || die "check đỏ: chưa cài gì lên $HOST"
  # shellcheck disable=SC2086
  for a in "$MARK" "$DRY" "${SECRETS_REMOTE_DIR:-/etc/pokepoke}" "$RESTART" "${SECRETS_SYSTEMCTL:-systemctl}" \
    "${SECRETS_CURL:-curl}" "${SECRETS_CURRENT_ROOT:-/opt/pokepoke}" "${SECRETS_HEALTH_TRIES:-90}" $pairs; do
    args="$args $(printf '%q' "$a")"
  done
  need_sudo_pw "$HOST"
  if [ "$DRY" = 1 ]; then echo "so với $HOST (dry-run, không ghi):"; else echo "cài lên $HOST:"; fi
  payload "$@" | sudo_ssh "$HOST" "bash -c $(printf '%q' "$REMOTE_INSTALL") _$args" \
    || die "cài lên $HOST không xong (mật khẩu sudo sai? xem thông báo ở trên; chạy lại an toàn)"
}

# ---------- pull ----------
read -r -d '' REMOTE_PULL <<'REMOTE_EOF' || true
set -euo pipefail
cd "$1"
for f in dev.env qa.env prod.env dev-fcm.json qa-fcm.json prod-fcm.json monitoring.env; do
  [ -f "$f" ] || continue
  printf '%s %s\n' "$f" "$(base64 < "$f" | tr -d '\n')"
done
echo END
REMOTE_EOF

cmd_pull() {
  [ -n "$HOST" ] && [ $# -eq 0 ] || usage
  local f to existing="" out name blob n=0 complete=0
  for f in $VPS_FILES; do
    to=$(mac_path "$f")
    [ ! -e "$DIR/$to" ] || existing="$existing $to"
  done
  if [ -n "$existing" ] && [ "$FORCE" != 1 ]; then
    die "đã có trong $DIR:$existing. Không ghi đè (thêm --force nếu chắc bản trên $HOST mới là đúng)"
  fi
  if [ "$DRY" = 1 ]; then
    echo "(dry-run) sẽ kéo /etc/pokepoke/*.env và *-fcm.json từ $HOST về $DIR"
    return 0
  fi
  ensure_dir
  need_sudo_pw "$HOST"
  out=$(sudo_ssh "$HOST" "bash -c $(printf '%q' "$REMOTE_PULL") _ $(printf '%q' "${SECRETS_REMOTE_DIR:-/etc/pokepoke}")" < /dev/null) \
    || die "không đọc được từ $HOST (mật khẩu sudo sai?)"
  umask 077
  while read -r name blob; do
    if [ "$name" = END ]; then complete=1; break; fi
    case "$name" in
      dev.env | qa.env | prod.env | dev-fcm.json | qa-fcm.json | prod-fcm.json | monitoring.env) ;;
      *) die "tên file lạ từ $HOST" ;;
    esac
    printf '%s' "$blob" | base64 -d > "$DIR/.pull-$name"
    chmod 600 "$DIR/.pull-$name"
    n=$((n + 1))
  done < <(printf '%s\n' "$out")
  [ "$complete" = 1 ] || { rm -f "$DIR"/.pull-*; die "dữ liệu từ $HOST bị cắt, chưa ghi gì"; }
  for f in "$DIR"/.pull-*; do
    [ -e "$f" ] || continue
    name=${f##*/.pull-}
    # URL của Mac không có trên VPS: giữ lại dòng đang có
    if [ "$name" = monitoring.env ] && [ -f "$DIR/$name" ]; then
      grep '^HC_MAC_BACKUP_URL=' "$DIR/$name" >> "$f" || true
    fi
    to=$(mac_path "$name")
    mv -f "$f" "$DIR/$to"
    echo "  đã kéo về: $to"
  done
  [ "$n" -gt 0 ] || die "$HOST không có file nào trong /etc/pokepoke"
  echo "đã kéo $n file về $DIR (600). Kiểm:"
  cmd_check dev qa prod
}

# ---------- migrate ----------
cmd_migrate() {
  [ $# -eq 0 ] || usage
  local f to files clash=""
  files=$(old_files)
  if [ -z "$files" ]; then
    echo "không có file kiểu cũ trong $DIR, không cần chuyển"
    return 0
  fi
  # kiểm hết rồi mới chuyển file đầu tiên
  for f in $files; do
    to=$(mac_path "$f")
    [ ! -e "$DIR/$to" ] || clash="$clash $f->$to"
  done
  [ -z "$clash" ] || die "file đích đã có, chưa chuyển gì:$clash. Xem hai bản, giữ bản đúng rồi chạy lại"
  [ "$DRY" = 1 ] || ensure_dir
  for f in $files; do
    to=$(mac_path "$f")
    if [ "$DRY" = 1 ]; then
      echo "(dry-run) sẽ chuyển $f -> $to"
    else
      mv -n "$DIR/$f" "$DIR/$to"
      echo "  đã chuyển: $f -> $to"
    fi
  done
  [ "$DRY" = 1 ] || echo "xong. Kiểm: secrets.sh check. Nhớ cập nhật bản cất trong password manager"
}

# Còn file kiểu cũ thì dừng mọi lệnh khác: init sẽ tạo file mẫu trống cạnh secret thật, check / install sẽ báo thiếu file
if [ -n "$CMD" ] && [ "$CMD" != migrate ] && [ -n "$(old_files)" ]; then
  die "$DIR còn file kiểu cũ ($(old_files | tr '\n' ' ')): chạy deploy/scripts/secrets/secrets.sh migrate một lần rồi chạy lại lệnh này"
fi

case "$CMD" in
  init) cmd_init "$@" ;;
  gen-jwt) cmd_gen_jwt "$@" ;;
  gen-admin) cmd_gen_admin "$@" ;;
  check) cmd_check "$@" ;;
  set-urls) cmd_set_urls "$@" ;;
  install) cmd_install "$@" ;;
  migrate) cmd_migrate "$@" ;;
  pull) cmd_pull "$@" ;;
  *) usage ;;
esac
