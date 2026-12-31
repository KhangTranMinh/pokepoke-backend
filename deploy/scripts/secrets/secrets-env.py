#!/usr/bin/env python3
"""Đọc / kiểm / sửa file secret trên Mac cho deploy/scripts/secrets/secrets.sh (gọi bằng `python3 -I`).

KHÔNG BAO GIỜ in giá trị: thông báo chỉ có tên file, tên biến, số dòng và lý do.

  secrets-env.py check <thư mục secret> <thư mục file mẫu> <env|duckdns|monitoring>...
  secrets-env.py gen-jwt <file.env> new|rotate|prune <dry: 0|1>
  secrets-env.py set-urls <file.env> <env> <dry: 0|1>
  secrets-env.py set <file.env> <TÊN BIẾN>        giá trị đọc từ stdin (một dòng)
"""

import base64
import binascii
import datetime
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import tempfile

PLACEHOLDER = "CHANGE_ME"
ENVS = ("dev", "qa", "prod")
# Biến bắt buộc: internal/platform/config đòi (ENV, ADDR, DB_PATH, PUBLIC_IMAGE_BASE_URL, JWT_SIGNING_KEYS),
# cộng GOOGLE_CLIENT_IDS vì smoke.sh đỏ khi thiếu (đăng nhập Google trả 503).
REQUIRED = ("ENV", "ADDR", "DB_PATH", "PUBLIC_IMAGE_BASE_URL", "JWT_SIGNING_KEYS", "GOOGLE_CLIENT_IDS")
# Phải giống file mẫu (Caddy, unit systemd dựa vào): bắt buộc / chỉ khi có.
SAME_AS_EXAMPLE = ("ADDR", "DB_PATH")
SAME_IF_SET = ("IMAGE_DIR", "BACKUP_STATUS_FILE")
KEY_NAME = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
BCRYPT = re.compile(r"^\$2[aby]\$(0[4-9]|[12][0-9]|3[01])\$[./A-Za-z0-9]{53}$")
KID = re.compile(r"^[A-Za-z0-9_-]{1,32}$")
HC_KEYS = ("HC_BACKUP_URL", "HC_VPS_HEALTH_URL", "HC_MAC_BACKUP_URL")
HC_URL = re.compile(
    r"^https://hc-ping\.com/([0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|[A-Za-z0-9_-]{10,}/[A-Za-z0-9_-]+)$"
)
TOPIC = re.compile(r"^[a-zA-Z0-9\-_.~%]+=([0-9]+(h|m|s))+$")


def env_file(secret_dir, env):
    return os.path.join(secret_dir, env, "backend.env")


def label(path):
    """Tên để báo: 'dev/backend.env', không chỉ 'backend.env'."""
    return os.path.join(os.path.basename(os.path.dirname(os.path.abspath(path))), os.path.basename(path))


def parse_env(path):
    """Đọc như EnvironmentFile của systemd. Trả (dict biến, list lỗi)."""
    values, errors = {}, []
    with open(path, encoding="utf-8", errors="replace") as f:
        lines = f.read().split("\n")
    for n, raw in enumerate(lines, 1):
        line = raw.strip()
        if not line or line[0] in "#;":
            continue
        key, sep, value = line.partition("=")
        key, value = key.strip(), value.strip()
        if not sep or not KEY_NAME.match(key):
            errors.append("dòng %d: không có dạng TÊN=giá trị" % n)
            continue
        if value[:1] in ("'", '"'):
            if len(value) < 2 or value[-1] != value[0]:
                errors.append("%s: dấu nháy không khép, hoặc có chữ sau dấu nháy đóng" % key)
                continue
            value = value[1:-1]
        elif re.search(r"(^|\s)#", value):
            errors.append("%s: có comment cuối dòng (systemd tính cả comment vào giá trị): chuyển comment sang dòng riêng" % key)
            continue
        elif value.endswith("\\"):
            errors.append("%s: kết thúc bằng dấu \\" % key)
            continue
        values[key] = value
    return values, errors


def jwt_entries(value):
    """'kid:base64,...' -> list (kid, base64); mục rỗng bỏ qua (như backend)."""
    out = []
    for part in value.split(","):
        part = part.strip()
        if part:
            kid, _, key = part.partition(":")
            out.append((kid.strip(), key.strip()))
    return out


def decode_key(text):
    if not re.match(r"^[A-Za-z0-9+/_-]+={0,2}$", text):
        return None
    text = text.rstrip("=").replace("-", "+").replace("_", "/")
    try:
        return base64.b64decode(text + "=" * (-len(text) % 4), validate=True)
    except (binascii.Error, ValueError):
        return None


def mode_error(path):
    mode = stat.S_IMODE(os.stat(path).st_mode)
    if mode & 0o077:
        return "quyền %o quá rộng (cần 600): chmod 600 '%s'" % (mode, path)
    return None


def env_url(env, *args):
    """Tên miền / URL của env: hỏi env-url.sh (nơi duy nhất khai báo)."""
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "lib", "env-url.sh")
    return subprocess.run([script, env, *args], check=True, capture_output=True, text=True).stdout.strip()


def url_vars(env):
    """Các biến chứa tên miền -> giá trị đúng cho env."""
    url = env_url(env)
    return {"PUBLIC_IMAGE_BASE_URL": url + "/images", "PUBLIC_BASE_URL": url}


def set_urls(path, env, dry):
    name = label(path)
    values, _ = parse_env(path)
    changed = []
    for key, want in url_vars(env).items():
        # PUBLIC_BASE_URL là tùy chọn: chỉ sửa khi đang có
        if key == "PUBLIC_BASE_URL" and key not in values:
            continue
        if values.get(key) == want:
            continue
        if not dry:
            set_var(path, key, want)
        changed.append("%s=%s" % (key, want))
    if not dry:
        os.chmod(path, 0o600)
    if not changed:
        print("%s: URL đã đúng, không đổi" % name)
    else:
        print("%s%s: %s %s" % ("(dry-run) " if dry else "", name, "sẽ đặt" if dry else "đã đặt", ", ".join(changed)))
    return 0


def check_env(secret_dir, example_dir, env, errors):
    path = env_file(secret_dir, env)
    name = label(path)
    example_name = env + ".env.example"
    fname = env + "/fcm.json"
    fcm = os.path.join(secret_dir, env, "fcm.json")

    def err(msg, file=name):
        errors.append("%s: %s" % (file, msg))

    push = False
    project = None
    if not os.path.isfile(path):
        err("không có file")
    else:
        bad = mode_error(path)
        if bad:
            err(bad)
        v, problems = parse_env(path)
        for p in problems:
            err(p)
        for key in REQUIRED:
            if not v.get(key):
                err("%s: thiếu hoặc rỗng" % key)
        for key, value in v.items():
            if PLACEHOLDER in value:
                err("%s: còn giá trị mẫu %s" % (key, PLACEHOLDER))
        v = {k: ("" if PLACEHOLDER in s else s) for k, s in v.items()}
        if v.get("ENV") and v["ENV"] != env:
            err("ENV: không khớp tên folder (cần %s)" % env)
        example, _ = parse_env(os.path.join(example_dir, example_name))
        for key in SAME_AS_EXAMPLE + SAME_IF_SET:
            if v.get(key) and key in example and v[key] != example[key]:
                err("%s: khác file mẫu deploy/config/env/%s" % (key, example_name))
        for key, want in url_vars(env).items():
            if v.get(key) and v[key].rstrip("/") != want:
                err("%s: không đúng tên miền của %s (cần %s): chạy deploy/scripts/secrets/secrets.sh set-urls %s" % (key, env, want, env))
        if v.get("ADMIN_PASSWORD_HASH") and not BCRYPT.match(v["ADMIN_PASSWORD_HASH"]):
            err("ADMIN_PASSWORD_HASH: không phải bcrypt ($2a$ / $2b$ / $2y$, 60 ký tự; dùng gen-admin)")
        if v.get("JWT_SIGNING_KEYS"):
            check_jwt(v["JWT_SIGNING_KEYS"], err)
        for key in ("TRUSTED_PROXY", "SYNC_ENABLED", "SERVE_IMAGES"):
            if v.get(key) and v[key] not in ("true", "false", "1", "0"):
                err("%s: phải là true hoặc false" % key)
        topics = [t.strip() for t in v.get("PUSH_TOPICS", "").split(",") if t.strip()]
        push = bool(topics)
        if any(not TOPIC.match(t) for t in topics):
            err("PUSH_TOPICS: sai dạng topic=chu_kỳ[,...] (vd. random-pokemon-dev=12h)")
        project = v.get("FCM_PROJECT_ID")
        if push and not project:
            err("FCM_PROJECT_ID: bắt buộc khi PUSH_TOPICS khác rỗng")

    # unit systemd luôn LoadCredential file này nên phải có kể cả khi tắt push
    if not os.path.isfile(fcm):
        err("không có file (unit systemd cần nó để khởi động)", fname)
        return
    bad = mode_error(fcm)
    if bad:
        err(bad, fname)
    if push:
        try:
            with open(fcm, encoding="utf-8") as f:
                data = json.load(f)
        except (ValueError, UnicodeError):
            err("không phải JSON hợp lệ", fname)
            return
        if not isinstance(data, dict) or data.get("type") != "service_account":
            err('không phải key service account ("type": "service_account")', fname)
        elif not data.get("private_key") or not data.get("client_email"):
            err("thiếu private_key hoặc client_email", fname)


def check_jwt(value, err):
    entries = jwt_entries(value)
    if not entries:
        err("JWT_SIGNING_KEYS: không có khóa nào")
    seen = set()
    for n, (kid, key) in enumerate(entries, 1):
        if not KID.match(kid) or not key:
            err("JWT_SIGNING_KEYS: mục %d sai dạng kid:base64" % n)
            continue
        if kid in seen:
            err("JWT_SIGNING_KEYS: mục %d trùng kid với mục trước" % n)
        seen.add(kid)
        raw = decode_key(key)
        if raw is None:
            err("JWT_SIGNING_KEYS: mục %d không phải base64" % n)
        elif len(raw) < 32:
            err("JWT_SIGNING_KEYS: mục %d có %d byte, cần ít nhất 32" % (n, len(raw)))


def check_shared_keys(secret_dir, errors):
    """Mỗi env một khóa: token env này không được dùng ở env khác."""
    owner = {}
    for env in ENVS:
        path = env_file(secret_dir, env)
        if not os.path.isfile(path):
            continue
        values, _ = parse_env(path)
        for _, key in jwt_entries(values.get("JWT_SIGNING_KEYS", "")):
            raw = decode_key(key)
            if raw and owner.setdefault(raw, env) != env:
                errors.append("%s/backend.env: JWT_SIGNING_KEYS: trùng khóa với %s/backend.env (mỗi env một khóa)" % (env, owner[raw]))


def check_duckdns(secret_dir, errors):
    name = "duckdns.env"
    path = os.path.join(secret_dir, name)
    if not os.path.isfile(path):
        errors.append("%s: không có file (secrets.sh init)" % name)
        return
    bad = mode_error(path)
    if bad:
        errors.append("%s: %s" % (name, bad))
    v, problems = parse_env(path)
    errors.extend("%s: %s" % (name, p) for p in problems)
    token = v.get("DUCKDNS_TOKEN", "")
    if not token or PLACEHOLDER in token:
        errors.append("%s: DUCKDNS_TOKEN: chưa điền" % name)
    elif not re.match(r"^[A-Za-z0-9-]{16,}$", token):
        errors.append("%s: DUCKDNS_TOKEN: có ký tự lạ hoặc quá ngắn" % name)
    domains = [d.strip() for d in v.get("DUCKDNS_DOMAINS", "").split(",") if d.strip()]
    if not domains or any(not re.match(r"^[a-z0-9-]+$", d) for d in domains):
        errors.append("%s: DUCKDNS_DOMAINS: cần tên con cách nhau bằng dấu phẩy, không có .duckdns.org" % name)
    # dev. / qa. là tên con của prod: chỉ cần tên cha
    parent = env_url("prod", "--host").removesuffix(".duckdns.org")
    if parent not in domains:
        errors.append("%s: DUCKDNS_DOMAINS: thiếu %s" % (name, parent))
    legacy = [d for d in ("pokepoke-" + e for e in ENVS) if d in domains]
    if legacy:
        print("CẢNH BÁO %s: DUCKDNS_DOMAINS: còn tên cũ %s (tên đã xóa trên DuckDNS thì duckdns.sh sẽ nhận KO): bỏ đi"
              % (name, ", ".join(legacy)), file=sys.stderr)


def check_monitoring(secret_dir, errors):
    """Tùy chọn: không có file / biến rỗng chỉ cảnh báo (không ping), đã ghi thì phải đúng dạng."""
    name = "monitoring.env"
    path = os.path.join(secret_dir, name)

    def warn(msg):
        print("CẢNH BÁO %s: %s" % (name, msg), file=sys.stderr)

    if not os.path.isfile(path):
        warn("không có file: sẽ không ping healthchecks.io (secrets.sh init)")
        return
    bad = mode_error(path)
    if bad:
        errors.append("%s: %s" % (name, bad))
    v, problems = parse_env(path)
    errors.extend("%s: %s" % (name, p) for p in problems)
    seen = {}
    for key in HC_KEYS:
        value = v.get(key, "")
        if not value:
            warn("%s trống: không ping check này" % key)
        elif PLACEHOLDER in value:
            errors.append("%s: %s: còn giá trị mẫu %s" % (name, key, PLACEHOLDER))
        elif not HC_URL.match(value):
            errors.append("%s: %s: phải dạng https://hc-ping.com/<uuid> hoặc https://hc-ping.com/<key>/<slug>" % (name, key))
        elif seen.setdefault(value, key) != key:
            errors.append("%s: %s: trùng URL với %s (mỗi check một URL)" % (name, key, seen[value]))


def check(secret_dir, example_dir, items):
    errors = []
    for item in items:
        if item == "duckdns":
            check_duckdns(secret_dir, errors)
        elif item == "monitoring":
            check_monitoring(secret_dir, errors)
        else:
            check_env(secret_dir, example_dir, item, errors)
    if any(i in ENVS for i in items):
        check_shared_keys(secret_dir, errors)
    for e in errors:
        print("LỖI " + e, file=sys.stderr)
    if errors:
        return 1
    print("check OK: " + ", ".join(items))
    return 0


def set_var(path, key, value):
    """Thay (mọi) dòng KEY= bằng một dòng mới tại chỗ dòng đầu tiên; ghi file tạm rồi đổi tên, quyền 600."""
    with open(path, encoding="utf-8", errors="surrogateescape") as f:
        lines = f.read().split("\n")
    if lines and lines[-1] == "":
        lines.pop()
    active = re.compile(r"^\s*" + re.escape(key) + r"\s*=")
    new, done = [], False
    for line in lines:
        if not active.match(line):
            new.append(line)
        elif not done:
            new.append("%s=%s" % (key, value))
            done = True
    if not done:
        new.append("%s=%s" % (key, value))
    fd, tmp = tempfile.mkstemp(dir=os.path.dirname(os.path.abspath(path)), prefix=".tmp-")
    try:
        with os.fdopen(fd, "w", encoding="utf-8", errors="surrogateescape") as f:
            f.write("\n".join(new) + "\n")
        os.chmod(tmp, 0o600)
        os.replace(tmp, path)
    finally:
        if os.path.exists(tmp):
            os.remove(tmp)


def gen_jwt(path, mode, dry):
    name = label(path)
    values, _ = parse_env(path)
    current = values.get("JWT_SIGNING_KEYS", "")
    if PLACEHOLDER in current:
        current = ""
    entries = [p.strip() for p in current.split(",") if p.strip()]
    if mode == "new" and entries:
        print("LỖI %s: đã có khóa (giữ nguyên). Muốn xoay: thêm --rotate" % name, file=sys.stderr)
        return 1
    if mode in ("rotate", "prune") and not entries:
        print("LỖI %s: chưa có JWT_SIGNING_KEYS" % name, file=sys.stderr)
        return 1
    if mode == "prune" and len(entries) == 1:
        print("%s: chỉ có một khóa, giữ nguyên" % name)
        return 0
    if dry:
        print("(dry-run) %s: sẽ %s" % (name, "bỏ mọi khóa trừ khóa đầu" if mode == "prune" else "thêm khóa mới lên đầu"))
        return 0
    if mode == "prune":
        entries = entries[:1]
    else:
        kid = "k" + datetime.datetime.now(datetime.timezone.utc).strftime("%Y%m%d%H%M%S")
        kids = {e.partition(":")[0] for e in entries}
        while kid in kids:
            kid += "x"
        entries.insert(0, kid + ":" + base64.b64encode(secrets.token_bytes(32)).decode("ascii"))
    set_var(path, "JWT_SIGNING_KEYS", ",".join(entries))
    print("%s: %s, hiện có %d khóa" % (name, "đã bỏ khóa cũ" if mode == "prune" else "đã thêm khóa mới", len(entries)))
    return 0


def main(argv):
    if len(argv) >= 4 and argv[0] == "check":
        return check(argv[1], argv[2], argv[3:])
    if len(argv) == 4 and argv[0] == "gen-jwt" and argv[2] in ("new", "rotate", "prune"):
        return gen_jwt(argv[1], argv[2], argv[3] == "1")
    if len(argv) == 4 and argv[0] == "set-urls" and argv[2] in ENVS:
        return set_urls(argv[1], argv[2], argv[3] == "1")
    if len(argv) == 3 and argv[0] == "set":
        set_var(argv[1], argv[2], sys.stdin.readline().rstrip("\n"))
        return 0
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
