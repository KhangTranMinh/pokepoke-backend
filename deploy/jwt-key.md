# D06: khóa ký JWT + deploy B11

> Thiết kế: [docs/deploy.md §6c](../docs/deploy.md#6c-d06-khóa-ký-jwt-phase-1e). Script: [`deploy/jwt-key.sh`](jwt-key.sh).
> Mọi lệnh dưới đây gõ trên **[MAC]** (Terminal, ở thư mục repo `pokepoke-backend`); script tự `ssh` vào VPS. **Agent không chạy gì trên VPS.** Không bước nào cần copy output từ terminal. Dòng bắt đầu bằng `#` là chú thích.

Vì sao cần: từ B11 backend ký access token bằng `JWT_SIGNING_KEYS`. Thiếu biến này backend **thoát ngay lúc khởi động**, nên phải thêm khóa **trước** khi deploy. Bản backend đang chạy bỏ qua biến lạ, nên thêm khóa trước không ảnh hưởng gì.

`sudo` trên VPS hỏi mật khẩu của user `deploy` (không hiện khi gõ).

## 1. Thêm khóa cho cả 3 env

### 1.1. [MAC] Lấy code mới nhất

```sh
# PR D06 (và B11) phải đã merge; deploy.sh chỉ build khi working tree sạch
git switch main && git pull --ff-only && git status
```

Mong đợi: `nothing to commit, working tree clean`. Dừng nếu `git pull` báo lỗi.

### 1.2. [MAC] Xem trước (không ghi gì)

```sh
# chỉ kiểm env nào chưa có khóa
deploy/jwt-key.sh pokepoke --dry-run
```

Mong đợi: 3 dòng `change: <env>: thêm khóa mới`. Env đã có khóa thì in `ok: ... giữ nguyên`. Dừng nếu có dòng `LỖI`.

### 1.3. [MAC] Thêm khóa

```sh
# trên VPS: sinh 32 byte ngẫu nhiên riêng cho từng env (openssl rand) và ghi thẳng vào /etc/pokepoke/<env>.env (root:root 600).
# Khóa không hiện ra màn hình, không đi qua Mac, không nằm trong lịch sử shell. Chạy lại bao nhiêu lần cũng không đổi khóa đã có.
deploy/jwt-key.sh pokepoke
```

Mong đợi: 3 dòng `change: <env>: đã thêm khóa mới`. Không restart gì.

### 1.4. [MAC] Kiểm (không in khóa)

```sh
# đủ khóa đúng dạng kid:base64(32 byte), 3 env 3 khóa khác nhau, file quyền 600
deploy/jwt-key.sh pokepoke --check
```

Mong đợi: 3 dòng `ok: <env> có 1 khóa, file 600 root:root` và `kiểm khóa JWT: OK`. **Dừng nếu có `LỖI`, không deploy.**

### 1.5. [MAC] Lưu một bản vào password manager

Đây là bước duy nhất đưa khóa ra khỏi VPS: dòng khóa đi thẳng vào **clipboard**, không hiện trên màn hình, không ghi ra file. Làm từng env, mỗi env một mục riêng trong password manager.

```sh
# chép dòng JWT_SIGNING_KEYS của dev vào clipboard; dán (⌘V) vào password manager RỒI mới nhấn Enter (Enter = xóa clipboard)
deploy/jwt-key.sh pokepoke dev --copy
# tương tự qa
deploy/jwt-key.sh pokepoke qa --copy
# tương tự prod
deploy/jwt-key.sh pokepoke prod --copy
```

Lưu ý: app quản lý clipboard (nếu có) và Universal Clipboard có thể giữ lại bản sao: tắt / xóa lịch sử của chúng. Không lưu chung chỗ với backup DB. Mất khóa cũng không nghiêm trọng (xem [mục 4](#4-xoay-khóa-và-nghi-lộ-khóa)).

## 2. Deploy B11 (đúng thứ tự)

B11 đổi hợp đồng đăng nhập: **app cũ sẽ bị đăng xuất và không đăng nhập được** trên env đã deploy. Thứ tự: dev → tích hợp app → qa → prod (cùng lúc phát hành app mới).

### 2.1. [MAC] Deploy dev

```sh
# build từ commit hiện tại, đưa lên VPS, restart pokepoke-backend@dev, chạy smoke
deploy/deploy.sh dev
```

Mong đợi: các dòng `ok ...` rồi `smoke OK: https://pokepoke-dev.duckdns.org`. **Nếu `smoke FAILED`, dừng**:

```sh
# quay về bản trước (script cũng in sẵn lệnh này)
deploy/deploy.sh dev --rollback
# đọc log để biết lỗi; "JWT_SIGNING_KEYS is required/invalid" thì làm lại mục 1.4
ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@dev -n 30 --no-pager'
```

### 2.2. Tích hợp app flavor `dev`

Cập nhật app theo [docs/api.md](../docs/api.md) (4 field của `session`, `POST /v1/auth/refresh`, logout gửi `refreshToken`), rồi làm kiểm ở [mục 3 (c)](#3-kiểm-dod-d06). Chỉ sang bước sau khi app dev chạy được.

### 2.3. [MAC] Deploy qa

```sh
# đưa ĐÚNG bản đang chạy ở dev lên qa (không build lại): lệnh con đọc version của dev trên VPS
deploy/deploy.sh qa "$(ssh pokepoke 'basename "$(readlink /opt/pokepoke/dev/current)"')"
```

Mong đợi: `smoke OK: https://pokepoke-qa.duckdns.org`. Đỏ: `deploy/deploy.sh qa --rollback`, dừng.

### 2.4. [MAC] Deploy prod (cùng lúc phát hành app prod mới)

```sh
# đưa đúng bản đang chạy ở qa lên prod
deploy/deploy.sh prod "$(ssh pokepoke 'basename "$(readlink /opt/pokepoke/qa/current)"')"
```

Mong đợi: `smoke OK: https://pokepoke-prod.duckdns.org`. Đỏ: `deploy/deploy.sh prod --rollback`, dừng.

## 3. Kiểm DoD D06

**(a) 3 env có khóa riêng**: `deploy/jwt-key.sh pokepoke --check` in `kiểm khóa JWT: OK` (mục 1.4).

**(b) Dev chạy B11**: mục 2.1 kết thúc bằng `smoke OK` (smoke có kiểm `/v1/auth/refresh` với token rác → 401).

**(c) App dev (build mới)**:

1. Đăng nhập Google → thêm / bỏ favourite được.
2. Ghi lại số phiên trong DB dev (chỉ là một con số):

   ```sh
   # [MAC] đếm phiên đăng nhập của dev
   ssh -t pokepoke 'sudo -u pokepoke sqlite3 /var/lib/pokepoke/dev/pokepoke.db "SELECT count(*) FROM sessions"'
   ```

3. Đợi **ít nhất 16 phút** (access token sống 15 phút, lệch giờ cho phép 30 giây), mở lại app, xem / đổi favourite: vẫn chạy, **không** bị đăng xuất.

   ```sh
   # [MAC] app đã tự refresh: đếm request refresh thành công trong 1 giờ qua, mong đợi >= 1
   ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@dev --since -1h | grep -c "/v1/auth/refresh.,.status.:200"'
   ```

4. Đăng xuất trong app, rồi:

   ```sh
   # [MAC] logout đã tới server: mong đợi >= 1
   ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@dev --since -10m | grep -c "/v1/auth/logout.,.status.:204"'
   # [MAC] phiên đã bị xóa: mong đợi ÍT HƠN số ở bước 2 đúng 1 (không còn hàng phiên => refresh token cũ chỉ có thể nhận 401)
   ssh -t pokepoke 'sudo -u pokepoke sqlite3 /var/lib/pokepoke/dev/pokepoke.db "SELECT count(*) FROM sessions"'
   ```

5. (Tùy chọn, kiểm trực tiếp 401) Trước khi đăng xuất, lấy `refreshToken` **mới nhất** từ Network Inspector của Android Studio (response của `/v1/auth/google` hoặc `/v1/auth/refresh`). Sau khi đăng xuất:

   ```sh
   # [MAC] dán token rồi nhấn Enter (không hiện gì, không vào lịch sử shell)
   read -rs RT
   # gửi token cũ lên refresh (body đi qua stdin, không lên danh sách tiến trình); mong đợi in 401; rồi xóa biến
   curl -s -o /dev/null -w '%{http_code}\n' -H 'Content-Type: application/json' -d @- https://pokepoke-dev.duckdns.org/v1/auth/refresh <<< "{\"refreshToken\":\"$RT\"}"; unset RT
   ```

**(d) qa và prod**: mục 2.3, 2.4 đều kết thúc bằng `smoke OK`.

Xong cả (a)–(d) thì báo agent **"D06 xong"** để tick trong `docs/tasks.md`.

## 4. Xoay khóa và nghi lộ khóa

Khóa **đầu tiên** trong danh sách dùng để ký, mọi khóa trong danh sách đều kiểm được.

**Xoay định kỳ** (không ai bị ảnh hưởng). Ví dụ prod; đổi `prod` thành env khác khi cần:

```sh
# [MAC] thêm khóa mới lên đầu, giữ khóa cũ, restart: token mới ký bằng khóa mới, token cũ vẫn dùng được
deploy/jwt-key.sh pokepoke prod --rotate
# [MAC] đợi >= 16 phút (mọi access token ký bằng khóa cũ đã hết hạn) rồi bỏ khóa cũ, restart
deploy/jwt-key.sh pokepoke prod --prune
# [MAC] kiểm, rồi cập nhật bản trong password manager
deploy/jwt-key.sh pokepoke prod --check
deploy/jwt-key.sh pokepoke prod --copy
```

**Nghi lộ khóa** (ai có khóa đều tự ký được access token cho bất kỳ user nào): bỏ khóa cũ ngay.

```sh
# [MAC] thay bằng khóa mới, restart: access token cũ chết ngay, app tự refresh, KHÔNG ai bị đăng xuất (refresh token không phụ thuộc khóa)
deploy/jwt-key.sh pokepoke prod --replace
deploy/jwt-key.sh pokepoke prod --copy
```

Nếu nghi lộ cả env file hoặc VPS bị chiếm thì đổi khóa thôi chưa đủ: phải đổi cả các secret khác (FCM, `ADMIN_PASSWORD_HASH`) và xem lại VPS.

`ACCESS_TOKEN_TTL` không cần đặt (mặc định 15 phút).

## 5. Sự cố

| Triệu chứng | Cách xử lý |
|---|---|
| `LỖI <env>: không có file /etc/pokepoke/<env>.env` | env chưa được dựng: xem [install.md](install.md) / [migrate.md](migrate.md) |
| `LỖI <env>: JWT_SIGNING_KEYS sai dạng` | dòng đã sửa tay bị sai: `deploy/jwt-key.sh pokepoke <env> --replace` (an toàn, xem mục 4) |
| `LỖI: pokepoke-backend@<env> không active sau restart` | `ssh -t pokepoke 'sudo journalctl -u pokepoke-backend@<env> -n 30 --no-pager'` |
| `--check` báo khóa trùng env khác | `--replace` cho một trong hai env |
| Đổi VPS | `copy-secrets.sh` chép cả `<env>.env` nên khóa đi theo, không phải làm gì ([migrate.md](migrate.md)) |
