# Poke Poke Backend — Deploy lên VPS

> Mục tiêu kép: chạy backend ổn định **và** học deploy. Lộ trình đi từ thủ công tới tự động; mỗi bước là một task `Dxx` ở [tasks.md](../tasks.md).
>
> Agent chỉ viết script / config / tài liệu trong `deploy/` và chạy thử ở local. **User** là người SSH vào VPS, tạo secret và chạy deploy.
>
> Người mới: đọc [vps-setup.md](../archive/vps-setup.md) trước. File đó giải thích từng lệnh đã chạy ở D01 (SSH, tường lửa, sudo...), các mục dưới đây dùng lại những khái niệm đó.

## 1. VPS

### 1.1. Đã chọn

| Mục | Giá trị |
|---|---|
| Nhà cung cấp | VPS Việt Nam, dòng "Cheap", 60.500 đ / tháng (gồm VAT), trả theo tháng |
| Cấu hình | KVM, 1 vCPU (Xeon Platinum / EPYC), 1 GB RAM, 20 GB SSD, **1 IPv4 riêng** `221.121.0.96` |
| Hệ điều hành | Ubuntu 24.04 LTS |
| Không có | Backup, snapshot → bù bằng [vps-setup.md §13](../archive/vps-setup.md#13-dựng-lại-từ-đầu-tóm-tắt-lệnh) (dựng lại ~20 phút) + backup DB prod ra ngoài VPS (§9) |
| Đặc biệt | Nhà cung cấp có **tường lửa mạng** trước VPS: thêm cổng mới phải mở ở **cả** trang quản lý lẫn `ufw` ([vps-setup.md §3](../archive/vps-setup.md#3-mở-cổng-80--443-ở-tường-lửa-của-nhà-cung-cấp)) |

Ping trong nước thấp. Kết nối quốc tế (PokeAPI, GitHub, Let's Encrypt, Google) đôi khi chậm: chỉ ảnh hưởng lần sync đầu, sau đó server đã cache.

### 1.2. Yêu cầu khi chọn VPS (dùng lại khi đổi nhà cung cấp)

- **IPv4 public riêng** (không NAT): cần cổng 80 / 443 chuẩn cho HTTPS.
- **KVM** (không LXC / OpenVZ): tường lửa, swap, systemd đầy đủ.
- Ubuntu 24.04 LTS; có nút cài lại hệ điều hành; có console web (đường vào khi lỡ khóa SSH).
- ≥ 1 GB RAM (3 môi trường), ≥ 15 GB disk.
- Kiểm tra sau khi nhận: [vps-setup.md §2](../archive/vps-setup.md#2-kiểm-tra-vps-ngay-sau-khi-nhận).

### 1.3. Phương án dự phòng

Vultr / DigitalOcean, region **Singapore**, gói 1 GB (~$5–6 / tháng, tính theo giờ, có snapshot). Đổi nhà cung cấp (D14): làm theo [runbook.md](runbook.md) (kịch bản A khi VPS cũ còn sống, B khi đã chết): một lệnh `deploy/scripts/setup/provision.sh` dựng máy (`bootstrap.sh`), cài secret từ file trên Mac (`secrets.sh`), trỏ DuckDNS (`duckdns.sh`), deploy và restore DB prod (§9, §9a.3–9a.4). **App không phải sửa gì** vì tên miền không đổi.

## 2. Tên miền (không mua domain)

| Môi trường | Tên miền | Port backend |
|---|---|---|
| dev | `dev.pokepoke-khang.duckdns.org` | 8081 |
| qa | `qa.pokepoke-khang.duckdns.org` | 8082 |
| prod | `pokepoke-khang.duckdns.org` | 8083 |

- DuckDNS: subdomain miễn phí (tối đa 5 / tài khoản), đặt IP một lần (IP VPS tĩnh). Token DuckDNS là bí mật (`duckdns.env`, §9a.4).
- **Chỉ đăng ký một tên `pokepoke-khang`** (D22): DuckDNS trả IP của tên cha cho mọi tên con bên dưới (`dev.pokepoke-khang.duckdns.org` → cùng IP), nên `dev.` / `qa.` không cần đăng ký hay khai trong `DUCKDNS_DOMAINS`; gốc là prod. Caddy lấy chứng chỉ riêng cho từng tên. Mọi script / workflow lấy tên miền từ `deploy/scripts/lib/env-url.sh`; khối Caddy và file env mẫu phải khớp nó (test trong `make deploy-check`).
- Đổi tên miền làm `PUBLIC_BASE_URL` (= claim `iss` của JWT) đổi: token đã cấp hết hiệu lực, user đăng nhập lại.
- **Staging tạm bỏ**: app flavor `stg` gọi backend qa. Thêm sau: tên con `stg.pokepoke-khang` + `env-url.sh` + env file + khối Caddy + port 8084.
- **Vì sao cần HTTPS**: Android chặn HTTP cleartext mặc định (iOS: ATS); web cần HTTPS cho Google Sign-In. Caddy tự lấy cert Let's Encrypt cho từng tên miền qua cổng 80 (HTTP-01).
- **Mất gì so với domain riêng + Cloudflare**: không có CDN cache ảnh ở edge (ảnh đi thẳng từ VPS; client vẫn cache nhờ header `immutable`); IP VPS lộ ra (không có proxy chống DDoS; chấp nhận được với project học); không học phần DNS cho email (SPF / DKIM / DMARC). Mua domain sau này chỉ phải đổi `PUBLIC_BASE_URL`, Caddyfile, base URL của app; không đổi code.
- Dự phòng nếu DuckDNS gián đoạn lâu: `sslip.io` (`dev.pokepoke.221-121-0-96.sslip.io` tự trỏ về IP, không cần tài khoản; nhược điểm: IP nằm trong tên, rủi ro hạn mức Let's Encrypt dùng chung), hoặc mua domain rẻ.

## 3. Lộ trình

| Phase | Task | Học được | Kết quả |
|---|---|---|---|
| 1 | **D01** ✅ | Kiểm tra VPS, SSH key, user thường + sudo, 2 lớp tường lửa, fail2ban, tự vá, swap | VPS an toàn, chỉ mở 22 / 80 / 443 ([vps-setup.md](../archive/vps-setup.md)) |
| 1 | D02 | Reverse proxy, HTTPS tự động, nhiều tên miền trên một máy | 3 tên miền có cert hợp lệ |
| 1 | D03 | systemd (unit template), user hệ thống, env file, `journalctl`, deploy bằng `scp` + symlink, rollback | Backend 3 môi trường chạy thật, tự restart, sống sau reboot |
| 1 | D04 | Google Cloud OAuth (consent screen, client ID) | Đăng nhập Google thật chạy trên dev / qa / prod |
| 1 | D05 | Backup / restore SQLite, cron | DB prod có bản sao ngoài VPS; đã thử restore |
| 1b | D12 | Service account tối thiểu quyền, systemd `LoadCredential` | Backend gửi được FCM ở dev / qa / prod, key không nằm trong env file |
| 1e | D06 | Secret trong env file, xoay khóa ký, deploy đổi hợp đồng API theo thứ tự dev → app → qa → prod | Access token JWT chạy trên 3 env, mỗi env một khóa |
| 2 | D15 | Litestream → Cloudflare R2 | Backup liên tục (mất tối đa vài giây dữ liệu) |
| 1f | D16 | GitHub Actions, nhánh release + semver, SSH forced command, sudoers tối thiểu | Merge `main` → dev tự deploy; bump `VERSION` trên `release` → qa → duyệt → prod; tự rollback khi smoke fail |
| 1f | D21 | Secret quản lý từ file trên Mac, API DuckDNS, provision idempotent | Ubuntu sạch → 3 env chạy bằng một lệnh |
| 1f | D17 | Uptime monitor, dead-man switch, giới hạn log | Biết khi nào server chết và vì sao |
| 2 | D18 | Gửi email qua SMTP (Gmail App Password) | OTP email tới hộp thư thật |
| (tùy chọn) | D19 | Docker / Compose | So sánh với cách systemd |

Thứ tự trong Phase 1: B01 → **D02 → D03** (deploy bản chỉ có `/health` lên cả 3 môi trường: học deploy khi code còn đơn giản) → B02 → **D11** (Caddy chia theo app, vì VPS sắp có app thứ hai) → B03–B07 → D04 → B08–B10 → D05. Chi tiết: [tasks.md](../tasks.md).

## 4. D01: chuẩn bị VPS ✅

Đã xong ngày 2026-12-08. Toàn bộ lệnh + giải thích: [vps-setup.md](../archive/vps-setup.md). Kết quả: đăng nhập `ssh pokepoke` (user `deploy`, chỉ SSH key), root / mật khẩu bị cấm, `ufw` + tường lửa nhà cung cấp chỉ mở 22 / 80 / 443, fail2ban, unattended-upgrades, swap 1 GB, múi giờ UTC.

## 5. Bố cục trên VPS (3 môi trường)

```
/opt/pokepoke/releases/<version>/pokepoke-backend   ← mỗi bản build một thư mục (version = git sha ngắn), dùng chung cho mọi env
/opt/pokepoke/dev/current  -> ../releases/<version> ← symlink: env đang chạy bản nào
/opt/pokepoke/dev/previous -> ../releases/<version> ← bản trước, để rollback
/opt/pokepoke/qa/{current,previous}
/opt/pokepoke/prod/{current,previous}

/etc/pokepoke/dev.env  qa.env  prod.env             ← cấu hình từng env (plan.md §10), root:root 600
/var/lib/pokepoke/<env>/pokepoke.db                  ← SQLite (thư mục pokepoke-<env>:pokepoke-<env> 750)
/var/lib/pokepoke/backup-status.json                 ← trạng thái backup (root 644, §9)
/srv/pokepoke/<env>/images/                          ← ảnh (pokepoke-<env>, 755: Caddy đọc được)
/var/backups/pokepoke/                               ← backup DB prod (§9), root:deploy 750
/var/log/caddy/pokepoke-<env>.access.log              ← log truy cập (có tiền tố app, §7.1)
```

- **Mỗi env một user hệ thống** (D23): `pokepoke-dev`, `pokepoke-qa`, `pokepoke-prod` (không shell, không đăng nhập được, mỗi user một nhóm riêng). Tách khỏi `deploy`: lỡ backend bị chiếm quyền thì kẻ tấn công chỉ có quyền của user env đó (ghi được DB / ảnh của env đó, không sudo, không đọc được env file vì systemd đọc file đó bằng root rồi mới hạ quyền). Tách giữa các env: dev được deploy tự động từ `main`, nên binary dev bị cài mã độc cũng **không đọc / ghi được** DB, ảnh ghi được, secret, bộ nhớ (`/proc/<pid>/environ`) của qa / prod.

| Đường dẫn | Chủ : quyền | Ai đọc |
|---|---|---|
| `/etc/pokepoke/` (`<env>.env`, `<env>-fcm.json`) | root 700, file root:root 600 | chỉ systemd (`EnvironmentFile`, `LoadCredential`: key FCM được đưa riêng cho đúng unit) |
| `/var/lib/pokepoke/<env>/` | `pokepoke-<env>` 750 | chỉ env đó (và root) |
| `/srv/pokepoke/<env>/images/` | `pokepoke-<env>` 755 | ghi: env đó; đọc: mọi người (ảnh công khai, Caddy phục vụ) |
| `/opt/pokepoke/releases/`, `/opt/pokepoke/<env>/` | root 755 | mọi env đọc, không env nào ghi |
| `/var/backups/pokepoke/` | root:deploy 750 | root, `deploy` |

- **Cùng một binary cho mọi env**: build một lần → thư mục `releases/<version>` → trỏ `dev/current` vào → thử → trỏ `qa/current` vào cùng bản đó → ... → `prod`. Bản lên prod chính là bản đã thử ở dev / qa.
- Chuẩn bị một lần (user, trên VPS):

```sh
for env in dev qa prod; do
  sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin pokepoke-$env
  sudo install -d -m 755 -o root -g root /opt/pokepoke/$env
  sudo install -d -m 750 -o pokepoke-$env -g pokepoke-$env /var/lib/pokepoke/$env
  sudo install -d -m 755 -o pokepoke-$env -g pokepoke-$env /srv/pokepoke/$env/images   # D02 đã tạo (root:root): chạy lại để đổi owner
done
sudo install -d -m 755 /opt/pokepoke/releases
sudo install -d -m 700 /etc/pokepoke
sudo install -d -m 750 -o root -g deploy /var/backups/pokepoke   # deploy đọc được để kéo backup về Mac (§9)
# env file + key FCM: không đặt tay; nguồn gốc ở Mac, cài bằng deploy/scripts/secrets/secrets.sh install <host> (§9a.3)
```

## 6. D04: Google Cloud (đăng nhập Google)

Mỗi Firebase project **cũng là một Google Cloud project**, nên cấu hình ngay trong 2 project đã có, không tạo project mới:

| Firebase / Cloud project | Môi trường backend | Package Android cần Android OAuth client |
|---|---|---|
| `pokepoke2026` | dev, qa (và stg của app) | `com.khangtm.pokepoke.dev`, `.qa`, `.stg` (khóa debug, SHA-1 ở `docs/design/build.md` §12.1 của repo app) |
| `pokepoke2026-prod` | prod | `com.khangtm.pokepoke` (SHA-1 khóa release + khóa debug cho `prodDebug`; lên Play thì thêm SHA-1 khóa ký của Google Play) |

Các bước (user làm, mỗi project một lần). Trên console mới, các mục này nằm trong **Google Auth Platform**:

1. **Branding / Audience (OAuth consent screen)**: User type **External**, trạng thái **Testing**, thêm email Google của bạn (và tester) vào **Test users** (≤ 100). Production chỉ cần khi mở cho mọi người (Google yêu cầu trang chủ + privacy policy, có thể host trên GitHub Pages).
2. **Clients → Web application**: nếu đã có "Web client (auto created by Google Service)" thì dùng luôn; chưa có thì tạo mới, không cần redirect URI. **Client ID của Web client** là giá trị cho `GOOGLE_CLIENT_IDS` (backend) và `serverClientId` (app). Không cần client secret.
3. **Clients → Android**: mỗi package + SHA-1 một client. Backend **không** dùng các ID này (ID token do Credential Manager cấp có `aud` = Web client ID), nhưng thiếu thì Google Sign-In trên app báo lỗi khó hiểu.
4. Điền `GOOGLE_CLIENT_IDS` vào `configs/credentials/pokepoke/<env>/backend.env` trên Mac → `deploy/scripts/secrets/secrets.sh install pokepoke <env> --restart` (§9a.3).
5. Kiểm tra: build app flavor `dev` trỏ vào `pokepoke-dev`, đăng nhập Google → `200 authenticated`. Client ID là định danh, **không phải bí mật**.

## 6a. D12: Firebase Cloud Messaging (push, Phase 1b)

Backend gửi push bằng **FCM HTTP v1** (plan.md §8a), cần một service account của mỗi Firebase project:

| Firebase / Cloud project | Backend env | File trên VPS |
|---|---|---|
| `pokepoke2026` | dev, qa | `/etc/pokepoke/dev-fcm.json`, `/etc/pokepoke/qa-fcm.json` (cùng một key, chép thành 2 file) |
| `pokepoke2026-prod` | prod | `/etc/pokepoke/prod-fcm.json` |

Các bước (user làm, mỗi project một lần):

1. Google Cloud Console (đúng project) → **APIs & Services**: kiểm **Firebase Cloud Messaging API** (V1) đang bật.
2. **IAM & Admin → Service accounts** → tạo `fcm-sender`, role **Firebase Cloud Messaging API Admin** (chỉ gửi tin). **Không** dùng `firebase-adminsdk-…` (quyền toàn project, lộ key là mất cả project), không dùng `github-cd`.
3. Tạo key JSON → trên Mac lưu thành `configs/credentials/pokepoke/<env>/fcm.json` (`chmod 600`), xóa file ở `~/Downloads`; cài bằng `deploy/scripts/secrets/secrets.sh install pokepoke <env> --restart` (§9a.3). Bản sao nằm trong password manager cùng cả thư mục (không để trong repo, không để chung chỗ backup DB).
4. Cài unit mới (§8.1 có dòng `LoadCredential`), `sudo systemctl daemon-reload`. **Cả 3 env phải có file** trước khi restart (thiếu file → unit không chạy được).
5. Thêm `FCM_PROJECT_ID`, `PUSH_TOPICS` vào `<env>/backend.env` trên Mac (plan.md §10), `secrets.sh install` → deploy bản có B13 → xem log `journalctl -u pokepoke-backend@<env>` thấy dòng gửi push ở mốc kế tiếp.

**Vì sao `LoadCredential`:** env file và `/etc/pokepoke` là của root (700), user `pokepoke` không đọc được. systemd (chạy bằng root) đọc file key rồi đưa cho process một bản trong thư mục riêng `$CREDENTIALS_DIRECTORY` (chỉ process đó đọc được, không ghi ra đĩa thường). Backend đọc `$CREDENTIALS_DIRECTORY/fcm.json` khi `FCM_CREDENTIALS_FILE` rỗng.

## 6b. D13: dashboard giám sát (Phase 1c)

Không cần tên miền mới: dashboard ở `https://<tên miền của env>/admin` (tên miền: §2; plan.md §8b), Caddy không đổi.

1. Mỗi env một mật khẩu (prod nên là mật khẩu mạnh, lưu password manager). Trên Mac: `deploy/scripts/secrets/secrets.sh gen-admin <env>` (hỏi mật khẩu hai lần, ghi bcrypt vào `ADMIN_PASSWORD_HASH` trong nháy đơn vì hash có `$`; mật khẩu không nằm trong lịch sử shell).
2. `deploy/scripts/secrets/secrets.sh install pokepoke <env> --restart` (§9a.3). `ADMIN_USERNAME` mặc định `admin`.
3. Deploy bản có B14 + B15 lần lượt dev → qa → prod; smoke xanh; mở `/admin`, đăng nhập.

## 6c. D06: khóa ký JWT (Phase 1e)

Backend ký access token bằng HMAC-SHA256 (plan.md §7.1, §10). Không cần Google Cloud hay tên miền mới; Caddy không đổi.

1. **Mỗi env một khóa** (dev, qa, prod khác nhau, để token của env này không dùng được ở env khác). Khóa sinh **trên Mac** vào file secret (D21): `deploy/scripts/secrets/secrets.sh gen-jwt <env>` (`kid` = `k<UTC YYYYMMDDHHMMSS>` + `:` + base64 của 32 byte ngẫu nhiên; không in ra màn hình), rồi `secrets.sh install <host>`. `secrets.sh check` kiểm dạng và khóa không trùng giữa env.
2. Bản sao: cất cả thư mục `configs/credentials/pokepoke/` vào password manager (không để chung chỗ backup DB).
3. Thêm khóa **trước** khi deploy bản có B11 (thiếu `JWT_SIGNING_KEYS` → backend thoát lúc khởi động, smoke đỏ, `deploy.sh` in lệnh rollback).
4. **Thứ tự deploy** (B11 đổi hợp đồng đăng nhập, app cũ sẽ bị đăng xuất): deploy **dev** → tích hợp app flavor `dev` tới khi chạy được → deploy **qa** (app `qa` / `stg`) → **prod** cùng lúc phát hành app prod mới.
5. **Xoay khóa** (định kỳ hoặc nghi lộ): `gen-jwt <env> --rotate` thêm khóa mới **lên đầu** (`JWT_SIGNING_KEYS=kmoi:…,kcu:…`) + `install <host> <env> --restart` → token mới ký bằng khóa mới, token cũ vẫn kiểm được; sau **≥ 16 phút** mới `gen-jwt <env> --prune` + `install --restart`. **Nghi lộ khóa**: rotate rồi prune luôn: access token cũ chết, client tự refresh, không ai bị đăng xuất. Từng bước: [runbook.md §5](runbook.md#5-secret-trên-mac).

## 7. D02: Caddy + HTTPS cho 3 tên miền

Cài Caddy từ kho chính thức (hướng dẫn "Install → Debian, Ubuntu" trên caddyserver.com): Caddy chạy bằng user `caddy`, tự lấy / gia hạn cert, tự chuyển HTTP → HTTPS.

Từ D11, cấu hình Caddy chia hai tầng (để nhiều app dùng chung một Caddy, §7.1). Hướng dẫn từng bước: [install.md](../archive/install.md) (lưu trữ; dựng bằng script: [runbook.md](runbook.md)).

`deploy/config/caddy/Caddyfile` (cài vào `/etc/caddy/Caddyfile`; **repo backend sở hữu file gốc này**):

```caddyfile
# Caddyfile gốc, cài vào /etc/caddy/Caddyfile (docs/ops/deploy.md §7). Repo backend sở hữu file này.
# Mỗi app tự giữ một file /etc/caddy/sites/<app>.caddy (pokepoke: deploy/config/caddy/sites/pokepoke.caddy).
# Khối global (email ACME...) nếu cần thì thêm Ở ĐÂY trên VPS, không commit email vào repo public.

import sites/*.caddy
```

`deploy/config/caddy/sites/pokepoke.caddy` (cài vào `/etc/caddy/sites/pokepoke.caddy`):

```caddyfile
# Poke Poke: Caddy cho 3 môi trường (docs/deploy.md §7).
# Cài vào /etc/caddy/sites/pokepoke.caddy; file gốc /etc/caddy/Caddyfile (deploy/Caddyfile) import thư mục này.
# Snippet là TOÀN CỤC giữa các file import, nên tên snippet có tiền tố app (pokepoke_app) để app khác không đụng tên.
# Email ACME cố ý không đặt ở đây (repo public); xem deploy/install.md nếu muốn thêm.

(pokepoke_app) {
	# {args[0]} = env, {args[1]} = port backend
	encode zstd gzip

	# HSTS: browsers use only HTTPS for this host for 1 year. No includeSubDomains / preload:
	# duckdns.org is not ours, and dev. / qa. set their own header. Removing this later does not undo it in browsers.
	header Strict-Transport-Security "max-age=31536000"

	handle_path /images/* {
		root * /srv/pokepoke/{args[0]}/images
		header Cache-Control "public, max-age=31536000, immutable"
		file_server
	}

	handle {
		reverse_proxy 127.0.0.1:{args[1]}
	}

	# /pay/<mã> là link trang trả tiền (api.md §19.5): ai có mã là trả được thanh toán đó, nên mã không được nằm
	# trong log nào của Caddy. Log lỗi của Caddy (vd. 502) đi vào journald với URI đầy đủ, bộ lọc của `log` dưới
	# đây không áp cho nó; khi có handle_errors thì Caddy không ghi log lỗi nữa. Status trả về giữ nguyên.
	handle_errors {
		respond "" {err.status_code}
	}

	log {
		output file /var/log/caddy/pokepoke-{args[0]}.access.log {
			roll_size 10MiB
			roll_keep 5
		}
		format filter {
			wrap json
			request>uri regexp (?i)/pay(/|%2f)[^?]* /pay/***
			request>headers>Referer delete
			resp_headers>Location regexp (?i)/pay(/|%2f)[^?]* /pay/***
		}
	}
}

dev.pokepoke-khang.duckdns.org {
	import pokepoke_app dev 8081
}

qa.pokepoke-khang.duckdns.org {
	import pokepoke_app qa 8082
}

pokepoke-khang.duckdns.org {
	import pokepoke_app prod 8083
}
```

- Cú pháp tham số snippet (`{args[0]}`) theo Caddy 2.7+; đã kiểm bằng Caddy v2.11.9 (`validate` + `fmt` sạch, cả cây thư mục giả có thêm app thứ hai).
- `import sites/*.caddy` resolve theo thư mục của file đang import (`/etc/caddy`). Glob không khớp file nào chỉ cảnh báo (vẫn hợp lệ, nhưng khi đó Caddy không phục vụ site nào). Hai file khai báo **cùng tên snippet** là lỗi `redeclaration of previously declared snippet`, vì snippet là toàn cục giữa các file được import: do đó mỗi app đặt tên có tiền tố (`pokepoke_app`). Trên VPS chạy `sudo -u caddy caddy validate --config /etc/caddy/Caddyfile` trước khi `sudo systemctl reload caddy`.
- Trước khi có backend: `reverse_proxy` trả `502`, nhưng cert vẫn được cấp → kiểm `curl -I https://dev.pokepoke-khang.duckdns.org` (cert hợp lệ, status 502 là đúng). Thêm tạm `respond /hello "ok"` nếu muốn thấy 200.
- Log access của Caddy không ghi body, và mặc định che header `Authorization`; vẫn kiểm lại một dòng log thật để chắc chắn.
- Mã trang trả tiền `/pay/<mã>` (B35): `format filter` che nó trong log truy cập; `handle_errors` làm Caddy không ghi log lỗi (có URI đầy đủ) vào journald khi backend không trả lời. Đã kiểm bằng Caddy v2.11.4 trên Mac (502, redirect HTTP → HTTPS, `//pay/...`).
- `reload` (không phải `restart`): áp cấu hình mới không ngắt kết nối đang có; cấu hình lỗi thì Caddy giữ cấu hình cũ.
- Xem log: `journalctl -u caddy -f`; lỗi cert thường do cổng 80 bị chặn (kiểm cả hai tường lửa) hoặc DNS chưa trỏ đúng (`dig +short <tên miền>`).

### 7.1. Quy ước nhiều app trên một VPS

VPS 1 GB chạy được vài app nhỏ nếu mỗi app tách bạch và có trần RAM. Hiện có ba app: pokepoke, `hanzi` (repo `KhangTranMinh/hanzi-writing-sheet`, `https://hanzi-khang.duckdns.org`, đã chạy từ 2026-12-08: [vps-setup.md §10c](../archive/vps-setup.md#10c-ứng-dụng-thứ-hai-trên-cùng-vps-hanzi)) và `nuoibolac` (trang riêng tư có mật khẩu, thư mục local `../pokepoke-nuoi-bo-lac`, chưa có repo GitHub; script deploy sẵn sàng từ 2026-12-30, user chạy). Mỗi app tuân theo:

| Mục | Quy ước | pokepoke | hanzi (app thứ hai) | nuoibolac (app thứ ba) |
|---|---|---|---|---|
| User hệ thống | một user riêng, `nologin` | `pokepoke` | `hanzi` | `nuoibolac` |
| Thư mục | `/opt/<app>`, `/etc/<app>`, `/var/lib/<app>`, `/srv/<app>` | `/opt/pokepoke`... | `/opt/hanzi`... | `/opt/nuoibolac`, `/etc/nuoibolac`, `/var/lib/nuoibolac` (không dùng `/srv`) |
| systemd | unit riêng, có `MemoryMax` | `pokepoke-backend@.service` | `hanzi-api.service` (`MemoryMax=64M`) | `nuoibolac.service` (`MemoryMax=64M`) |
| Cổng localhost | dải riêng, chỉ `127.0.0.1` | 8081–8089 | 8091–8099 (đang dùng 8091) | 8101–8109 (đang dùng 8101) |
| Caddy | `/etc/caddy/sites/<app>.caddy`, **do repo của app đó quản lý** | `deploy/config/caddy/sites/pokepoke.caddy` | `/etc/caddy/sites/hanzi.caddy` (repo hanzi) | `/etc/caddy/sites/nuoibolac.caddy` (thư mục app) |
| Log Caddy | `/var/log/caddy/<app>-*.log` | `pokepoke-<env>.access.log` | `hanzi.access.log` | `nuoibolac.access.log` |
| Tên snippet Caddy | có tiền tố app (snippet là toàn cục) | `pokepoke_app` | `hanzi_*` | không dùng snippet |

- **File gốc `/etc/caddy/Caddyfile` thuộc repo backend** (`deploy/config/caddy/Caddyfile`, chỉ có `import sites/*.caddy`); app khác chỉ thả file vào `/etc/caddy/sites/` rồi `caddy validate` + `reload`, không sửa file gốc. Khối global (email ACME...) nếu cần thì sửa trực tiếp trên VPS.
- Mỗi lần thêm / sửa file site: `sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile` rồi `sudo systemctl reload caddy`. Validate lỗi thì dừng, không reload (một file site hỏng làm cả Caddy từ chối cấu hình mới, các site đang chạy vẫn giữ bản cũ).
- **Ngân sách RAM (1 GB + swap 1 GB)**: hệ điều hành ~150–280 MB, Caddy ~30 MB, 3 instance pokepoke × 40–60 MB ≈ 150 MB, mỗi app Go nhỏ thêm ~20–50 MB. Đặt `MemoryMax` cho từng service (pokepoke hiện 200 MB mỗi instance; app nhỏ như hanzi nên 64–100 MB) để một app rò rỉ bị systemd chặn thay vì kéo OOM-killer giết app khác. `MemoryMax` là trần, không phải mức dùng thật: 3 × 200 MB + app khác vẫn có thể vượt RAM nếu **cùng** phình, nhưng chỉ khi nhiều app rò cùng lúc; mức dùng thật (RSS) nên giữ ≲ 600 MB. Theo dõi bằng `free -h`, `systemd-cgtop`. Nếu swap bị dùng liên tục thì cân nhắc nâng gói VPS.

## 8. D03: systemd + deploy tay

### 8.1. Unit template

`deploy/config/systemd/pokepoke-backend@.service` (chép vào `/etc/systemd/system/`). Ký tự `@` biến file thành **template**: `pokepoke-backend@dev` thay `%i` bằng `dev`, nên một file phục vụ cả 3 môi trường.

```ini
[Unit]
Description=Poke Poke backend (%i)
After=network-online.target
Wants=network-online.target

[Service]
# Mỗi env một user (D23): process của env này không đọc / ghi được dữ liệu, secret, bộ nhớ của env khác.
User=pokepoke-%i
Group=pokepoke-%i
EnvironmentFile=/etc/pokepoke/%i.env
LoadCredential=fcm.json:/etc/pokepoke/%i-fcm.json
ExecStart=/opt/pokepoke/%i/current/pokepoke-backend
Restart=on-failure
RestartSec=3
TimeoutStopSec=15
KillSignal=SIGTERM
UMask=0022
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadWritePaths=/var/lib/pokepoke/%i /srv/pokepoke/%i/images
MemoryMax=200M

[Install]
WantedBy=multi-user.target
```

| Dòng | Lý do |
|---|---|
| `After/Wants=network-online.target` | Chờ có mạng mới chạy (job sync gọi PokeAPI ngay khi khởi động) |
| `User/Group=pokepoke-%i` | Không chạy bằng root; mỗi env một user (§5, D23) |
| `EnvironmentFile` | Nạp cấu hình của đúng env |
| `LoadCredential` (từ D12) | Đưa key service account FCM của env vào `$CREDENTIALS_DIRECTORY/fcm.json`, chỉ process này đọc được (§6a). Thiếu file → unit không khởi động |
| `Restart=on-failure`, `RestartSec=3` | Crash thì tự chạy lại sau 3 giây |
| `TimeoutStopSec=15` | Cho graceful shutdown (≤ 10 s) kịp xong trước khi bị kill |
| `KillSignal=SIGTERM` | Tín hiệu dừng là `SIGTERM` (mặc định của systemd, ghi rõ để khớp graceful shutdown của backend) |
| `UMask=0022` | File ảnh tạo ra có quyền 644 → Caddy đọc được |
| `NoNewPrivileges`, `ProtectSystem=strict`, `ProtectHome`, `PrivateTmp` | Sandbox: process không leo quyền được, thấy toàn bộ hệ thống là **chỉ đọc**, không thấy `/home`, có `/tmp` riêng |
| `ReadWritePaths` | Ngoại lệ duy nhất được ghi: DB và ảnh **của chính env đó** (dev không ghi được dữ liệu prod) |
| `MemoryMax=200M` | Một instance rò bộ nhớ không kéo sập cả VPS |

```sh
sudo systemctl daemon-reload                       # nạp file unit mới / đã sửa
sudo systemctl enable --now pokepoke-backend@dev   # chạy ngay + tự chạy khi khởi động
systemctl status pokepoke-backend@dev
journalctl -u pokepoke-backend@dev -f              # xem log trực tiếp
```

Lần đầu bật từng env một (sync lần đầu tốn CPU / RAM, plan.md §12).

### 8.2. Deploy tay

`deploy/scripts/release/deploy.sh <env> [<version>]` chạy **trên Mac**, làm đúng các bước dưới (user chạy). Không có `<version>` thì build bản mới từ commit hiện tại; có thì dùng lại bản đã có trên VPS (đưa bản đã thử ở dev lên qa / prod). Deploy hằng ngày do GitHub Actions làm ([§9a](#9a-phase-1f-deploy-tự-động-d16--dựng-vps-một-lệnh-d21)); deploy tay vẫn dùng khi cần.

Script thực hiện (bản rút gọn; chi tiết trong `deploy/scripts/release/deploy.sh`):

```sh
# 0. VPS phải có /usr/local/bin/pokepoke-release (bootstrap.sh cài); thiếu thì dừng, báo chạy bootstrap trước
# 1. Build trên Mac (cross-compile cho Linux x86-64, không cần Go trên VPS)
VERSION=$(git rev-parse --short HEAD)     # Makefile dùng cùng cách: make build-linux VERSION=$VERSION
make build-linux VERSION=$VERSION         # CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$VERSION"
# 2. Đưa lên VPS
scp dist/pokepoke-backend pokepoke:/tmp/pokepoke-backend-$VERSION
# 3. MỘT phiên ssh -t (nhập mật khẩu sudo một lần)
ssh -t pokepoke "sudo pokepoke-release install $ENV $VERSION /tmp/pokepoke-backend-$VERSION && sudo pokepoke-release activate $ENV $VERSION"
# 4. Kiểm tra
deploy/scripts/release/smoke.sh "$(deploy/scripts/lib/env-url.sh $ENV)"
```

- Chưa commit thì từ chối build (working tree bẩn) trừ khi `ALLOW_DIRTY=1` (version = `<sha>-dirty-<giờ UTC>`). `DRY_RUN=1` chỉ build và in các lệnh `scp` / `ssh`, không đụng VPS. Có `<version>` thì không build, chỉ kiểm bản đó có trên VPS rồi trỏ symlink.
- Smoke fail: script in sẵn lệnh rollback và thoát mã 1 (deploy tay không tự rollback; CI thì có, §9a).
- **Rollback**: `deploy/scripts/release/deploy.sh <env> --rollback`: `pokepoke-release rollback` **hoán đổi** `current` ↔ `previous`, restart, rồi chạy smoke. Hoán đổi (không chỉ sao chép `previous` sang `current`) để bản vừa rollback từ đó vẫn được symlink giữ, không bị dọn và chạy lại lệnh là tiến lên lại. Từ chối khi chưa có `previous` hoặc `current == previous`.
- Smoke (từ B04) kiểm `/health/live`, `/health/ready` (503 `not_ready` tới khi catalog sync lần đầu xong; smoke chờ tới 2 phút, `SMOKE_SYNC_TRIES`) và `GET /v1/pokemon?limit=1` có item. Kiểm ảnh thêm ở B06.
- `ln -sfn`: tạo / thay symlink (`-f` ghi đè, `-n` coi symlink cũ là file chứ không đi vào thư mục nó trỏ tới).
- Dọn bản cũ: giữ 5 thư mục `releases/` gần nhất (script tự xóa phần còn lại, **trừ** bản đang được `current` / `previous` của env nào đó trỏ tới).
- Migration chạy khi backend khởi động. Chỉ viết migration **tương thích ngược** (thêm cột nullable trước, xóa ở bản sau) để rollback binary không vỡ DB.
- Backend cần graceful shutdown: bắt `SIGTERM`, ngừng nhận request, chờ request đang chạy (≤ 10 s), dừng job nền, đóng DB. Restart như vậy chỉ gián đoạn ~1 s.

`deploy/scripts/release/smoke.sh <base-url>` (D03 mới có bước đầu, thử lại tối đa ~30 s vì restart mất ~1 s; các task B04+ thêm dần): `GET /health/live` 200; `/health/ready` 200 (cho phép chờ tối đa vài phút sau lần sync đầu); `GET /v1/pokemon?limit=1` có item với `imageUrl` bắt đầu bằng `<base-url>/images/`; `GET` URL ảnh đó 200; `GET /v1/me` không token → 401. Thoát mã ≠ 0 nếu có bước sai.

Lệnh hữu ích: `systemctl status`, `journalctl -u pokepoke-backend@<env> -f`, `ss -tlnp` (backend chỉ nghe `127.0.0.1`), `htop`, `free -h`, `df -h`, `sudo -u pokepoke-<env> sqlite3 /var/lib/pokepoke/<env>/pokepoke.db '.tables'`.

## 9. D05: backup DB prod (Phase 1)

Chỉ **prod** có dữ liệu user thật cần giữ; dev / qa mất thì thôi. Dữ liệu Pokémon và ảnh không cần backup (tự sync lại).

1. **Trên VPS, mỗi ngày** (`deploy/scripts/vps/backup-prod.sh` → `/usr/local/bin/pokepoke-backup`, cron của root lúc 03:00 UTC):
   ```sh
   sqlite3 /var/lib/pokepoke/prod/pokepoke.db ".backup '/var/backups/pokepoke/prod-$(date +%F).db'"
   gzip -f /var/backups/pokepoke/prod-$(date +%F).db
   chgrp deploy /var/backups/pokepoke/prod-*.db.gz && chmod 640 /var/backups/pokepoke/prod-*.db.gz
   find /var/backups/pokepoke -name 'prod-*.db.gz' -mtime +14 -delete
   ```
   Từ B21, backup xong script ghi thêm `/var/lib/pokepoke/backup-status.json` (`BACKUP_STATUS_FILE`; tên file, kích thước, thời điểm, `integrity: ok`; 0644, ghi tạm rồi `mv`, không có bí mật) để dashboard `/admin` của prod hiện bản backup gần nhất (backend khai cùng đường dẫn trong `prod.env`; user của backend không đọc được `/var/backups/pokepoke`). Backup lỗi thì file giữ nguyên nên dashboard báo cũ.
   `.backup` của SQLite chép nhất quán **trong khi backend vẫn chạy** (chép file `.db` bằng `cp` lúc đang ghi có thể ra bản hỏng, nhất là với WAL). Giữ 14 ngày.
2. **Ra ngoài VPS** (VPS không có backup / snapshot, nên bản nằm trên VPS không đủ): `deploy/scripts/backup/pull-backup.sh` chạy trên Mac, `rsync` thư mục `/var/backups/pokepoke` về `~/pokepoke-backups/`. **Từ D14 chạy tự động mỗi ngày bằng launchd** (`deploy/scripts/backup/launchd-install.sh`; chạy bù khi Mac thức dậy / đăng nhập, báo lỗi bằng thông báo macOS), và script báo lỗi (mã 3) khi bản mới nhất cũ hơn 2 ngày (cron VPS hỏng). Cron + script backup trên VPS do `deploy/scripts/vps/bootstrap.sh` cài. Phase 2 thay bằng Litestream → R2 (D15).
3. **Diễn tập restore** (bắt buộc, ghi vào [runbook.md §3](runbook.md#3-kịch-bản-c-chỉ-restore-db); từ D14 có `deploy/scripts/backup/restore.sh <host> <env> <file>` tự động hóa, có `--undo`): giải nén một bản → `sqlite3 <file> 'PRAGMA integrity_check; SELECT count(*) FROM users;'` → dừng `pokepoke-backend@prod`, thay file DB (owner `pokepoke-<env>`), chạy lại → đăng nhập + xem favourite. Làm thử trên **dev** trước.

## 9a. Phase 1f: deploy tự động (D16) + dựng VPS một lệnh (D21)

Mục tiêu: deploy hằng ngày không gõ lệnh / mật khẩu (D16); dựng VPS mới từ Ubuntu sạch bằng **một lệnh** với secret điền sẵn trong file trên Mac (D21). Deploy tay (`deploy.sh`) và restore vẫn giữ, vẫn hỏi mật khẩu sudo của `deploy`.

### 9a.1. Luồng nhánh và version (D16)

```
PR vào main → merge                 → CI: kiểm tra, build, deploy dev, smoke (lỗi → tự rollback dev)
PR main → release → merge           → CI: chỉ kiểm tra, KHÔNG deploy (gom code chờ release)
PR bump (chỉ sửa VERSION) → release → merge
                                    → CI: tag vX.Y.Z + GitHub Release → deploy qa + smoke
                                    → chờ user Approve (GitHub Environment prod) → deploy prod + smoke
                                    (smoke lỗi ở env nào → tự rollback env đó, workflow đỏ)
```

**File**: workflow `.github/workflows/{ci,pr-checks,deploy-dev,release,redeploy}.yml` + composite action `.github/actions/deploy`; logic nằm trong script có test: `deploy/scripts/ci/release-plan.sh` (quy tắc dưới; `version-guard` và `release-plan` trong `pr-checks.yml`), `deploy/scripts/ci/ci-deploy.sh` (upload → activate → smoke → rollback).

**Quy tắc release (bắt buộc, CI ép):**

1. **Chỉ một PR bump mới deploy qa / prod.** PR bump = PR vào `release` mà diff **chỉ có file `VERSION`**, và `VERSION` mới **lớn hơn** tag `v*` mới nhất (so semver). Branch `bump/vX.Y.Z` tạo từ `release`; tiêu đề PR `Release vX.Y.Z`. Merge PR khác vào `release` không bao giờ deploy.
2. **Không trộn.** PR vào `release` sửa `VERSION` kèm file khác → check đỏ, không merge được. PR vào `main` sửa `VERSION` → check đỏ (`VERSION` chỉ đổi bằng PR bump trên `release`; trên `main` file này đứng yên, không dùng).
3. **Chỉ tăng.** `VERSION` sai định dạng `MAJOR.MINOR.PATCH`, bằng hoặc nhỏ hơn tag mới nhất → check đỏ.
4. **`release` chỉ nhận merge commit** (bảo vệ nhánh: cấm squash / rebase, cấm push thẳng). CI nhận diện PR bump bằng diff giữa cha thứ nhất và commit merge (`git diff --name-only HEAD^1 HEAD` = đúng `VERSION`), không dựa vào message commit hay nhãn.

- **Check `release-plan`** trên mọi PR vào `release` báo trước: "PR bump: merge sẽ release v1.4.0 (qa → duyệt → prod)", "PR code: merge không deploy", hoặc đỏ kèm lý do (vi phạm quy tắc 2 / 3).
- **Tên bản trên VPS** (`/opt/pokepoke/<env>/releases/<tên>`, `-X main.version`): build từ `main` = `<sha>` (như hiện nay); release = `v1.4.0`. Dashboard hiện đúng chuỗi này.
- **Build một lần**: release build một binary từ commit merge của PR bump, đưa lên qa, prod dùng **lại đúng file đó** (artifact của workflow), không build lại.
- **Release đầu tiên**: `VERSION` trong repo bắt đầu là `0.0.0` (chưa có tag). Nhánh `release` tạo từ `main` nên cũng là `0.0.0`; PR bump đầu tiên đặt `1.0.0` (một PR không đổi gì thì không thể là PR bump). Trên `main` file này đứng yên ở `0.0.0` (`version-guard` chỉ cho phép đúng lần tạo file).
- Nhánh `release`, Environment, bảo vệ nhánh (ruleset) và cách merge do `deploy/scripts/ci/github-setup.sh` tạo (user chạy một lần; chạy lại an toàn).

**Cấu hình GitHub hiện tại** (đủ ở đây, không cần mở GitHub; đổi thì sửa script và bảng này cùng lúc):

| Nơi | Nội dung |
|---|---|
| Ruleset `pokepoke-main` (`main`) | Bắt buộc PR (0 approval), check `ci` + `version-guard`; cấm push thẳng, force push, xoá; không có bypass |
| Ruleset `pokepoke-release` (`release`) | Như trên, check `release-plan` + `ci` |
| Ruleset `protect-main` | Bản cũ, đang tắt, không dùng |
| Cách merge | Chỉ **Create a merge commit**; tự xoá branch của PR sau khi merge (`main`, `release` không bị vì ruleset cấm xoá) |

| Workflow | Chạy khi | Làm gì |
|---|---|---|
| `ci.yml` | PR, push `main`, được workflow khác gọi | Bộ kiểm giống `make ci`. ⏸ Đang bỏ qua cho `main` (`CI_SKIP`), vẫn đủ cho `release` |
| `pr-checks.yml` | PR | `version-guard` (vào `main`), `release-plan` (vào `release`) |
| `deploy-dev.yml` | Push `main` | Build → deploy dev → smoke, lỗi thì rollback |
| `release.yml` | Push `release` | Chỉ PR bump: tag → qa → chờ Approve → prod |
| `redeploy.yml` | Chạy tay | Kích hoạt lại bản cũ hoặc rollback một env |

Khác Android / iOS một điểm: PR không bắt buộc cập nhật theo `main` trước khi merge (strict tắt), vì `main` được deploy dev và smoke lại sau mỗi lần merge.

- Chạy lại một lần release đã tạo tag (vd. qa lỗi mạng): **Re-run** trên Actions vẫn release (tag trỏ đúng commit đó được bỏ qua khi so). Muốn đổi code thì bump version mới.
- **Chạy tay** (`workflow_dispatch`): deploy lại một bản **đã có trên VPS** lên một env, hoặc rollback một env. prod vẫn phải Approve.
- Concurrency: mỗi env một hàng đợi, không hai deploy cùng env chạy song song.

### 9a.2. Quyền cho CI trên VPS (D16)

CI không gõ được mật khẩu sudo, nhưng không cấp sudo rộng. Thiết kế:

- User hệ thống **`ci-deploy`**: không mật khẩu, không có trong nhóm `sudo`, shell `/bin/sh` (forced command cần shell). `/home/ci-deploy` và `.ssh` thuộc root; chỉ `/home/ci-deploy/incoming` (700) là của nó. Mỗi env một khóa SSH ed25519 riêng. `.ssh/authorized_keys` (root:root 644) gắn mỗi khóa với đúng một env:
  ```
  command="/usr/local/bin/pokepoke-ci-gate prod",restrict ssh-ed25519 AAAA… pokepoke-ci-prod
  ```
  `restrict` = không shell, không pty, không forward. Repo chỉ có mẫu `deploy/config/ci/authorized_keys.template`; khóa sinh và cài bằng `deploy/scripts/ci/ci-keys.sh` (khóa riêng ở `configs/credentials/pokepoke/ci/` trên Mac + secret của Environment).
- **`pokepoke-ci-gate <env>`** (`deploy/scripts/vps/pokepoke-ci-gate`): đọc `SSH_ORIGINAL_COMMAND`, chỉ nhận `upload <version>` (binary qua stdin, ≤ 100 MiB, vào `incoming/` rồi install ngay), `activate <version>`, `rollback`, `status`; kiểm `<version>` theo regex; mọi thứ khác → từ chối + syslog. Env lấy từ tham số của `authorized_keys`, **không** từ lệnh. Khóa dev chỉ upload được tên `<sha>`, khóa qa / prod chỉ upload được tên `vX.Y.Z`.
- **`pokepoke-release install|activate|rollback|status <env> …`** (`deploy/scripts/vps/pokepoke-release`, root): phần chạy trên VPS của một lần deploy. `install` chỉ nhận file trong `incoming/` (hoặc `/tmp/pokepoke-backend-<version>` khi người gọi không phải `ci-deploy`), phải là ELF x86-64 ≤ 100 MiB. `releases/` dùng chung 3 env nên **qua đường CI, bản đã có là bất biến** (khác nội dung → từ chối). Giữ 5 bản + bản đang được `current` / `previous` trỏ tới. `flock` để hai deploy không giẫm nhau.
- `/etc/sudoers.d/pokepoke-ci` (`deploy/config/ci/sudoers`): `ci-deploy ALL=(root) NOPASSWD: /usr/local/bin/pokepoke-release`, kiểm `visudo -cf` trước khi cài. **`deploy.sh` cũng gọi `pokepoke-release`** (qua `sudo`, có mật khẩu) để chỉ có một đường deploy.
- Smoke chạy **từ runner** qua HTTPS (`deploy/scripts/release/smoke.sh`), lỗi → `rollback` qua gate → smoke lại, workflow đỏ.
- GitHub: Environment `dev` (chỉ nhánh `main`), `qa` và `prod` (chỉ nhánh `release`; `prod` cần user duyệt). Secret mỗi Environment: `CI_SSH_KEY`, `SSH_KNOWN_HOSTS` (khóa host ghim cứng). Biến repo `SSH_HOST` (IP); chưa có biến này thì `deploy-dev.yml` chỉ build, bỏ qua deploy. Workflow deploy chỉ chạy trên `push` / chạy tay (PR từ fork không có secret). Action bên thứ ba ghim theo commit SHA.
- `bootstrap.sh` cài user, 2 script, sudoers, thư mục; **không** cài `authorized_keys` (việc của `ci-keys.sh`).

**Tách user theo env (D23)**: mỗi env chạy bằng `pokepoke-<env>` (§5), nên khóa CI dev đưa được binary độc lên dev thì code ấy cũng không đọc được dữ liệu / secret của qa, prod. VPS đang chạy chung user `pokepoke` được `bootstrap.sh` chuyển lần lượt dev → qa → prod: env chưa tới lượt giữ user cũ bằng drop-in tạm `10-legacy-user.conf`; mỗi env: stop → `chown -R` → bỏ drop-in → start → chờ `active` + đúng user + `/health/ready` 200; lỗi thì tự trả env đó về `pokepoke` và dừng (runbook §9). User `pokepoke` cũ được giữ, xóa sau được.

**Giới hạn còn lại**: ba env vẫn chung máy và loopback. Code độc ở dev gọi được API của env khác qua `127.0.0.1` (như người ngoài), giành được cổng của env khác trong lúc env đó đang restart, hoặc ngốn CPU / đĩa (RAM đã có `MemoryMax`). Cần tách hơn nữa thì dùng máy riêng cho prod.

### 9a.3. Secret từ file trên Mac (D21)

- **Nguồn gốc của secret là thư mục trên Mac** `configs/credentials/pokepoke/` (đã gitignore, quyền 700 / file 600): mỗi env một folder `dev/`, `qa/`, `prod/` chứa `backend.env` + `fcm.json`; dùng chung: `duckdns.env`, `monitoring.env` (tùy chọn, D17, §9a.5), `ci/`. Trên VPS tên vẫn là `/etc/pokepoke/<env>.env`, `<env>-fcm.json` (`secrets.sh` đổi tên khi `install` / `pull`). Không có folder `stg`: app `stg` dùng backend qa. Repo chỉ có mẫu: `deploy/config/env/<env>.env.example` (đã có) và `deploy/config/env/duckdns.env.example`. Một bản thư mục cất trong password manager; Mac nên bật FileVault.
- `deploy/scripts/secrets/secrets.sh` (logic đọc / kiểm / sửa file ở `secrets-env.py`, gọi `python3 -I`):
  - `init`: chép mẫu sang thư mục trên (không ghi đè file đã có). Mẫu env đánh dấu chỗ phải điền bằng `CHANGE_ME`; comment luôn ở dòng riêng (systemd tính cả comment cuối dòng vào giá trị).
  - `gen-jwt <env>`: sinh khóa (`kid` theo giờ UTC, 32 byte) vào `JWT_SIGNING_KEYS`, từ chối nếu đã có; `--rotate` thêm khóa mới lên đầu; `--prune` chỉ giữ khóa đầu. `gen-admin <env>`: hỏi mật khẩu 2 lần (≥ 8 ký tự), bcrypt cost 12 bằng `htpasswd -niBC 12` (mật khẩu qua stdin), ghi trong nháy đơn.
  - `check [env...] [duckdns]`: đủ biến bắt buộc (của `internal/platform/config`, thêm `GOOGLE_CLIENT_IDS` vì smoke cần), không còn `CHANGE_ME`, `ENV` khớp tên folder, `ADDR` / `DB_PATH` giống file mẫu, bcrypt, khóa JWT base64 ≥ 32 byte, `kid` không trùng, hai env không chung khóa, không comment cuối dòng, quyền file không cho group / other; `<env>/fcm.json` phải có (unit systemd luôn `LoadCredential`), khi bật push phải là JSON `service_account`; `PUBLIC_IMAGE_BASE_URL` / `PUBLIC_BASE_URL` đúng tên miền của env (`env-url.sh`); `duckdns.env` đủ token + tên cha `pokepoke-khang` (tên cũ `pokepoke-<env>` chỉ cảnh báo). Chỉ in tên file / biến / lý do.
  - `install <host> [env...] [--restart] [--dry-run]`: `check` (chỉ các env được chọn) rồi **một phiên ssh**: stdin = dòng mật khẩu cho `sudo -S`, dòng đánh dấu, mỗi file một dòng `<tên> <base64>`, `END`. Script trên VPS bỏ mọi thứ trước dòng đánh dấu (nên sudo không mật khẩu cũng không lẫn), ghi file tạm trong `/etc/pokepoke/`, chỉ `mv` khi đã nhận đủ `END`, so bằng `cmp` (tương đương so sha256, không in nội dung), in `đổi` / `không đổi`. `--restart` restart env có file đổi (đã deploy) và chờ `http://127.0.0.1:<port>/health/ready` ngay trên VPS.
  - `set-urls [env...] [--dry-run]`: sửa tại chỗ `PUBLIC_IMAGE_BASE_URL` (và `PUBLIC_BASE_URL` nếu đang có) theo `env-url.sh`; không đụng / không in biến khác.
  - `pull <host> [--force]`: **một lần** khi chuyển sang cách mới, kéo secret đang chạy về thư mục trên Mac (không in ra terminal), để giữ khóa JWT / mật khẩu admin hiện có; xong tự `check` 3 env.
  - `migrate [--dry-run]`: **một lần**, chuyển file kiểu cũ (`dev.env`, `dev-fcm.json`... nằm cùng một chỗ) vào folder từng env; không ghi đè. Còn file kiểu cũ thì mọi lệnh khác dừng và nhắc chạy lệnh này.
- `jwt-key.sh` và `copy-secrets.sh` đã bỏ.

### 9a.4. DuckDNS và provision một lệnh (D21)

- `duckdns.env`: `DUCKDNS_TOKEN`, `DUCKDNS_DOMAINS` (mọi tên miền trỏ về VPS này, **gồm cả app khác** như `hanzi-khang`, `nuoibolac`). `deploy/scripts/setup/duckdns.sh <ip>`: gọi API update (URL chứa token đưa vào `curl -K -` qua stdin), đòi body `OK`, rồi chờ `8.8.8.8` và `1.1.1.1` trả đúng IP cho mọi tên (tối đa 10 phút).
- Tạo VPS: Ubuntu LTS bình thường, chỉ chọn SSH key của user trong form của nhà cung cấp (để root vào được bằng key). Không cloud-init, không image riêng.
- `deploy/scripts/setup/provision.sh <ip|alias> [--root-host H] [--restore <file.db.gz>] [--from <bước>] [--to <bước>] [--dry-run] [--full-upgrade] [--identity <key>]`. Với IP: user `deploy@<ip>`, máy trắng bootstrap bằng `root@<ip>`, khóa mặc định `~/.ssh/pokepoke_vps`, `StrictHostKeyChecking=accept-new`. Các bước:
  1. `preflight`: `secrets.sh check`, công cụ, khóa CI đã có, đang ở `main` sạch, `git fetch --tags`;
  2. `bootstrap`: chép file + `bootstrap.sh` (máy trắng: `--password-stdin` đặt mật khẩu `deploy`); thiếu secret (mã 3) thì đi tiếp;
  3. `secrets`: `secrets.sh install --restart`;
  4. `ci-keys`: `ci-keys.sh --install-only` (không sinh khóa mới);
  5. `dns`: `duckdns.sh <ip>`;
  6. `certs`: chờ 3 tên miền (`env-url.sh`) có chứng chỉ hợp lệ (`curl --resolve` đúng IP; 502 cũng được vì chưa deploy); sau vài lần chưa được thì restart Caddy một lần;
  7. `deploy`: dev = HEAD của `main` (`<sha>`), qa = `deploy.sh qa --ref <tag vX.Y.Z mới nhất>` (build trong git worktree tạm; VPS đã có bản đó thì dùng lại, không build đè), prod dùng lại bản của qa; smoke gọi thẳng IP mới (`SMOKE_RESOLVE_IP`);
  8. `restore` (chỉ với `--restore`): `restore.sh prod` (bắt gõ lại `prod`);
  9. `github`: `ci-keys.sh --github-host` đặt secret `SSH_KNOWN_HOSTS` (3 Environment) + biến `SSH_HOST` bằng `gh` + token trong `configs/credentials/.env`; `gh` lỗi (vd. 403) thì ghi `github-manual.txt`, mở bằng TextEdit, cảnh báo, không dừng.
- Mật khẩu sudo hỏi **một lần** (máy trắng: đặt mới, gõ 2 lần), chuyển cho script con qua file descriptor (`POKEPOKE_SUDO_PW_FD`, `lib-sudo.sh`).
- Chạy lại an toàn; lỗi ở bước nào thì sửa rồi chạy lại (`--from <bước>`).

### 9a.5. D17: giám sát

Không tự viết bot: hai dịch vụ ngoài (free) gửi cảnh báo bằng tích hợp email / Telegram sẵn có của họ. Cài đặt từng bước, ý nghĩa từng cảnh báo: [runbook.md §8](runbook.md#8-giám-sát).

| Ai canh | Canh gì | Cách |
|---|---|---|
| **UptimeRobot** (ngoài VPS) | prod còn trả lời từ Internet | monitor keyword `https://pokepoke-khang.duckdns.org/health/ready`, 5 phút / lần (cấu hình trên web, không có code) |
| healthchecks.io `backup` | backup DB prod mỗi ngày | `backup-prod.sh` ping `/start`, success, `/fail` (kèm tên bước lỗi). Period 1 ngày, grace 2 giờ |
| healthchecks.io `vps-health` | đĩa `/` > 80%, swap > 50%, cert TLS còn < 14 ngày (3 tên miền), `/var/run/reboot-required`, `pokepoke-backend@{dev,qa,prod}` không active, `/health/ready` từng env | `deploy/scripts/vps/vps-health.sh` (cài thành `/usr/local/bin/pokepoke-vps-health`), systemd timer 15 phút, `DynamicUser` (không root). Period 15 phút, grace 30 phút |
| healthchecks.io `mac-backup` | Mac còn kéo được backup về | `pull-backup.sh` (launchd) ping success / `/fail`. Period 1 ngày, grace 1 ngày |

healthchecks.io là **dead-man switch**: báo khi nhận `/fail`, và cả khi **không** nhận ping đúng hạn (VPS chết, cron ngừng, Mac tắt lâu).

- **URL ping là bí mật**: trên Mac ở `configs/credentials/pokepoke/monitoring.env` (`HC_BACKUP_URL`, `HC_VPS_HEALTH_URL`, `HC_MAC_BACKUP_URL`; mẫu `deploy/config/env/monitoring.env.example`); `secrets.sh install` cài hai URL đầu lên `/etc/pokepoke/monitoring.env` (root 600). File / biến không có thì job vẫn chạy, chỉ không ping.
- Ping bằng `curl -fsS -m 10 --retry 3`, URL đưa qua stdin (`-K -`) nên không lên danh sách tiến trình; ping lỗi không làm job chính lỗi (`deploy/scripts/lib/lib-ping.sh`).
- **journald**: `bootstrap.sh` đặt `/etc/systemd/journald.conf.d/pokepoke.conf` (`SystemMaxUse=200M`). Log backend có `requestId` để tra lỗi khi client báo.

## 10. Phase 2

### 10.1. D15: Litestream

- Litestream chạy như service riêng, đọc WAL và đẩy liên tục lên Cloudflare R2 (10 GB free) qua API S3. Mất tối đa vài giây dữ liệu nếu VPS chết.
- `deploy/config/litestream.yml`: `dbs: - path: /var/lib/pokepoke/prod/pokepoke.db; replicas: - type: s3, bucket, endpoint R2, retention 168h`. Credential R2 trong env file riêng của Litestream (600).
- Diễn tập restore: `litestream restore -o /tmp/restore.db s3://...` → chạy backend trỏ vào file đó → đăng nhập + xem favourite.
- `DATA_KEY` / `OTP_KEY` lưu riêng trong password manager: mất `DATA_KEY` thì không giải mã được secret 2FA.

### 10.2. D16: CI/CD

Chuyển lên Phase 1f: xem [§9a](#9a-phase-1f-deploy-tự-động-d16--dựng-vps-một-lệnh-d21).

### 10.3. D17: giám sát

Chuyển lên Phase 1f: xem [§9a.5](#9a5-d17-giám-sát).

### 10.4. D18: email (SMTP)

- Tạo Gmail riêng cho project → bật 2-Step Verification → tạo App Password → `SMTP_*` (plan.md §10). Giới hạn ~500 email / ngày; người nhận thấy địa chỉ `@gmail.com`.
- Kiểm tra VPS gửi được ra cổng 587: `curl -v telnet://smtp.gmail.com:587` (tường lửa chiều ra của nhà cung cấp có thể chặn; nếu chặn, mở ở trang quản lý).
- Gửi thử tới Gmail / Outlook, kiểm tra không vào spam.

### 10.5. D19 (tùy chọn): Docker

Đóng gói cùng stack (image `scratch` / `distroless` chỉ chứa binary Go, ~15 MB) + Compose có Caddy. Lưu ý: Docker publish cổng **bỏ qua `ufw`** → luôn publish vào `127.0.0.1`. So sánh RAM / độ phức tạp với systemd, rồi chọn giữ cách nào; ghi vào decisions.

## 11. Checklist bảo mật

- [x] SSH chỉ bằng key, không cho root login, fail2ban bật (D01).
- [x] Chỉ mở 22 / 80 / 443 ở **cả** tường lửa nhà cung cấp và `ufw` (D01).
- [x] `unattended-upgrades` bật (D01).
- [x] Backend chỉ listen `127.0.0.1` (`ss -tlnp`), chạy bằng user riêng từng env `pokepoke-<env>` không shell, systemd sandbox (D03, D23).
- [x] Env file `/etc/pokepoke/*.env` root:root 600; không commit, không ghi log. Secret Phase 2 thêm vào password manager.
- [x] HTTPS hợp lệ cho 3 tên miền (D02); bật HSTS sau khi chắc chắn HTTPS ổn (HSTS 1 năm, không `includeSubDomains` / `preload`, 2026-12-15).
- [x] Backup prod có bản ngoài VPS và **đã thử restore** (D05).
- [x] (1b) Key FCM: service account `fcm-sender` chỉ có role gửi tin; file `/etc/pokepoke/<env>-fcm.json` root:root 600, nạp bằng `LoadCredential`, không nằm trong env file / repo / log (D12).
- [x] (1c) `ADMIN_PASSWORD_HASH` mỗi env khác nhau, prod là mật khẩu mạnh; chưa đăng nhập thì `/admin*` không lộ dữ liệu (smoke kiểm) (D13).
- [ ] (P2) App Password Gmail chỉ trong env file; Gmail của project bật 2-Step Verification.
