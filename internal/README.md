# `internal/`: folder nào làm gì

Chia theo **người dùng của code**: phục vụ app, phục vụ người vận hành, hay làm nền cho cả hai. Sơ đồ và thứ tự đọc: [docs/code-tour.md](../docs/code-tour.md).

## `feature/`: phục vụ app

Giống module `feature/*` bên Android. Phần lớn có `handler` (nhận HTTP) và `service` (nghiệp vụ).

| Package | Làm gì | App dùng qua |
|---|---|---|
| `pokemon` | Danh sách, chi tiết, tìm kiếm; job sync từ PokeAPI | `GET /v1/pokemon...` |
| `pokemon/pokeapi` | Client gọi PokeAPI, DTO, mapper | |
| `pokemon/search` | Thuật toán tìm gần đúng, chạy trong RAM | |
| `pokemon/images` | Tải ảnh Pokémon, tạo thumbnail | `GET /images/...` (trên VPS do Caddy trả) |
| `auth` | Đăng nhập Google, token, phiên, tài khoản | `/v1/auth/...`, `/v1/me` |
| `favourite` | Pokémon yêu thích | `/v1/me/favourites` |
| `push` | Gửi Pokémon ngẫu nhiên theo lịch | Thông báo FCM |
| `heartbeat` | App báo đang hoạt động | `POST /v1/heartbeat` |
| `journey` | Hành trình user cho `/admin/journeys`: luồng, phễu, dòng thời gian; dữ liệu giả ở local / dev | (chỉ admin) |
| `segment` | Nhóm user theo điều kiện VÀ / HOẶC cho `/admin/segments` và chiến dịch | (chỉ admin) |
| `campaign` | Chiến dịch CRM: tin in-app và push theo user, `/admin/campaigns` (kể cả báo cáo), header `X-InApp-Pending` | `/v1/me/inapp-messages`, `/v1/me/message-preferences`, job `campaigns`, `campaign push` (30 giây) |
| `appconfig` | Phiên bản app tối thiểu; app quá cũ nhận 426 | `GET /v1/app-config` |
| `events` | Sự kiện sử dụng: nhận từ app, server tự ghi cùng transaction, giữ 90 ngày | `POST /v1/events` |
| `credit` | Sổ credit: số dư, lịch sử, tặng lần đầu | `GET /v1/me/credit...` |
| `quiz` | Đoán Pokémon qua bóng đen: tạo bóng đen, chấm điểm, cộng credit | `/v1/quizzes/...` |
| `rewards` | Kho quà: thẻ bài đổi bằng credit, ảnh thẻ (`rewards/tcgdex`: client TCGdex) | `GET /v1/rewards` |
| `payment` | Thanh toán giả lập: interface `Gateway` và bản giả trừ tiền 8 thẻ ảo (không có tiền thật) | `GET /v1/payments/products`, `POST` / `GET /v1/payments/orders`, trang `/pay/{mã}`, job `payments` |
| `appearance` | Avatar Pokémon, khung, giao diện, icon app; phần gói còn cho dùng | `GET` / `PUT /v1/me/appearance` |
| `chat` | Chatbot theo mẫu câu (`rules.json`), chỉ mục Pokémon trong RAM | `GET /v1/chat/intro`, `POST /v1/chat` |
| `flags` | Bật / tắt tính năng theo nền tảng, phiên bản, user, tỉ lệ mở | `GET /v1/features` |

## `admin/`: trang web `/admin`

Chỉ người vận hành mở bằng trình duyệt; app không gọi. Đọc sau cùng cũng được.

| Package | Làm gì |
|---|---|
| `admin` | Chỉ nối dây: dựng các trang, đăng ký route |
| `admin/auth` | Đăng nhập, phiên, CSRF |
| `admin/ui` | Khung trang (layout, `Screen`); phần dùng chung theo loại: `menu/`, `table/`, `form/`, `widget/`, `format/` |
| `admin/pages/<nhóm>/<trang>` | Mỗi trang một package (Go, `*.html`, test); nhóm trùng nhóm trên menu; trang không import trang khác |
| `admin/tests` | Test nhìn cả dashboard (menu, hộp thoại, cấu trúc) |
| `admin/testsupport/*` | Đồ dùng cho test: dựng server, dữ liệu mẫu, bản giả |

## `platform/`: nền dùng chung

Giống module `core/*` bên Android. Không chứa nghiệp vụ.

| Package | Làm gì |
|---|---|
| `config` | Đọc biến môi trường |
| `server` | Router, health check, dừng server êm |
| `httpx` | Middleware, định dạng JSON và lỗi |
| `db` | Mở SQLite, migration, câu SQL (`db/sqlc` là code sinh ra, không sửa tay) |
| `clock` | Đồng hồ, thay được khi test |
| `monitor/jobstatus` | Job nền ghi trạng thái vào đây để `/admin` hiển thị |
| `monitor/logbuf` | Giữ các dòng log gần nhất trong RAM |
| `monitor/traffic` | Đếm request theo route |
| `monitor/machine` | Bộ nhớ, ổ đĩa, bản backup gần nhất |

## Code mới đặt ở đâu

1. App gọi tới hoặc nhận kết quả → `feature/<tên>`. Chỉ một tính năng dùng → folder con của tính năng đó.
2. Chỉ để hiện trên `/admin` → `admin/`.
3. Nhiều nhóm cùng cần và không chứa nghiệp vụ → `platform/`.

Chiều import: `admin` → `feature` → `platform`, không đi ngược. `cmd/server/main.go` nối tất cả lại.
