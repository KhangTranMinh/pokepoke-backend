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
