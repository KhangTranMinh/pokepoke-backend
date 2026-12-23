# shellcheck shell=bash
# Dùng chung cho các script trên Mac chạy `sudo` trên VPS (source, không chạy trực tiếp).
#
# Mật khẩu sudo của deploy đi qua STDIN của ssh, là dòng đầu tiên cho `sudo -S`: không nằm trên dòng lệnh, biến môi
# trường, file hay log. `sudo` đọc từng byte tới '\n' nên phần dữ liệu phía sau còn nguyên cho lệnh trên VPS.
# Lệnh trên VPS có đọc stdin thì phải bỏ qua mọi thứ trước dòng đánh dấu của nó (VPS cho sudo không mật khẩu, hoặc
# ssh bằng root, thì dòng mật khẩu không bị sudo đọc).
#
# provision.sh hỏi mật khẩu một lần rồi đưa cho script con qua một file descriptor: POKEPOKE_SUDO_PW_FD=<số fd>.

SSH=${SSH:-ssh}
SUDO_PW=""
SUDO_PW_GIVEN=0 # 1 = đã có mật khẩu (kể cả rỗng), không hỏi nữa

if [ -n "${POKEPOKE_SUDO_PW_FD:-}" ]; then
  IFS= read -r SUDO_PW <&"$POKEPOKE_SUDO_PW_FD" || true
  SUDO_PW_GIVEN=1
  unset POKEPOKE_SUDO_PW_FD
fi

# read_secret <lời nhắc>: đọc một dòng không hiện khi gõ vào biến REPLY_SECRET (không có terminal thì đọc stdin).
read_secret() {
  REPLY_SECRET=""
  if [ -t 0 ]; then
    IFS= read -rs -p "$1: " REPLY_SECRET < /dev/tty
    echo >&2
  else
    IFS= read -r REPLY_SECRET || true
  fi
}

# need_sudo_pw <host>: hỏi mật khẩu sudo một lần nếu chưa có
need_sudo_pw() {
  [ "$SUDO_PW_GIVEN" = 1 ] && return 0
  read_secret "Mật khẩu sudo của deploy trên $1 (không hiện khi gõ)"
  SUDO_PW=$REPLY_SECRET
  SUDO_PW_GIVEN=1
}

# sudo_ssh <host> <lệnh>: chạy `sudo <lệnh>` trên VPS; stdin của hàm được chuyển tiếp sau dòng mật khẩu.
# Gọi với `< /dev/null` khi lệnh không cần dữ liệu.
sudo_ssh() {
  local host=$1 cmd=$2
  # shellcheck disable=SC2086
  {
    printf '%s\n' "$SUDO_PW"
    cat
  } | $SSH -o BatchMode=yes "$host" "sudo -S -k -p '' $cmd"
}
