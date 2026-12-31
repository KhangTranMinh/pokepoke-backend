#!/usr/bin/env bash
# Cấu hình GitHub cho CI/CD (docs/ops/deploy.md §9a). User chạy trên Mac, một lần; chạy lại an toàn.
#
#   deploy/scripts/ci/github-setup.sh [--dry-run]
#
#   1. nhánh release (tạo từ main nếu chưa có)
#   2. Environment dev (chỉ nhánh main), qa (chỉ release), prod (chỉ release + chủ repo duyệt)
#   3. ruleset release: chỉ qua PR, chỉ merge commit, bắt buộc check release-plan + ci, cấm force push / xóa
#      ruleset main:    như trên, check ci + version-guard
#   4. repo: chỉ cho merge commit, tự xóa branch của PR sau khi merge
# Token: CHỈ GITHUB_TOKEN trong configs/credentials/.env (cần quyền Administration + Contents ghi).
# Mục nào không làm được thì in cách làm trên giao diện web và thoát mã 1.
# Biến (chỉ để test): GH, CRED_ENV.
set -euo pipefail

GH=${GH:-gh}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
CRED_ENV=${CRED_ENV:-$HERE/../../../configs/credentials/.env}
R=${GITHUB_REPO:-KhangTranMinh/pokepoke-backend}
OWNER=${R%%/*}
DRY=0
case "${1:-}" in
  "") ;;
  --dry-run) DRY=1 ;;
  *) echo "usage: $0 [--dry-run]" >&2; exit 2 ;;
esac

token=$(grep '^GITHUB_TOKEN=' "$CRED_ENV" 2> /dev/null | cut -d= -f2- | tr -d "\r\"'") || true
[ -n "$token" ] || { echo "LỖI: không có GITHUB_TOKEN trong $CRED_ENV" >&2; exit 1; }
gh_() { GH_TOKEN=$token GH_HOST=github.com "$GH" "$@"; }

FAILED=0
fallback() { # fallback <việc> <cách làm trên web>
  FAILED=1
  echo "KHÔNG làm được: $1" >&2
  echo "  Làm tay: $2" >&2
}

# write <mô tả> <method> <path> <json>: gọi ghi (bỏ qua khi --dry-run)
write() {
  local desc=$1 method=$2 path=$3 body=$4 err
  if [ "$DRY" = 1 ]; then
    echo "change: (dry-run) $desc [$method $path]"
    return 0
  fi
  if err=$(printf '%s' "$body" | gh_ api --method "$method" "$path" --input - 2>&1 > /dev/null); then
    echo "ok: $desc"
  else
    echo "  GitHub: $(printf '%s' "$err" | head -n 3)" >&2
    return 1
  fi
}

# ---- 1. nhánh release ----
if gh_ api "repos/$R/git/ref/heads/release" > /dev/null 2>&1; then
  echo "ok: nhánh release đã có"
else
  sha=$(gh_ api "repos/$R/git/ref/heads/main" --jq .object.sha) || { echo "LỖI: không đọc được nhánh main (token?)" >&2; exit 1; }
  write "tạo nhánh release từ main" POST "repos/$R/git/refs" "{\"ref\":\"refs/heads/release\",\"sha\":\"$sha\"}" \
    || fallback "tạo nhánh release" "https://github.com/$R/branches > New branch: tên release, nguồn main"
fi

# ---- 2. environments ----
owner_id=$(gh_ api "users/$OWNER" --jq .id) || { echo "LỖI: không tra được id của $OWNER" >&2; exit 1; }
POLICY='"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}'

environment() { # environment <tên> <nhánh> <có duyệt: 0|1>
  local name=$1 branch=$2 body="{$POLICY}" ui
  ui="https://github.com/$R/settings/environments > New environment '$name' > Deployment branches and tags: Selected branches > thêm '$branch'"
  if [ "$3" = 1 ]; then
    body="{\"reviewers\":[{\"type\":\"User\",\"id\":$owner_id}],\"prevent_self_review\":false,$POLICY}"
    ui="$ui; tick Required reviewers > thêm $OWNER; bỏ 'Prevent self-review'"
  fi
  write "environment $name" PUT "repos/$R/environments/$name" "$body" || { fallback "environment $name" "$ui"; return 0; }
  local have
  have=$(gh_ api "repos/$R/environments/$name/deployment-branch-policies" --jq '.branch_policies[].name' 2> /dev/null) || have=""
  if printf '%s\n' "$have" | grep -qxF "$branch"; then
    echo "ok: environment $name chỉ nhánh $branch"
  else
    write "environment $name cho nhánh $branch" POST "repos/$R/environments/$name/deployment-branch-policies" \
      "{\"name\":\"$branch\",\"type\":\"branch\"}" || fallback "giới hạn nhánh của environment $name" "$ui"
  fi
  local extra
  extra=$(printf '%s\n' "$have" | grep -vxF "$branch" | grep . || true)
  [ -z "$extra" ] || echo "CẢNH BÁO: environment $name còn cho phép nhánh khác: $extra (xóa trên web)" >&2
}
environment dev main 0
environment qa release 0
environment prod release 1

# ---- 3. rulesets ----
checks_rule() { # checks_rule <context...>
  local list="" c
  for c in "$@"; do list="$list${list:+,}{\"context\":\"$c\"}"; done
  printf '{"type":"required_status_checks","parameters":{"strict_required_status_checks_policy":false,"required_status_checks":[%s]}}' "$list"
}
ruleset() { # ruleset <tên> <nhánh> <rules json (các phần tử)> <hướng dẫn web>
  local name=$1 branch=$2 rules=$3 ui=$4 id body
  body="{\"name\":\"$name\",\"target\":\"branch\",\"enforcement\":\"active\",\"conditions\":{\"ref_name\":{\"include\":[\"refs/heads/$branch\"],\"exclude\":[]}},\"rules\":[$rules]}"
  id=$(gh_ api "repos/$R/rulesets" --jq ".[] | select(.name == \"$name\") | .id" 2> /dev/null) || id=""
  if [ -n "$id" ]; then
    write "cập nhật ruleset $name" PUT "repos/$R/rulesets/$id" "$body" || fallback "ruleset $name" "$ui"
  else
    write "tạo ruleset $name" POST "repos/$R/rulesets" "$body" || fallback "ruleset $name" "$ui"
  fi
}
PR_RULE='{"type":"pull_request","parameters":{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":false,"require_code_owner_review":false,"require_last_push_approval":false,"required_review_thread_resolution":false,"allowed_merge_methods":["merge"]}}'
UI="https://github.com/$R/settings/rules > New branch ruleset, Enforcement Active"
ruleset "pokepoke-release" release \
  "{\"type\":\"deletion\"},{\"type\":\"non_fast_forward\"},$PR_RULE,$(checks_rule release-plan ci)" \
  "$UI, target 'release': Restrict deletions; Block force pushes; Require a pull request before merging (0 approval, Allowed merge methods: chỉ Merge); Require status checks: release-plan, ci"
ruleset "pokepoke-main" main \
  "{\"type\":\"deletion\"},{\"type\":\"non_fast_forward\"},$PR_RULE,$(checks_rule ci version-guard)" \
  "$UI, target 'main': như pokepoke-release, Require status checks: ci, version-guard"

# ---- 4. cách merge ---- (nhánh release không bị tự xóa: ruleset cấm xóa)
write "repo chỉ cho merge commit, tự xóa branch sau merge" PATCH "repos/$R" \
  '{"allow_merge_commit":true,"allow_squash_merge":false,"allow_rebase_merge":false,"delete_branch_on_merge":true}' \
  || fallback "cách merge" "https://github.com/$R/settings > Pull Requests: chỉ tick Allow merge commits, tick Automatically delete head branches"

if [ "$FAILED" = 1 ]; then
  echo "github-setup: còn mục phải làm tay (xem trên)." >&2
  exit 1
fi
echo "github-setup xong."
