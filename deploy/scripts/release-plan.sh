#!/usr/bin/env bash
# Quy tắc release (docs/ops/deploy.md §9a.1), dùng bởi workflow. Chạy trong git repo có đủ lịch sử + tag.
#
#   release-plan.sh check [<base> <head>]   PR vào release: báo PR bump / PR code; vi phạm -> mã 1
#   release-plan.sh detect                  push vào release: ghi release=true|false + version= (mã 0)
#   release-plan.sh guard-main [<base> <head>]   PR vào main: VERSION bị sửa -> mã 1
#
# Mặc định <base> <head> = HEAD^1 HEAD (commit merge: GitHub dựng sẵn cho pull_request).
# Kết quả còn được ghi vào $GITHUB_OUTPUT và $GITHUB_STEP_SUMMARY nếu có.
# BRANCH_CREATED=true (push tạo nhánh) -> detect không release.
set -euo pipefail
export LC_ALL=C

SEMVER='^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'

usage() {
  echo "usage: $0 check [<base> <head>] | detect | guard-main [<base> <head>]" >&2
  exit 2
}

summary() { if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then echo "$*" >> "$GITHUB_STEP_SUMMARY"; fi; }
output() {
  echo "$1=$2"
  if [ -n "${GITHUB_OUTPUT:-}" ]; then echo "$1=$2" >> "$GITHUB_OUTPUT"; fi
}
notice() {
  echo "::notice::$*"
  summary "$*"
}
reject() {
  echo "::error::$*" >&2
  summary "❌ $*"
  exit 1
}

changed() { git diff --no-renames --name-only "$1" "$2"; }

# semver_gt <a> <b>: a > b (cả hai đã đúng dạng X.Y.Z)
semver_gt() {
  [ "$1" != "$2" ] && [ "$(printf '%s\n%s\n' "$1" "$2" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)" = "$1" ]
}

# latest_tag [tag bỏ qua...]: số lớn nhất trong các tag vX.Y.Z (rỗng nếu chưa có)
latest_tag() {
  local skip="$*" t
  git tag -l 'v*' | while read -r t; do
    case " $skip " in *" $t "*) continue ;; esac
    t=${t#v}
    if [[ "$t" =~ $SEMVER ]]; then echo "$t"; fi
  done | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1
}

# evaluate <base> <head> [tag bỏ qua...] -> đặt KIND=bump|code|invalid, NEW, REASON
evaluate() {
  local base=$1 head=$2 files latest
  shift 2
  files=$(changed "$base" "$head")
  NEW=""
  REASON=""
  if ! printf '%s\n' "$files" | grep -qx VERSION; then
    KIND=code
    return 0
  fi
  KIND=invalid
  if [ "$files" != VERSION ]; then
    REASON="VERSION bị sửa cùng file khác: PR bump chỉ được sửa đúng file VERSION"
    return 0
  fi
  NEW=$(git show "$head:VERSION" 2> /dev/null) || { REASON="file VERSION bị xóa"; return 0; }
  if ! [[ "$NEW" =~ $SEMVER ]]; then
    REASON="VERSION sai định dạng (cần MAJOR.MINOR.PATCH, một dòng, không có 'v')"
    return 0
  fi
  latest=$(latest_tag "$@")
  if [ -n "$latest" ] && ! semver_gt "$NEW" "$latest"; then
    REASON="VERSION $NEW không lớn hơn tag mới nhất v$latest"
    return 0
  fi
  KIND=bump
}

cmd=${1:-}
[ -n "$cmd" ] || usage
shift
BASE=${1:-HEAD^1}
HEAD_REF=${2:-HEAD}

case "$cmd" in
  check)
    evaluate "$BASE" "$HEAD_REF"
    case "$KIND" in
      bump) notice "PR bump: merge sẽ release v$NEW (qa -> duyệt -> prod)" ;;
      code) notice "PR code: merge không deploy" ;;
      *) reject "$REASON" ;;
    esac
    ;;
  guard-main)
    # ngoại lệ duy nhất: lần TẠO file (nhánh đích chưa có VERSION), với nội dung 0.0.0
    if ! git cat-file -e "$BASE:VERSION" 2> /dev/null && [ "$(git show "$HEAD_REF:VERSION" 2> /dev/null)" = 0.0.0 ]; then
      echo "tạo file VERSION (0.0.0)"
      exit 0
    fi
    if changed "$BASE" "$HEAD_REF" | grep -qx VERSION; then
      reject "PR vào main không được sửa VERSION (chỉ đổi bằng PR bump vào release)"
    fi
    echo "VERSION không đổi"
    ;;
  detect)
    none() {
      notice "không phải PR bump, không deploy${1:+ ($1)}"
      output release false
      exit 0
    }
    [ "${BRANCH_CREATED:-false}" != true ] || none "vừa tạo nhánh"
    # commit merge = đúng 2 cha
    git rev-parse --verify -q 'HEAD^2' > /dev/null || none "không phải commit merge"
    ! git rev-parse --verify -q 'HEAD^3' > /dev/null || none "không phải merge 2 nhánh"
    # bỏ qua tag đang trỏ vào chính commit này để "Re-run" sau khi đã tạo tag vẫn release
    here=$(git tag --points-at HEAD | tr '\n' ' ')
    # shellcheck disable=SC2086
    evaluate 'HEAD^1' HEAD $here
    case "$KIND" in
      bump)
        notice "release v$NEW"
        output release true
        output version "v$NEW"
        ;;
      code) none ;;
      *)
        echo "::warning::$REASON"
        none "$REASON"
        ;;
    esac
    ;;
  *) usage ;;
esac
