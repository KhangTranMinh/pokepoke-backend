#!/usr/bin/env bash
# Dựng VPS mới đến khi 3 env chạy: chép file -> bootstrap.sh -> deploy dev/qa/prod cùng version -> smoke. Chạy trên Mac.
#
#   deploy/scripts/provision.sh <deploy-host> [--root-host <host>] [--from <bước>] [--dry-run] [--full-upgrade]
#
#   <deploy-host>      alias SSH của user deploy trên VPS (vd. pokepoke); dùng cho mọi bước sau bootstrap
#   --root-host <h>    VPS TRẮNG mới chỉ vào được bằng root (vd. pokepoke-root): bootstrap chạy bằng root qua host này
#                      (bootstrap tạo user deploy, chép key, rồi khóa đăng nhập root). Không có = chạy bằng deploy + sudo.
#   --from <bước>      bắt đầu từ bước: copy | bootstrap | deploy | smoke (mặc định copy). In sẵn khi lỗi để chạy lại đúng chỗ.
#                      --from bootstrap tự chép lại file trước (bước copy rẻ, đảm bảo bootstrap.sh là bản mới nhất).
#   --to <bước>        dừng SAU bước này (vd. --to bootstrap: dựng máy + kiểm secret nhưng chưa deploy; dùng khi chưa đổi DNS)
#   --dry-run          chạy bootstrap.sh --dry-run (chỉ kiểm), KHÔNG deploy / smoke. Dùng được trên VPS đang chạy: không đổi gì.
#   --skip-dns-check   bỏ qua kiểm 3 tên miền DuckDNS có trỏ đúng IP của host không (chỉ cảnh báo, cần lệnh dig)
#   --full-upgrade     truyền cho bootstrap.sh (apt full-upgrade; nên dùng với VPS trắng)
#
# Dừng ở lỗi đầu tiên, in lệnh chạy lại từ đúng bước đó. Bootstrap thoát mã 3 = thiếu secret: đưa secret lên
# (deploy/scripts/copy-secrets.sh hoặc từ password manager) rồi chạy lại với --from bootstrap.
# Biến (chỉ để test): SSH, SCP, DEPLOY_SH, SMOKE_SH.
set -euo pipefail

SSH=${SSH:-ssh}
SCP=${SCP:-scp}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
DEPLOY_SH=${DEPLOY_SH:-$HERE/deploy.sh}
SMOKE_SH=${SMOKE_SH:-$HERE/smoke.sh}
REMOTE_DIR=.pokepoke-bootstrap # trong $HOME của user ssh (root hoặc deploy), user đó tự xóa được

usage() {
  sed -n '2,19p' "${BASH_SOURCE[0]}" >&2
  exit 2
}

HOST=""
ROOT_HOST=""
FROM=copy
TO=smoke
DRY=0
UPGRADE=""
DNS_CHECK=1
while [ $# -gt 0 ]; do
  case "$1" in
    --root-host) ROOT_HOST=${2:?--root-host cần giá trị}; shift 2 ;;
    --from) FROM=${2:?--from cần giá trị}; shift 2 ;;
    --to) TO=${2:?--to cần giá trị}; shift 2 ;;
    --dry-run) DRY=1; shift ;;
    --skip-dns-check) DNS_CHECK=0; shift ;;
    --full-upgrade) UPGRADE=--full-upgrade; shift ;;
    -h | --help) usage ;;
    -*) echo "tùy chọn lạ: $1" >&2; usage ;;
    *) [ -z "$HOST" ] || usage; HOST=$1; shift ;;
  esac
done
[ -n "$HOST" ] || usage
case "$FROM" in copy | bootstrap | deploy | smoke) ;; *) echo "--from phải là copy | bootstrap | deploy | smoke" >&2; usage ;; esac
case "$TO" in copy | bootstrap | deploy | smoke) ;; *) echo "--to phải là copy | bootstrap | deploy | smoke" >&2; usage ;; esac

BOOT_HOST=${ROOT_HOST:-$HOST}
rerun() { # rerun <bước>: in lệnh chạy lại
  local cmd="deploy/scripts/provision.sh $HOST"
  [ -z "$ROOT_HOST" ] || cmd="$cmd --root-host $ROOT_HOST"
  [ "$DRY" = 0 ] || cmd="$cmd --dry-run"
  echo "  $cmd --from $1" >&2
}
fail() { # fail <bước> <thông điệp>
  echo >&2
  echo "LỖI ở bước '$1': $2" >&2
  echo "Sửa xong, chạy lại từ đúng bước này:" >&2
  rerun "$1"
  exit 1
}

reached() { # reached <bước>: bước này có nằm sau / bằng --from không
  local order="copy bootstrap deploy smoke" s found_from=0
  for s in $order; do
    [ "$s" = "$FROM" ] && found_from=1
    if [ "$s" = "$1" ]; then [ "$found_from" = 1 ]; return; fi
  done
}

stop_after() { # stop_after <bước>: dừng nếu --to là bước này
  if [ "$TO" = "$1" ]; then
    echo "dừng sau bước '$1' (--to $TO)."
    exit 0
  fi
}

cd "$HERE/../.." # gốc repo: deploy.sh cần git, scp dùng đường dẫn tương đối

# ---- 0. kiểm DNS (chỉ cảnh báo) ----
if [ "$DNS_CHECK" = 1 ] && command -v dig > /dev/null; then
  # shellcheck disable=SC2086
  ip=$($SSH -G "$HOST" 2> /dev/null | awk '$1 == "hostname" {print $2}')
  for e in dev qa prod; do
    got=$(dig +short "pokepoke-$e.duckdns.org" | tail -n 1)
    if [ -n "$ip" ] && [ "$got" != "$ip" ]; then
      echo "CẢNH BÁO DNS: pokepoke-$e.duckdns.org -> '${got:-không phân giải}' nhưng $HOST là $ip. Sửa trên duckdns.org (Caddy không lấy được cert nếu DNS sai)." >&2
    fi
  done
fi

# ---- 1. chép file ----
if reached copy || [ "$FROM" = bootstrap ]; then
  echo "== [1/4] chép file lên $BOOT_HOST:~/$REMOTE_DIR"
  # shellcheck disable=SC2086
  $SSH "$BOOT_HOST" "rm -rf $REMOTE_DIR && mkdir -m 700 $REMOTE_DIR" || fail copy "không ssh được vào $BOOT_HOST (kiểm ~/.ssh/config, ssh-keygen -R <ip>)"
  # shellcheck disable=SC2086
  $SCP deploy/scripts/bootstrap.sh deploy/config/caddy/Caddyfile deploy/config/caddy/sites/pokepoke.caddy \
    deploy/config/systemd/pokepoke-backend@.service deploy/scripts/backup-prod.sh \
    deploy/scripts/pokepoke-release deploy/scripts/pokepoke-ci-gate deploy/config/ci/sudoers \
    "$BOOT_HOST:$REMOTE_DIR/" || fail copy "scp lỗi"
  stop_after copy
fi

# ---- 2. bootstrap ----
if reached bootstrap; then
  echo "== [2/4] bootstrap.sh trên $BOOT_HOST$([ "$DRY" = 0 ] || echo " (dry-run)")"
  flags=""
  [ "$DRY" = 0 ] || flags="--dry-run"
  [ -z "$UPGRADE" ] || flags="$flags $UPGRADE"
  if [ -n "$ROOT_HOST" ]; then
    run="bash $REMOTE_DIR/bootstrap.sh $flags"
  else
    run="sudo bash $REMOTE_DIR/bootstrap.sh $flags" # sudo hỏi mật khẩu của deploy (ssh -t để có terminal)
  fi
  set +e
  # shellcheck disable=SC2086
  $SSH -t "$BOOT_HOST" "$run"
  rc=$?
  set -e
  if [ "$rc" = 3 ]; then
    echo >&2
    echo "Bootstrap xong phần hệ thống nhưng THIẾU secret. Đưa secret lên (docs/ops/runbook.md), rồi:" >&2
    # bootstrap đã khóa đăng nhập root: lần chạy lại phải đi bằng user deploy (bỏ --root-host)
    ROOT_HOST=""
    rerun bootstrap
    exit 3
  elif [ "$rc" != 0 ]; then
    fail bootstrap "bootstrap.sh thoát mã $rc (xem dòng LỖI ở trên)"
  fi
  # shellcheck disable=SC2086
  $SSH "$BOOT_HOST" "rm -rf $REMOTE_DIR" || true
  stop_after bootstrap
fi

if [ "$DRY" = 1 ]; then
  echo "dry-run xong: không deploy / smoke."
  exit 0
fi

# ---- 3. deploy dev / qa / prod cùng version ----
if reached deploy; then
  echo "== [3/4] deploy dev -> qa -> prod (cùng version) qua $HOST"
  export SSH_HOST=$HOST
  V=$(git rev-parse --short HEAD)
  "$DEPLOY_SH" dev || fail deploy "deploy dev lỗi"
  "$DEPLOY_SH" qa "$V" || fail deploy "deploy qa lỗi (dev đã xong; chạy lại sẽ build lại dev, vô hại)"
  "$DEPLOY_SH" prod "$V" || fail deploy "deploy prod lỗi"
  stop_after deploy
fi

# ---- 4. smoke ----
if reached smoke; then
  echo "== [4/4] smoke 3 env"
  for e in dev qa prod; do
    "$SMOKE_SH" "https://pokepoke-$e.duckdns.org" || fail smoke "smoke $e đỏ (log: ssh $HOST journalctl -u pokepoke-backend@$e -n 50 --no-pager)"
  done
fi
echo "provision xong: 3 env chạy."
