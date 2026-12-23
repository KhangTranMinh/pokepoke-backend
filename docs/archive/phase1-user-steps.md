> **Lưu trữ lịch sử, không còn dùng; xem [docs/ops/runbook.md](../ops/runbook.md).** Đường dẫn file trong nội dung là bố cục cũ.

# Phase 1 — việc user chạy tay (B05 → D05)

> Tạo trong chế độ batch (CLAUDE.md). Mỗi task thêm bước của mình **vào cuối** file này, theo đúng thứ tự cần chạy.
> Nhãn: **[MAC]** terminal trên Mac (kể cả lệnh tự `ssh` vào VPS), **[VPS]** sau khi `ssh pokepoke`, **[TRÌNH DUYỆT]** thao tác trên web (Google Cloud console...).
> Lỗi ở bước nào thì **dừng** và báo lại; đừng chạy tiếp. Không cần copy output: báo "xong" để agent tự kiểm tra (chỉ đọc).

## 0. Trước khi bắt đầu

- [MAC] PR Phase 1 đã được merge vào `main` (merge commit hoặc rebase, không squash).

```sh
# [MAC] lấy main mới nhất
cd /Users/khang.tm/qualgo-macbook/other-projects/pokepoke-backend
git switch main && git pull --ff-only
```

## B05: detail + warmup

Không có việc nào cho user: không có biến env mới, không cần deploy riêng (deploy một lần ở mục cuối file). Sau khi deploy, warmup chạy nền khoảng 5–15 phút; trong lúc đó `types` ở list có thể còn rỗng, đó là bình thường.

## B06: cache ảnh (biến env mới `IMAGE_DIR`)

Làm **trước** lần deploy ở mục cuối file. Không có `IMAGE_DIR` backend vẫn chạy nhưng không tải ảnh (mọi URL ảnh là placeholder).

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] thêm IMAGE_DIR cho từng env nếu chưa có (không in nội dung env file)
for env in dev qa prod; do
  sudo grep -q '^IMAGE_DIR=' /etc/pokepoke/$env.env || echo "IMAGE_DIR=/srv/pokepoke/$env/images" | sudo tee -a /etc/pokepoke/$env.env > /dev/null
done
# [VPS] kiểm mỗi env có đúng 1 dòng IMAGE_DIR (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^IMAGE_DIR=' /etc/pokepoke/$env.env; done
# [VPS] PUBLIC_IMAGE_BASE_URL (bắt buộc từ B04): thêm nếu thiếu, mỗi env một URL riêng
for env in dev qa prod; do
  sudo grep -q '^PUBLIC_IMAGE_BASE_URL=' /etc/pokepoke/$env.env || echo "PUBLIC_IMAGE_BASE_URL=https://pokepoke-$env.duckdns.org/images" | sudo tee -a /etc/pokepoke/$env.env > /dev/null
done
# [VPS] kiểm mỗi env có đúng 1 dòng PUBLIC_IMAGE_BASE_URL (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^PUBLIC_IMAGE_BASE_URL=' /etc/pokepoke/$env.env; done
# [VPS] kiểm thư mục ảnh thuộc user pokepoke, quyền 755 (mong đợi: "pokepoke pokepoke 755" cho cả ba)
stat -c '%U %G %a' /srv/pokepoke/dev/images /srv/pokepoke/qa/images /srv/pokepoke/prod/images
# [VPS] thoát
exit
```

Dừng và báo lại nếu số dòng khác 1 hoặc owner / quyền khác mong đợi (chạy lại `install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/<env>/images`, deploy.md §5).
Sau deploy, ảnh được tải nền (2 tải song song, trang đầu trước); vài phút đầu một số ảnh vẫn là placeholder, đó là bình thường. `SERVE_IMAGES` để mặc định (Caddy phục vụ `/images`).

## B07: fuzzy search

Không có việc nào cho user: không có biến env mới, không cần deploy riêng (deploy ở mục cuối file).

## D04: Google Cloud (đăng nhập Google)

Mục tiêu: có **Web client ID** cho từng project và điền vào `GOOGLE_CLIENT_IDS` của từng env; có Android OAuth client cho từng package. Client ID là định danh, **không phải bí mật**, nhưng vẫn đừng dán vào chỗ công khai không cần thiết. Mỗi project làm **một lần**:

| Project | Env backend | Android package cần client |
|---|---|---|
| `pokepoke2026` | dev, qa | `com.khangtm.pokepoke.dev`, `com.khangtm.pokepoke.qa`, `com.khangtm.pokepoke.stg` |
| `pokepoke2026-prod` | prod | `com.khangtm.pokepoke` |

### D04.1 [TRÌNH DUYỆT] làm lần lượt cho `pokepoke2026`, rồi `pokepoke2026-prod`

1. Mở https://console.cloud.google.com, chọn project (ô chọn project ở thanh trên cùng). Nếu menu hiện "Google Auth Platform" thì dùng mục đó; nếu là console cũ thì "APIs & Services".
2. **Branding / OAuth consent screen**: User type **External**, tên app `Poke Poke`, email hỗ trợ + email liên hệ là email của bạn. Lưu. (Nếu đã cấu hình từ trước: bỏ qua.)
3. **Audience**: để trạng thái **Testing**. Mục **Test users**: bấm **Add users**, thêm email Google bạn dùng để thử đăng nhập (và email tester khác nếu có, tối đa 100). Lưu. Dừng nếu không thêm được: thiếu test user thì đăng nhập Google sẽ bị chặn.
4. **Clients** (hoặc Credentials → Create credentials → OAuth client ID):
   - Nếu đã có sẵn "Web client (auto created by Google Service)": **dùng luôn**, mở nó và **ghi lại Client ID** (dạng `1234567890-xxxxxxxx.apps.googleusercontent.com`).
   - Nếu chưa có: tạo mới, Application type **Web application**, tên `pokepoke-backend`, **không cần** redirect URI, không cần client secret. Ghi lại Client ID.
5. **Android client** cho từng package trong bảng trên: Create client → Application type **Android**, nhập package name và **SHA-1** của khóa ký build đó.
   - Lấy SHA-1 khóa debug [MAC] (một dòng lệnh, đọc dòng `SHA1:` trên màn hình, không cần copy): `keytool -list -v -keystore ~/.android/debug.keystore -alias androiddebugkey -storepass android -keypass android | grep SHA1`
   - Repo app có SHA-1 các khóa ở `docs/design/build.md` §12.1; prod release dùng SHA-1 khóa release của bạn (và khóa ký Google Play nếu lên Play).
   - Backend **không** dùng các Android client này; thiếu chúng thì app báo lỗi đăng nhập khó hiểu.
6. Kiểm: trong danh sách Clients của project có đúng 1 Web client và các Android client của bảng trên.

### D04.2 [VPS] điền `GOOGLE_CLIENT_IDS`

Thay `<WEB_CLIENT_ID_DEV_QA>` bằng Web client ID của `pokepoke2026` (dùng chung cho dev và qa) và `<WEB_CLIENT_ID_PROD>` bằng ID của `pokepoke2026-prod`.

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] dev: thêm dòng nếu chưa có (không in nội dung env file)
sudo grep -q '^GOOGLE_CLIENT_IDS=' /etc/pokepoke/dev.env || echo "GOOGLE_CLIENT_IDS=<WEB_CLIENT_ID_DEV_QA>" | sudo tee -a /etc/pokepoke/dev.env > /dev/null
# [VPS] qa: cùng project với dev nên cùng ID
sudo grep -q '^GOOGLE_CLIENT_IDS=' /etc/pokepoke/qa.env || echo "GOOGLE_CLIENT_IDS=<WEB_CLIENT_ID_DEV_QA>" | sudo tee -a /etc/pokepoke/qa.env > /dev/null
# [VPS] prod: ID của project prod
sudo grep -q '^GOOGLE_CLIENT_IDS=' /etc/pokepoke/prod.env || echo "GOOGLE_CLIENT_IDS=<WEB_CLIENT_ID_PROD>" | sudo tee -a /etc/pokepoke/prod.env > /dev/null
# [VPS] kiểm mỗi env có đúng 1 dòng (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^GOOGLE_CLIENT_IDS=' /etc/pokepoke/$env.env; done
# [VPS] thoát
exit
```

Dừng và báo lại nếu số dòng khác 1 (dòng bị sai thì sửa bằng `sudo nano /etc/pokepoke/<env>.env`, đừng thêm dòng thứ hai). Nhiều Web client ID cho một env thì ngăn cách bằng dấu phẩy, không có khoảng trắng. Chưa cần restart: lần deploy cuối file sẽ khởi động lại backend.

DoD của D04 (user xác nhận, sau B09 + deploy): đăng nhập Google từ app flavor `dev` thành công; kiểm ở mục cuối file.

## B08: session + `/v1/me` (biến env mới `TRUSTED_PROXY`)

Làm **trước** lần deploy ở mục cuối file. Thiếu `TRUSTED_PROXY=true` thì mọi request đến từ `127.0.0.1` (Caddy) nên chung một giới hạn tốc độ cho toàn bộ người dùng.

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] thêm TRUSTED_PROXY=true cho từng env nếu chưa có (không in nội dung env file)
for env in dev qa prod; do
  sudo grep -q '^TRUSTED_PROXY=' /etc/pokepoke/$env.env || echo "TRUSTED_PROXY=true" | sudo tee -a /etc/pokepoke/$env.env > /dev/null
done
# [VPS] kiểm mỗi env có đúng 1 dòng (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^TRUSTED_PROXY=' /etc/pokepoke/$env.env; done
# [VPS] thoát
exit
```

Dừng và báo lại nếu số dòng khác 1. Migration `002_auth.sql` tự chạy khi backend khởi động (chỉ thêm bảng, không đổi bảng cũ).

## B09: đăng nhập Google + xóa tài khoản

Không có biến env mới ngoài `GOOGLE_CLIENT_IDS` đã điền ở mục D04. Nếu chưa làm D04 thì backend vẫn chạy nhưng `POST /v1/auth/google` trả 503 `not_ready` (smoke sẽ báo FAIL ở bước đó). Kiểm đăng nhập thật bằng app ở mục cuối file.

## B10: favourite

Không có việc nào cho user: không có biến env mới (migration `003_favourite.sql` tự chạy khi backend khởi động, chỉ thêm bảng).

## D05: backup DB prod (cài script + cron)

Cài `deploy/backup-prod.sh` lên VPS làm `/usr/local/bin/pokepoke-backup` và đặt cron 03:00 UTC hằng ngày (chỉ prod; dev / qa không cần). Lần chạy thử và diễn tập restore nằm ở mục cuối file (cần bản deploy mới có dữ liệu thật).

```sh
# [MAC] vào thư mục repo
cd /Users/khang.tm/qualgo-macbook/other-projects/pokepoke-backend
# [MAC] đưa script backup lên VPS (thư mục tạm)
scp deploy/backup-prod.sh pokepoke:/tmp/pokepoke-backup.sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] cài script vào /usr/local/bin, owner root, chạy được (sẽ hỏi mật khẩu sudo)
sudo install -m 755 -o root -g root /tmp/pokepoke-backup.sh /usr/local/bin/pokepoke-backup && rm -f /tmp/pokepoke-backup.sh
# [VPS] cài cron + rsync nếu thiếu (image Ubuntu tối giản không có sẵn; rsync cần cho deploy/pull-backup.sh) và bật cron
sudo apt-get install -y cron rsync && sudo systemctl enable --now cron
# [VPS] kiểm cron đang chạy (mong đợi: "active")
systemctl is-active cron
# [VPS] kiểm thư mục đích tồn tại, root:deploy 750 (mong đợi: "root deploy 750")
stat -c '%U %G %a' /var/backups/pokepoke
# [VPS] đặt cron của root: 03:00 UTC hằng ngày, log vào /var/log/pokepoke-backup.log
echo '0 3 * * * root /usr/local/bin/pokepoke-backup >> /var/log/pokepoke-backup.log 2>&1' | sudo tee /etc/cron.d/pokepoke-backup > /dev/null
# [VPS] quyền chuẩn cho file cron.d (root:root 644, nếu không cron bỏ qua)
sudo chmod 644 /etc/cron.d/pokepoke-backup && sudo chown root:root /etc/cron.d/pokepoke-backup
# [VPS] kiểm file cron.d có đúng 1 dòng (mong đợi: "1")
sudo grep -c 'pokepoke-backup' /etc/cron.d/pokepoke-backup
# [VPS] thoát
exit
```

Dừng và báo lại nếu `cron` không `active` (cài: `sudo apt install -y cron`) hoặc thư mục `/var/backups/pokepoke` không tồn tại / sai owner (chạy lại dòng `install -d -m 750 -o root -g deploy /var/backups/pokepoke` ở deploy.md §5).
Trên Mac, `deploy/pull-backup.sh` (kéo về `~/pokepoke-backups/`, kiểm gzip + `integrity_check`) chạy tay mỗi tuần; chạy thử ở mục cuối file. Quy trình restore: `deploy/restore.md`.

## Cuối: deploy dev → qa → prod và kiểm DoD

Điều kiện: đã làm xong **mọi mục ở trên** (biến env B06 / B08, D04 điền `GOOGLE_CLIENT_IDS`, D05 cài script + cron), và PR Phase 1 đã merge vào `main`. Deploy **cùng một bản** (cùng version) lần lượt dev → qa → prod: bản lên prod chính là bản đã thử ở dev / qa. Mỗi lệnh deploy hỏi mật khẩu sudo của VPS một lần, tự chạy smoke (đủ mọi bước B05–B09) và dừng với mã ≠ 0 nếu smoke đỏ.

### 1. Deploy

```sh
# [MAC] vào repo, lấy main mới nhất (sau khi merge)
cd /Users/khang.tm/qualgo-macbook/other-projects/pokepoke-backend
git switch main && git pull --ff-only
# [MAC] (tùy chọn) chạy toàn bộ kiểm tra như CI: phải xanh
make ci
# [MAC] build + deploy dev + smoke. Lần đầu mất thêm ~1-2 phút vì catalog PokeAPI được sync. Mong đợi: dòng cuối "smoke OK: https://pokepoke-dev.duckdns.org"
deploy/deploy.sh dev
```

Dừng nếu dòng cuối là `smoke FAILED`: script in sẵn lệnh rollback (`deploy/deploy.sh dev --rollback`) và lệnh xem log (`ssh pokepoke journalctl -u pokepoke-backend@dev -n 50 --no-pager`); báo lại, đừng deploy qa / prod. Lỗi thường gặp: thiếu biến env (log ghi `invalid configuration: ...` ở dòng cuối: thêm biến đó theo các mục B06 / B08 / D04 rồi chạy lại cùng lệnh).

```sh
# [MAC] ghi nhớ version vừa deploy (cùng giá trị sẽ dùng cho qa và prod)
V=$(git rev-parse --short HEAD); echo "$V"
# [MAC] deploy đúng bản đó lên qa (không build lại) + smoke. Mong đợi: "smoke OK: https://pokepoke-qa.duckdns.org"
deploy/deploy.sh qa "$V"
# [MAC] deploy đúng bản đó lên prod + smoke. Mong đợi: "smoke OK: https://pokepoke-prod.duckdns.org"
deploy/deploy.sh prod "$V"
```

### 2. Kiểm nền (VPS, chỉ đọc), sau ~15 phút để warmup và tải ảnh chạy xong

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] warmup detail của dev đã xong: mong đợi có dòng "detail warmup done" với "failed":0 (hoặc ít; id lỗi sẽ được làm tiếp ở lần sau)
sudo journalctl -u pokepoke-backend@dev --no-pager | grep "detail warmup" | tail -n 3
# [VPS] ảnh đã được tải: số file artwork của dev tăng dần tới ~1300 (mong đợi: một con số lớn hơn 0)
ls /srv/pokepoke/dev/images/artwork | wc -l
# [VPS] thoát
exit
```

Chưa đủ cũng không sao: job tiếp tục chạy nền; chỉ cần số liệu đang tăng. Báo lại nếu cả hai lệnh đều trống sau 30 phút.

### 3. DoD của D04 + B09: đăng nhập Google thật (app flavor `dev`)

- **[TRÌNH DUYỆT / điện thoại]** Build và chạy app Android flavor `dev` (trỏ vào `https://pokepoke-dev.duckdns.org/`), bấm đăng nhập Google, chọn tài khoản đã thêm vào **Test users** của project `pokepoke2026`. Mong đợi: vào được màn hình đã đăng nhập (backend trả `authenticated`).
- Nếu app báo lỗi: dừng, báo lại lỗi hiển thị trên app và `sudo journalctl -u pokepoke-backend@dev -n 30 --no-pager` (log có dòng `google login rejected` kèm lý do, không có token). Nguyên nhân thường gặp: `GOOGLE_CLIENT_IDS` của dev không phải Web client ID mà app dùng làm `serverClientId`, hoặc thiếu Android OAuth client (package + SHA-1) ở D04.5.
- Kiểm bằng lệnh (chỉ đọc), trên VPS:

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] dev có đúng 1 user và 1 identity google (mong đợi: "1|1")
sudo -u pokepoke sqlite3 /var/lib/pokepoke/dev/pokepoke.db "SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM user_identities WHERE provider='google');"
# [VPS] thoát
exit
```

- **Khi xong báo "D04 + B09 xong"** để agent tick D04 trong `docs/tasks.md`.

### 4. DoD của D05: backup + restore thử

Cần có dữ liệu thật trong prod để diễn tập có ý nghĩa:

- **[TRÌNH DUYỆT / điện thoại]** Chạy app flavor `prod` (project `pokepoke2026-prod`), đăng nhập Google, thêm **một Pokémon vào favourite**. Tài khoản Google này cũng phải là Test user của project `pokepoke2026` (để bước 4.5 đăng nhập được ở dev bằng cùng tài khoản).

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] 4.1 chạy backup prod bằng tay (như cron sẽ chạy). Mong đợi: "backup: wrote /var/backups/pokepoke/prod-<hôm nay>.db.gz"
sudo /usr/local/bin/pokepoke-backup
# [VPS] 4.2 file có ngày hôm nay, group deploy, quyền 640 (mong đợi một dòng "deploy 640 <số byte> prod-<hôm nay>.db.gz")
stat -c '%G %a %s %n' /var/backups/pokepoke/prod-*.db.gz
# [VPS] thoát
exit
# [MAC] 4.3 kéo về Mac, kiểm gzip + integrity_check. Mong đợi: "latest prod-<hôm nay>.db.gz OK (integrity_check ok, users: N)" với N >= 1
deploy/pull-backup.sh
# [MAC] 4.4 đưa đúng bản đó lên VPS để restore thử vào DEV (thay <hôm nay> bằng ngày, dạng YYYY-MM-DD)
scp ~/pokepoke-backups/prod-<hôm nay>.db.gz pokepoke:/tmp/restore.db.gz
# [MAC] vào VPS
ssh pokepoke
```

Rồi làm **mục 2 của `deploy/restore.md` với `ENV=dev`** (sáu bước: giải nén + `integrity_check` in `ok`, dừng service, giữ DB cũ, đặt DB mới, chạy lại, kiểm `is-active` = `active`). Dừng nếu `integrity_check` không in `ok` hoặc service không lên (làm mục 4 của `restore.md` để quay lại DB cũ rồi báo lại). Sau đó:

```sh
# [VPS] thoát
exit
# [MAC] smoke dev sau restore phải xanh. Mong đợi: "smoke OK: https://pokepoke-dev.duckdns.org"
deploy/smoke.sh https://pokepoke-dev.duckdns.org
```

- **[TRÌNH DUYỆT / điện thoại]** 4.5 Chạy lại app flavor `dev`, đăng nhập Google bằng **cùng tài khoản** đã dùng ở prod. Mong đợi: vào đúng user cũ và **thấy Pokémon favourite đã thêm ở prod** (DB dev lúc này là bản backup của prod). Đây là điều kiện "đăng nhập + favourite còn".
- Dọn: nếu muốn bỏ DB dev cũ trước restore: `ssh pokepoke "sudo rm -f /var/lib/pokepoke/dev/pokepoke.db.before-restore"` (một dòng, xóa vĩnh viễn; không bắt buộc).
- **Khi xong báo "D05 xong"** để agent tick D05 trong `docs/tasks.md` và cập nhật mốc Phase 1.
