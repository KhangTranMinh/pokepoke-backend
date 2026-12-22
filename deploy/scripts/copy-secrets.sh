#!/usr/bin/env bash
# Chuyển secret VPS cũ -> VPS mới (khi VPS cũ còn sống). Chạy trên Mac:
#   deploy/scripts/copy-secrets.sh <old-host> <new-host> [--force]
#
# Tương đương: ssh old 'sudo tar -C /etc -cf - pokepoke' | ssh new 'sudo tar -C /etc -xpf -'
#   - dữ liệu chạy qua pipe trong RAM: KHÔNG ghi ra đĩa Mac, KHÔNG ghi file tạm trên hai VPS, KHÔNG in nội dung
#   - -p giữ owner root:root và quyền (600 / 700) như trên VPS cũ
# Vấn đề: sudo trên hai VPS cần mật khẩu, mà stdin của ssh đang bận chở dữ liệu tar nên không gõ được lúc đó.
# Cách giải: script hỏi mật khẩu sudo của mỗi VPS MỘT lần (không hiện khi gõ), giữ trong biến của script
# (không lưu file, không đặt lên dòng lệnh) và gửi nó làm DÒNG ĐẦU của stdin cho `sudo -S`; phần còn lại của stdin là tar.
# Nếu VPS cho sudo không mật khẩu (sudo -n) thì không hỏi.
# Kiểm cuối: in tên file + quyền, và so sha256 hai bên NGAY TRONG script (chỉ in "khớp" / "KHÁC", không in hash).
# Không ghi đè: VPS mới đã có file trong /etc/pokepoke thì dừng, trừ khi --force.
#
# Biến (chỉ để test): SSH (lệnh thay ssh), COPY_SECRETS_ETC (mặc định /etc).
set -euo pipefail

SSH=${SSH:-ssh}
ETC=${COPY_SECRETS_ETC:-/etc}
FORCE=0
HOSTS=""
for a in "$@"; do
  case "$a" in
    --force) FORCE=1 ;;
    -*) echo "usage: $0 <old-host> <new-host> [--force]" >&2; exit 2 ;;
    *) HOSTS="$HOSTS $a" ;;
  esac
done
# shellcheck disable=SC2086
set -- $HOSTS
[ $# -eq 2 ] || { echo "usage: $0 <old-host> <new-host> [--force]" >&2; exit 2; }
OLD=$1
NEW=$2
[ "$OLD" != "$NEW" ] || { echo "old-host và new-host phải khác nhau" >&2; exit 2; }

PW_OLD=""
PW_NEW=""
NOPASS_OLD=0
NOPASS_NEW=0

# ssh_quiet <host> <lệnh>: ssh không tương tác (chỉ dùng key)
# shellcheck disable=SC2086
ssh_q() { $SSH -o BatchMode=yes "$@"; }

ask_password() { # ask_password <host> -> in mật khẩu ra stdout (không echo khi gõ)
  local pw=""
  if [ -t 0 ]; then
    read -rs -p "Mật khẩu sudo trên $1 (không hiện khi gõ): " pw < /dev/tty
    echo >&2
  else
    read -r pw || true
  fi
  printf '%s' "$pw"
}

# feed <mật khẩu>: dòng đầu của stdin cho `sudo -S` (rỗng = sudo không cần mật khẩu: không gửi gì)
feed() { if [ -n "$1" ]; then printf '%s\n' "$1"; fi; }

# sudo_prefix <nopass>: phần mở đầu lệnh sudo trên VPS
sudo_prefix() { if [ "$1" = 1 ]; then echo "sudo -n"; else echo "sudo -S -k -p ''"; fi; }

# rsudo <host> <pw> <nopass> <lệnh sh>: chạy lệnh bằng sudo trên VPS, mật khẩu đi qua stdin
rsudo() {
  local host=$1 pw=$2 nopass=$3 cmd=$4
  # shellcheck disable=SC2086
  feed "$pw" | $SSH -o BatchMode=yes "$host" "$(sudo_prefix "$nopass") sh -c $(printf '%q' "$cmd")"
}

prepare_host() { # prepare_host <host> <varname-pw> <varname-nopass>
  local host=$1 pw=""
  if ssh_q "$host" 'sudo -n true' > /dev/null 2>&1; then
    printf -v "$3" '%s' 1
    echo "sudo trên $host không cần mật khẩu"
    return 0
  fi
  ssh_q "$host" true > /dev/null 2>&1 || { echo "không ssh được vào $host bằng key (kiểm ~/.ssh/config, ssh-keygen -R <ip> nếu đổi máy)" >&2; exit 1; }
  pw=$(ask_password "$host")
  [ -n "$pw" ] || { echo "cần mật khẩu sudo của $host" >&2; exit 1; }
  # kiểm mật khẩu đúng trước khi chở dữ liệu (sai mật khẩu mà đang chở tar thì sudo sẽ ăn mất dữ liệu làm "mật khẩu")
  if ! rsudo "$host" "$pw" 0 true > /dev/null 2>&1; then
    echo "mật khẩu sudo của $host sai (hoặc user không có sudo)" >&2
    exit 1
  fi
  printf -v "$2" '%s' "$pw"
}

prepare_host "$OLD" PW_OLD NOPASS_OLD
prepare_host "$NEW" PW_NEW NOPASS_NEW

LIST_CMD="cd $ETC && stat -c '%a %U:%G %n' pokepoke pokepoke/* 2>/dev/null || stat -f '%Lp %Su:%Sg %N' pokepoke pokepoke/*"
HASH_CMD="cd $ETC/pokepoke && { sha256sum * 2>/dev/null || shasum -a 256 *; }"

old_list=$(rsudo "$OLD" "$PW_OLD" "$NOPASS_OLD" "$LIST_CMD") || { echo "không đọc được $ETC/pokepoke trên $OLD" >&2; exit 1; }
n_old=$(printf '%s\n' "$old_list" | grep -c . || true)
[ "$n_old" -gt 1 ] || { echo "$ETC/pokepoke trên $OLD không có file nào" >&2; exit 1; }
echo "VPS cũ ($OLD) có $((n_old - 1)) file trong $ETC/pokepoke:"
printf '%s\n' "$old_list" | sed 's/^/  /'

existing=$(rsudo "$NEW" "$PW_NEW" "$NOPASS_NEW" "ls $ETC/pokepoke 2>/dev/null | wc -l" || echo 0)
existing=$(printf '%s' "$existing" | tr -d ' ')
if [ "${existing:-0}" != 0 ] && [ "$FORCE" != 1 ]; then
  echo "VPS mới ($NEW) đã có $existing file trong $ETC/pokepoke. Không ghi đè; thêm --force nếu chắc chắn." >&2
  exit 1
fi

echo "chép $OLD -> $NEW qua pipe (không ghi đĩa Mac)..."
OLD_TAR="$(sudo_prefix "$NOPASS_OLD") tar -C $ETC -cf - pokepoke"
NEW_TAR="$(sudo_prefix "$NOPASS_NEW") tar -C $ETC -xpf -"
# shellcheck disable=SC2086
{ feed "$PW_NEW"; feed "$PW_OLD" | $SSH -o BatchMode=yes "$OLD" "$OLD_TAR"; } | $SSH -o BatchMode=yes "$NEW" "$NEW_TAR"

echo "kiểm lại trên VPS mới ($NEW):"
new_list=$(rsudo "$NEW" "$PW_NEW" "$NOPASS_NEW" "$LIST_CMD")
printf '%s\n' "$new_list" | sed 's/^/  /'
[ "$old_list" = "$new_list" ] || { echo "LỖI: tên / quyền / owner khác VPS cũ" >&2; exit 1; }
old_hash=$(rsudo "$OLD" "$PW_OLD" "$NOPASS_OLD" "$HASH_CMD")
new_hash=$(rsudo "$NEW" "$PW_NEW" "$NOPASS_NEW" "$HASH_CMD")
if [ "$old_hash" = "$new_hash" ]; then
  echo "nội dung khớp (so sha256 trong script, không in)."
else
  echo "LỖI: nội dung KHÁC giữa hai VPS" >&2
  exit 1
fi
echo "xong. Tiếp: chạy lại deploy/scripts/provision.sh <host-mới> --from bootstrap (kiểm đủ secret) rồi --from deploy."
