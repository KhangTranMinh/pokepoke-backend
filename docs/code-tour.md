# Đọc code backend dành cho dev mobile

> Bản đồ để đọc code lần đầu: kiến trúc, đọc file nào trước, chạy và deploy ra sao, có so sánh với Android. File này chỉ dẫn đường; hợp đồng API nằm ở [api.md](api.md), thiết kế chi tiết ở [design.md](design.md), vận hành ở [ops/deploy.md](ops/deploy.md) và [ops/runbook.md](ops/runbook.md). Mâu thuẫn thì theo các file đó.

Mục lục: [1. Backend khác app chỗ nào](#1-backend-khác-app-chỗ-nào) · [2. Kiến trúc](#2-kiến-trúc) · [3. Một request đi qua đâu](#3-một-request-đi-qua-đâu) · [4. Đăng nhập](#4-đăng-nhập) · [5. Job nền](#5-job-nền) · [6. Database](#6-database) · [7. Đọc Go từ Kotlin](#7-đọc-go-từ-kotlin) · [8. Chạy trên máy](#8-chạy-trên-máy) · [9. Deploy](#9-deploy) · [10. Thứ tự đọc code](#10-thứ-tự-đọc-code) · [11. Thêm một tính năng](#11-thêm-một-tính-năng)

## 1. Backend khác app chỗ nào

| | App | Backend này |
|---|---|---|
| Người dùng | Một process cho một người | Một process cho **mọi** người, nhiều request cùng lúc → dữ liệu dùng chung phải có khóa hoặc transaction |
| Vòng đời | Hay bị kill, mở lại | Chạy nhiều ngày, chỉ dừng khi deploy → mọi map trong RAM phải có cách dọn |
| Dữ liệu vào | Tin server | **Không tin client**: ai cũng gọi được API bằng `curl`, nên kiểm lại mọi thứ |
| Lỗi | Hiện thông báo | Trả mã HTTP + `error.code`; chi tiết chỉ ghi log |
| Môi trường | Build flavor, mỗi flavor một APK | **Một** binary cho dev / qa / prod, khác nhau ở biến môi trường |
| Phát hành | Lên store, người dùng cập nhật dần | Thay là có hiệu lực ngay, rollback trong vài giây. Khi đã có người dùng thật thì app cũ vẫn gọi tới, nên API phải tương thích ngược (hiện đang phát triển, chưa áp dụng) |

Những khái niệm tương đương:

| Trong backend | Giống trong Android |
|---|---|
| `cmd/server/`: `main.go`; `services.go`, `routes.go`, `jobs.go`, `admin.go`, `push.go` | `Application.onCreate()`; các module Hilt |
| handler | Phía bên kia của interface Retrofit |
| service | UseCase + Repository |
| package `db` + `sqlc` | Room: `RoomDatabase`, DAO, code sinh ra |
| `migrations/*.sql` | Room `Migration` |
| middleware | OkHttp `Interceptor`, nhưng ở đầu nhận |
| job nền | WorkManager định kỳ |
| `context.Context` | `CoroutineScope` / `Job`: hủy cái cha thì việc con dừng |
| `httptest` | `MockWebServer` |

## 2. Kiến trúc

### 2.1. Toàn hệ thống

```mermaid
flowchart LR
  subgraph Clients["Client"]
    B["Trình duyệt<br/>/admin"]
    A["App Android / iOS"]
  end
  subgraph VPS["VPS (một máy Ubuntu)"]
    C["Caddy :443<br/>HTTPS, chọn môi trường theo tên miền"]
    D["backend dev<br/>127.0.0.1:8081"]
    Q["backend qa<br/>127.0.0.1:8082"]
    P["backend prod<br/>127.0.0.1:8083"]
    PDB[("prod: pokepoke.db")]
    IMG["prod: thư mục images"]
  end
  subgraph Ext["Dịch vụ ngoài"]
    PA["PokeAPI + ảnh trên GitHub"]
    G["Google<br/>khóa kiểm ID token"]
    F["FCM"]
  end
  B -->|HTTPS| C
  A -->|HTTPS| C
  C --> D
  C --> Q
  C --> P
  C -->|"/images/*"| IMG
  P --> PDB
  P -->|ghi ảnh| IMG
  P -->|gọi ra ngoài| Ext
  F -.->|push| A
```

Hình chỉ vẽ DB và ảnh của prod; dev và qa cũng có DB, thư mục ảnh và secret **riêng**, không dùng chung.

- **Caddy** là reverse proxy: nhận HTTPS từ internet, tự lo chứng chỉ, rồi chuyển request tới đúng process. Backend chỉ nghe ở `127.0.0.1` nên internet không gọi thẳng vào được.
- **systemd** là trình quản lý service của Linux: giữ backend luôn chạy, crash thì chạy lại, máy reboot thì tự bật.
- **SQLite** là một file, không có database server riêng.

### 2.2. Bên trong một process

```mermaid
flowchart TB
  M["cmd/server<br/>tạo và nối mọi thứ"]
  MW["Middleware<br/>request id, log, giới hạn, chặn app cũ"]
  subgraph HTTP["Nhận request"]
    H["handler của từng tính năng<br/>/v1/..."]
    PAY["trang /pay"]
    ADM["trang /admin"]
  end
  J["Job nền"]
  subgraph F["internal/feature: nghiệp vụ"]
    S1["pokemon, chatbot"]
    S2["user: auth, favourite, heartbeat, appearance"]
    S3["explore: quiz, rewards"]
    S4["money: credit, payment"]
    S5["crm: events, segment, journey, campaign, push"]
    S6["release: flags, appconfig"]
  end
  DB["platform/db<br/>SQL do sqlc sinh"]
  EXT["PokeAPI, Google, FCM, TCGdex"]
  M --> MW --> HTTP
  M --> J
  HTTP --> F
  J --> F
  F --> DB
  F --> EXT
```

Quy tắc phân lớp: **handler → service → db**. Handler không viết SQL, service không biết HTTP, `db` không có nghiệp vụ. Mỗi file một việc: endpoint luôn ở `http.go`, phần còn lại đặt tên theo việc nó làm.

### 2.3. Bản đồ package

`internal/` chia ba nhóm:

| Nhóm | Là gì | Giống trong Android |
|---|---|---|
| `internal/feature/` | API và chức năng phục vụ app | module `feature/*` |
| `internal/admin/` | Trang web `/admin`, chỉ người vận hành dùng | Màn hình debug nội bộ |
| `internal/platform/` | Nền dùng chung: database, HTTP, cấu hình | module `core/*` |

**Từng package làm gì, và code mới đặt ở đâu: [internal/README.md](../internal/README.md).**

## 3. Một request đi qua đâu

Ví dụ `GET /v1/pokemon/25`:

```mermaid
sequenceDiagram
  participant App
  participant Caddy
  participant MW as Middleware
  participant H as pokemon/http.go
  participant S as pokemon/service_detail.go
  participant DB as db (SQLite)
  participant P as PokeAPI
  App->>Caddy: GET /v1/pokemon/25 (HTTPS)
  Caddy->>MW: HTTP tới 127.0.0.1
  Note over MW: gắn request id, log, bắt panic,<br/>giới hạn body, đếm, rate limit, kiểm phiên bản app
  MW->>H: router chọn handler
  H->>S: Detail(id)
  S->>DB: đã có bản lưu?
  alt có, dưới 30 ngày
    DB-->>S: payload
  else có, nhưng cũ hơn
    DB-->>S: payload cũ
    Note over S: trả bản cũ ngay, làm mới ở nền
  else chưa có
    S->>P: pokemon, species, evolution-chain
    P-->>S: 3 response
    S->>DB: lưu lại
  end
  S-->>H: DetailResult
  H-->>App: 200 JSON + ETag (hoặc 304 nếu chưa đổi)
```

Lỗi luôn có một dạng JSON, app phân nhánh theo `code`:

```json
{ "error": { "code": "pokemon_not_found", "message": "Pokemon not found", "requestId": "7f3a..." } }
```

Gặp lỗi khi làm app: lấy `requestId`, mở `/admin/monitor/logs`, lọc theo id đó là thấy mọi dòng log của đúng request ấy.

## 4. Đăng nhập

```mermaid
sequenceDiagram
  participant App
  participant G as Google
  participant BE as Backend
  participant DB
  App->>G: Credential Manager
  G-->>App: ID token (có chữ ký của Google)
  App->>BE: POST /v1/auth/google
  BE->>BE: kiểm chữ ký, aud, hạn dùng
  BE->>DB: tìm hoặc tạo user, tạo session
  BE-->>App: access token (15 phút) + refresh token (60 ngày)
  App->>BE: GET /v1/me (Bearer access token)
  BE->>BE: kiểm chữ ký token, không cần tra session
  BE-->>App: 200
  Note over App,BE: 15 phút sau
  App->>BE: GET /v1/me
  BE-->>App: 401 token_expired
  App->>BE: POST /v1/auth/refresh
  BE->>DB: đổi refresh token
  BE-->>App: cặp token MỚI
  App->>BE: gửi lại GET /v1/me
```

| Token | Kiểm bằng | Sống | Thu hồi ngay được? |
|---|---|---|---|
| Access (JWT) | Chữ ký, không đọc DB | 15 phút | Không |
| Refresh | Tra hash trong DB | 60 ngày kể từ lần refresh gần nhất | Có, xóa session là chết |

Điều phía app phải nhớ: **chỉ refresh một luồng tại một thời điểm** (dùng `Mutex`). Mỗi refresh token chỉ dùng một lần; token cũ gửi lại sau hơn 60 giây thì server coi là bị trộm và xóa phiên. Code: `internal/feature/user/auth/service_session.go`, hàm `Refresh`.

## 5. Job nền

Chạy trong cùng process với HTTP server, mỗi job một goroutine:

| Nhóm | Job | Code |
|---|---|---|
| Pokémon | Sync danh sách rồi tải chi tiết còn thiếu; tải ảnh | `internal/feature/pokemon/sync_job.go`, `images/job.go` |
| Kho ảnh | Vẽ lại bóng đen quiz, tải lại ảnh thẻ khi thiếu file | `internal/feature/explore/quiz/job.go`, `rewards/job.go` |
| Tiền | Hoàn tất thẻ chậm, đóng thanh toán quá hạn; gia hạn gói | `internal/feature/money/payment/pending_job.go`, `renewal_job.go` |
| CRM | Push Pokémon ngẫu nhiên; chạy chiến dịch; gửi push theo user | `internal/feature/crm/push/job.go`, `campaign/enroll_job.go`, `campaign/push_job.go` |
| Dọn dẹp | Phiên hết hạn, thiết bị im lặng, sự kiện và câu trả lời chatbot cũ | `internal/feature/user/auth/job.go` |

Chu kỳ và điều kiện bật từng job: [design.md §13.5](design.md#135-job-nền). Danh sách trong code: `cmd/server/jobs.go`. Trạng thái từng job xem ở `/admin/monitor/overview`.

## 6. Database

```mermaid
erDiagram
  users ||--o{ user_identities : "liên kết Google"
  users ||--o{ sessions : "mỗi thiết bị đăng nhập"
  users ||--o{ favourites : ""
  users |o--o{ client_installations : "có thể chưa đăng nhập"
  pokemon ||--o| pokemon_detail : "JSON chi tiết"
  pokemon ||--o{ favourites : ""
  users ||--o| credit_accounts : "số dư"
  credit_accounts ||--o{ credit_entries : "từng lần cộng trừ"
  users ||--o{ quiz_answers : ""
  users ||--o{ reward_orders : "đổi quà"
  users ||--o{ payments : "mua"
  users ||--o| subscriptions : "gói"
  users |o--o{ events : "có thể chưa đăng nhập"
```

Hình chỉ vẽ các bảng chính. Danh sách đầy đủ theo migration: [design.md §4](design.md#4-storage-sqlite).

- `pokemon*` là **cache**, mất thì sync lại được. Các bảng còn lại phần lớn là **dữ liệu thật**, prod được backup mỗi ngày.
- Thời gian lưu dạng epoch millis UTC; ra JSON thì thành ISO-8601.
- Đổi SQL: sửa `internal/platform/db/queries/*.sql` rồi chạy `make sqlc`. Đổi bảng: thêm file migration **mới**, không sửa file cũ (DB trên VPS đã chạy file cũ rồi).

## 7. Đọc Go từ Kotlin

| Go | Kotlin | Ghi chú |
|---|---|---|
| `x, err := f()` rồi `if err != nil { return err }` | `try` / `catch` | Không có exception; lỗi là giá trị trả về |
| `fmt.Errorf("mở db: %w", err)` | `Exception("mở db", cause)` | `errors.Is(err, ErrX)` ≈ `catch (e: X)` |
| `func (s *Service) List()` | hàm `List()` trong `class Service` | `s` là `this` |
| `type Store interface {...}` | `interface Store` | Không cần `implements`, đủ hàm là khớp |
| `*T`, `nil` | `T?`, `null` | Compiler **không** nhắc kiểm nil |
| `Tên` / `tên` | `public` / `internal` theo package | Chữ hoa đầu là dùng được từ package khác |
| `go f()` | `launch { f() }` | Goroutine |
| `ch <- v`, `<-ch` | `channel.send(v)`, `channel.receive()` | |
| `select { case ... }` | `select { }` | Chờ cái nào tới trước |
| `sync.WaitGroup`, `wg.Wait()` | `jobs.joinAll()` | |
| `defer f()` | `finally { f() }` | Chạy khi hàm kết thúc, theo thứ tự ngược |
| `[]T{}`, `map[K]V{}` | `mutableListOf()`, `mutableMapOf()` | |
| `_` | `_` | Bỏ qua giá trị |

Vì sao không thấy `suspend`: goroutine rất nhẹ nên cứ viết code chặn bình thường, runtime tự chuyển sang việc khác khi chờ I/O.

## 8. Chạy trên máy

Cần Go (phiên bản ghi trong `go.mod`). Không cần Docker hay cài database.

```sh
cp .env.example .env     # chạy được ngay, không cần secret thật
make run                 # Ctrl+C để dừng
```

> Mẫu `.env` bật tải ảnh: để chạy lâu, nó tải khoảng 200–400 MB vào `./data/images`. Không cần ảnh thì sửa trong `.env`: `IMAGE_DIR=` (rỗng) **và** `SERVE_IMAGES=false`; mọi URL ảnh khi đó là placeholder.

Mở terminal khác:

```sh
curl -i localhost:8080/health/ready                       # lần đầu 503 vài giây, sync xong thì 200
curl 'localhost:8080/v1/pokemon?limit=3'
curl  localhost:8080/v1/pokemon/25
curl 'localhost:8080/v1/pokemon/search?q=pikahcu'         # gõ sai vẫn ra pikachu
curl -i localhost:8080/v1/me                              # 401: chưa có token
sqlite3 data/db/pokepoke.db 'SELECT id, name, types FROM pokemon LIMIT 5'
```

Muốn xem `/admin` ở local, thêm mật khẩu rồi chạy lại `make run`, mở `http://127.0.0.1:8080/admin` (user `admin`, mật khẩu `thu-local`). Phải dùng đúng `127.0.0.1`, không phải `localhost`, vì trang này kiểm origin:

```sh
echo "ADMIN_PASSWORD_HASH='$(htpasswd -nbBC 10 "" thu-local | tr -d ':\n')'" >> .env
```

Những thứ **tắt** khi chạy theo mẫu `.env`: đăng nhập Google (503, thiếu `GOOGLE_CLIENT_IDS`), push. Muốn thử app với backend thì dùng môi trường **dev** trên VPS, không trỏ app vào máy này ([README §Môi trường](../README.md#môi-trường)).

Test và kiểm tra:

```sh
go test ./internal/feature/user/auth -run TestRefresh -v    # một nhóm test
make test                                      # tất cả
make ci                                        # giống hệt CI, chạy trước khi push
```

Bắt đầu lại từ đầu: dừng server, xóa thư mục `data/db/` (ảnh ở `data/images/` giữ lại được).

## 9. Deploy

Deploy ở đây nghĩa là: build ra một file chạy cho Linux, chép lên VPS, trỏ môi trường sang file đó, restart service. Hằng ngày GitHub Actions làm hết.

```mermaid
flowchart TB
  A["Merge PR vào main"] --> B["CI: lint, test, quét lỗ hổng<br/>(đang tạm tắt cho main)"]
  B --> C["Build binary Linux"]
  C --> D["Deploy dev"]
  D --> E{"smoke test"}
  E -->|đỏ| R["Tự quay về bản trước"]
  E -->|xanh| OK["dev chạy bản mới"]
  OK -.->|"khi muốn release:<br/>PR main vào release (chưa deploy gì)"| V["PR chỉ sửa file VERSION<br/>vào nhánh release"]
  V --> B2["CI, build một lần, tạo tag"]
  B2 --> QA["Deploy qa + smoke"]
  QA --> AP["Bạn bấm Approve"]
  AP --> PR["Deploy prod + smoke<br/>đúng binary đã chạy ở qa"]
```

| Bạn muốn | Làm |
|---|---|
| Đưa code lên dev | Merge PR vào `main` |
| Đưa lên qa rồi prod | [runbook §6.2](ops/runbook.md#62-release-lên-qa--prod) |
| Quay về bản trước | GitHub → Actions → `redeploy` → `rollback` ([runbook §6.3](ops/runbook.md#63-deploy-lại--rollback-bằng-actions)) |
| Deploy tay khi Actions hỏng | `deploy/scripts/release/deploy.sh dev`; rollback: thêm `--rollback` |
| Xem log | `/admin/monitor/logs`, hoặc `ssh pokepoke journalctl -u pokepoke-backend@dev -n 50 --no-pager` |
| Đổi cấu hình / secret | Sửa file trên Mac rồi `deploy/scripts/secrets/secrets.sh install` ([runbook §5](ops/runbook.md#5-secret-trên-mac)) |
| Dựng VPS mới | `deploy/scripts/setup/provision.sh` ([runbook §2](ops/runbook.md#2-kịch-bản-b-vps-cũ-đã-chết-hoặc-dựng-vps-mới)) |

Trên VPS, mỗi môi trường chỉ là một symlink (lối tắt) tới một bản build, nên rollback là đổi symlink rồi restart, không build lại. Ví dụ với prod:

```
/opt/pokepoke/releases/v1.2.0/pokepoke-backend     các bản đã build (dùng chung)
/opt/pokepoke/prod/current  -> ../releases/v1.2.0  đang chạy
/opt/pokepoke/prod/previous -> ../releases/v1.1.0  để rollback
/etc/pokepoke/prod.env                             cấu hình + secret
/var/lib/pokepoke/prod/pokepoke.db                 dữ liệu, không bị deploy đụng tới
```

**Smoke test** (`deploy/scripts/release/smoke.sh`) gọi vài endpoint thật ngay sau deploy. Rollback chỉ đổi binary, không lùi database: vì vậy migration luôn phải chạy được với cả bản code cũ.

## 10. Thứ tự đọc code

Đi theo một request, đừng đọc theo bảng chữ cái. Comment tiếng Việt trong code giải thích lý do và so với Android.

1. `cmd/server/main.go`: trình tự khởi động và tắt. Rồi đọc lướt `services.go` → `routes.go` → `jobs.go` cùng thư mục: mọi thứ được tạo và nối ở đó, chưa cần hiểu hết.
2. `internal/platform/server/server.go`, rồi `internal/platform/httpx/`: router, middleware, định dạng lỗi.
3. `internal/feature/pokemon/http.go` → `service.go` → `service_list.go`: endpoint đơn giản nhất, danh sách.
4. `internal/platform/db/queries/pokemon.sql` → `internal/platform/db/catalog.go` → `internal/platform/db/db.go`: SQL và cách gọi.
5. `internal/feature/pokemon/service_detail.go`, `service_detail_refresh.go` + `internal/feature/pokemon/pokeapi/`: cache và gọi API ngoài. Phần khó nhất; bỏ qua `background` ở lần đầu cũng được.
6. `internal/feature/user/auth/`: `http.go` → `http_middleware.go` → `service_google.go` → `service_session.go` → `token.go`.
7. `internal/feature/user/favourite/`: một tính năng trọn vẹn trong hai file ngắn, để kiểm lại mình đã hiểu.
8. Job: `internal/feature/pokemon/sync_job.go` → `internal/feature/pokemon/images/job.go` → `internal/feature/crm/push/job.go`.
9. Một thao tác có tiền: `internal/feature/money/credit/service_apply.go` → `internal/feature/explore/rewards/`. Xem cách gộp nhiều việc vào một transaction ([design.md §13.3](design.md#133-luật-chung)).
10. Còn lại khi cần: [internal/README.md](../internal/README.md).

Mỗi package có file `_test.go`: tên test mô tả hành vi, đọc danh sách tên test là cách nhanh để biết code phải làm gì.

Có thể bỏ qua: `internal/platform/db/sqlc/` (code sinh ra), `internal/admin/` (chỉ phục vụ trang web).

## 11. Thêm một tính năng

Ví dụ thêm ghi chú cho Pokémon:

1. Viết hợp đồng endpoint trong [api.md](api.md).
2. Thêm file migration mới trong `internal/platform/db/migrations/`, câu SQL trong `internal/platform/db/queries/`, chạy `make sqlc`.
3. Thêm hàm bọc trong `internal/platform/db/`.
4. Tạo package mới theo mẫu `internal/feature/user/favourite/`: service nhận interface, handler có `Register`.
5. Nối vào `cmd/server/`: tạo service trong `services.go`, thêm `Register` vào `routes.go`, có job nền thì thêm vào `jobs.go`.
6. Viết test với `httptest`, chạy `make ci`, mở PR.
