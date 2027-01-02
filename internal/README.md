# `internal/`: folder nào làm gì

Chia theo **người dùng của code**: phục vụ app, phục vụ người vận hành, hay làm nền cho cả hai. Sơ đồ và thứ tự đọc: [docs/code-tour.md](../docs/code-tour.md).

## `feature/`: phục vụ app

Giống module `feature/*` bên Android. Phần lớn có `handler` (nhận HTTP) và `service` (nghiệp vụ).

Tính năng xếp theo nhóm: `feature/<nhóm>/<tên>`. Test `internal/feature/structure_test.go` chặn tính năng nằm ngoài nhóm.

Tên file trong một tính năng (`internal/feature/structure_test.go` kiểm):

| File | Làm gì |
|---|---|
| `http.go` | Đầu vào: nhận request của app. Không có nếu chỉ admin dùng |
| `http_<việc>.go` | Đầu vào HTTP khác: middleware, trang web (`http_middleware.go`, `http_pay_page.go`) |
| `service.go` | Khai báo `Service`: field, `NewService`, interface nó cần. Service ngắn thì để luôn các hàm ở đây (`favourite`, `appearance`) |
| `service_<việc>.go` | Các hàm của `Service`, mỗi việc một file; giống file extension của Kotlin / Swift |
| `job.go`, `<việc>_job.go` | Đầu vào thứ hai: chạy theo giờ, không cần request |
| Tên khác | Phần hỗ trợ, không phải hàm của `Service`: kiểu dữ liệu, luật, phép tính (`definition.go`, `flow.go`) |
| Folder con | Công cụ tính năng này gọi tới, không có `Service` |

Đọc một request theo thứ tự: `http.go` → `service_<việc>.go` → `platform/db`. Vài đuôi có nghĩa riêng với Go: `_test.go` là file test (nên "gửi thử" là `service_test_send.go`, không phải `service_send_test.go`); `_ios.go`, `_android.go`, `_linux.go` chỉ được biên dịch cho đúng hệ điều hành đó.

### `pokemon`: dữ liệu Pokémon, nhiều tính năng cùng đọc nên không thuộc nhóm nào

| Package | Làm gì | App dùng qua |
|---|---|---|
| `pokemon` | Danh sách, chi tiết, tìm kiếm; job sync từ PokeAPI | `GET /v1/pokemon...` |
| `pokemon/pokeapi` | Client gọi PokeAPI, DTO, mapper | |
| `pokemon/fuzzy` | Thuật toán so tên gần đúng, chạy trong RAM | |
| `pokemon/images` | Tải ảnh Pokémon, tạo thumbnail | `GET /images/...` (trên VPS do Caddy trả) |

### `chatbot`: đứng riêng vì sẽ lớn thêm khi dùng AI

| Package | Làm gì | App dùng qua |
|---|---|---|
| `chatbot` | Chatbot theo mẫu câu (`rules.json`), chỉ mục Pokémon trong RAM | `GET /v1/chatbot/intro`, `POST /v1/chatbot` |

### `user/`: tài khoản và những gì của riêng một người

| Package | Làm gì | App dùng qua |
|---|---|---|
| `auth` | Đăng nhập Google, token, phiên, tài khoản | `/v1/auth/...`, `/v1/me` |
| `account` | Tìm và đếm tài khoản cho `/admin` | |
| `appearance` | Avatar Pokémon, khung, giao diện, icon app; phần gói còn cho dùng | `GET` / `PUT /v1/me/appearance` |
| `favourite` | Pokémon yêu thích | `/v1/me/favourites` |
| `heartbeat` | App báo đang hoạt động | `POST /v1/heartbeat` |

### `explore/`: những thứ mở từ tab Explore của app

| Package | Làm gì | App dùng qua |
|---|---|---|
| `quiz` | Đoán Pokémon qua bóng đen: tạo bóng đen, chấm điểm, cộng credit | `/v1/quizzes/...` |
| `rewards` | Kho quà: thẻ bài đổi bằng credit, ảnh thẻ, giỏ, đổi quà, bộ sưu tập (`rewards/tcgdex`: client TCGdex) | `GET /v1/rewards`, `/v1/me/cart...`, `/v1/me/checkout`, `/v1/me/rewards` |

### `money/`: tiền và credit

| Package | Làm gì | App dùng qua |
|---|---|---|
| `payment` | Thanh toán giả lập: interface `Gateway` và bản giả trừ tiền 8 thẻ ảo (không có tiền thật); nạp credit, gói, gia hạn, hoàn tiền | `/v1/payments/...`, trang `/pay/{mã}` |
| `credit` | Sổ credit: số dư, lịch sử, tặng lần đầu | `GET /v1/me/credit...` |

### `crm/`: hiểu người dùng và gửi tin cho họ

| Package | Làm gì | App dùng qua |
|---|---|---|
| `events` | Sự kiện sử dụng: nhận từ app, server tự ghi cùng transaction, giữ 90 ngày | `POST /v1/events` |
| `segment` | Nhóm user theo điều kiện VÀ / HOẶC cho `/admin/crm/segments` và chiến dịch | (chỉ admin) |
| `journey` | Hành trình user cho `/admin/crm/journeys`: luồng, phễu, dòng thời gian; dữ liệu giả ở local / dev | (chỉ admin) |
| `campaign` | Chiến dịch CRM: tin in-app và push theo user, `/admin/crm/campaigns` (kể cả báo cáo), header `X-InApp-Pending` | `/v1/me/inapp-messages`, `/v1/me/message-preferences`, thông báo FCM |
| `push` | Gửi Pokémon ngẫu nhiên theo lịch; nhận FCM token của máy; nơi duy nhất gọi FCM | Thông báo FCM, `/v1/me/devices/{installationId}/push-token` |

### `release/`: bản app nào được thấy gì

| Package | Làm gì | App dùng qua |
|---|---|---|
| `flags` | Bật / tắt tính năng theo nền tảng, phiên bản, user, tỉ lệ mở | `GET /v1/features` |
| `appconfig` | Phiên bản app tối thiểu; app quá cũ nhận 426 | `GET /v1/app-config` |

## `admin/`: trang web `/admin`

Chỉ người vận hành mở bằng trình duyệt; app không gọi. Đọc sau cùng cũng được.

| Package | Làm gì |
|---|---|
| `admin` | Chỉ nối dây: dựng các trang, đăng ký route |
| `admin/auth` | Kiểm tra và bảo vệ, không có HTML: so mật khẩu, phiên, CSRF, tài khoản nhân viên, chặn khu không được phép |
| `admin/sharedui` | Khung trang (layout, `Screen`); phần dùng chung theo loại: `menu/`, `table/`, `form/`, `widget/`, `format/` |
| `admin/pages/login`, `admin/pages/home`, `admin/pages/staff` | Ba trang không thuộc khu nào: form đăng nhập (trang duy nhất mở được khi chưa đăng nhập); chọn khu sau khi đăng nhập; quản lý tài khoản nhân viên (chỉ admin) |
| `admin/pages/<khu>/<trang>` | Mỗi trang một package (Go, `*.html`, test); trang không import trang khác |
| `admin/tests` | Test nhìn cả dashboard (menu, hộp thoại, cấu trúc) |
| `admin/testsupport/*` | Đồ dùng cho test: dựng server, dữ liệu mẫu, bản giả |

Năm khu, chia theo ai dùng (mỗi tài khoản nhân viên vào đúng một khu):

| Khu | Để làm gì |
|---|---|
| `monitor` | Server có khỏe không |
| `operations` | Vận hành app hằng ngày: user, thiết bị, quiz, chatbot, quà |
| `crm` | Hành vi user và chiến dịch gửi tin |
| `release` | Ai thấy tính năng nào, bản app nào còn dùng được |
| `money` | Credit, giao dịch, gói, thẻ thử |

Code `.go` ở đây vẫn chạy trên server. Chỉ `.html`, `.css`, `.js` là phần trình duyệt nhận; ngoài `admin/`, repo chỉ còn một chỗ có giao diện web là trang trả tiền `feature/money/payment/templates/`.

**Trang đi qua service, không đọc hay ghi database trực tiếp** (`tests/layers_test.go` kiểm):

```
App      →  API (feature/.../http.go)  ┐
                                       ├→  service (feature/)  →  platform/db
Browser  →  trang (admin/pages/)       ┘
```

- Trang: đọc form, gọi service, hiển thị. Nghiệp vụ và phép tính nằm ở service (số liệu cho admin: `service_stats.go`).
- Service nằm ở `feature/`, kể cả service chỉ admin dùng (`segment`, `journey`), vì nó nói về dữ liệu của app. Ngoại lệ duy nhất: `admin/auth/staff_accounts.go`, vì tài khoản nhân viên là chuyện của chính `/admin`, app không biết tới.
- Trang được dùng kiểu dữ liệu như `db.User`, không được cầm `*db.DB`.
- Ngoại lệ: log, traffic, máy chủ, job nền không phải nghiệp vụ nên trang Monitor đọc thẳng từ `platform/monitor`.
- `sharedui` không biết tính năng nào.

Tên hàm trong `pages/` và `auth/` cho biết nó có phải route không (`tests/handlers_test.go` kiểm):

- `getPage`: mở trang chính, trang nào cũng có. Trang con: `getNewPage`, `getEditPage`...
- `post...`: gửi form. `Review` là bước xem lại, `Apply` là bước ghi thật.
- Hàm phụ không đặt tên theo hai kiểu trên.

## `platform/`: nền dùng chung

Giống module `core/*` bên Android. Không chứa nghiệp vụ.

| Package | Làm gì |
|---|---|
| `config` | Đọc biến môi trường |
| `server` | Router, health check, dừng server êm |
| `httpx` | Middleware, định dạng JSON và lỗi |
| `db` | Mở SQLite, migration, câu SQL (`db/sqlc` là code sinh ra, không sửa tay) |
| `clock` | Đồng hồ, thay được khi test |
| `text` | Viết giờ ISO-8601 cho JSON, số tiền VND |
| `monitor/jobstatus` | Job nền ghi trạng thái vào đây để `/admin` hiển thị |
| `monitor/logbuf` | Giữ các dòng log gần nhất trong RAM |
| `monitor/traffic` | Đếm request theo route |
| `monitor/machine` | Bộ nhớ, ổ đĩa, bản backup gần nhất |

## Code mới đặt ở đâu

1. App gọi tới hoặc nhận kết quả → `feature/<nhóm>/<tên>`. Chỉ một tính năng dùng → folder con của tính năng đó.
2. Chỉ để hiện trên `/admin` → `admin/`.
3. Nhiều nhóm cùng cần và không chứa nghiệp vụ → `platform/`.

Chiều import: `admin` → `feature` → `platform`, không đi ngược. `cmd/server/` nối tất cả lại.
