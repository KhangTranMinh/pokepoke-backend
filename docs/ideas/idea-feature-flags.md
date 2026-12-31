# Bật/tắt tính năng từ dashboard

## Mục tiêu

Mở tính năng mới cho một nhóm nhỏ trước, và tắt ngay khi có lỗi mà không cần phát hành lại app.

## Đã chốt

- Có trang bật/tắt tính năng trên dashboard.

Các phần bên dưới là **đề xuất**.

## Mỗi tính năng có

| Thiết lập | Ví dụ |
|---|---|
| Tên | `rewards`, `chatbot`, `quiz`, `subscription`, `collection_flutter`, `crm_inapp` |
| Bật/tắt chung | Tắt là tắt với mọi người, ưu tiên cao nhất |
| Nền tảng | Android, iOS |
| Phiên bản app tối thiểu | 1.8.0 |
| Tài khoản được bật riêng | Tài khoản test |
| Tỉ lệ mở | 0% đến 100% user |

Thứ tự xét: tắt chung → nền tảng và phiên bản → tài khoản bật riêng → tỉ lệ mở.

## Quy tắc

- Danh sách tính năng khai báo trong code, dashboard chỉ đổi thiết lập.
- Một user luôn nhận cùng một kết quả khi tỉ lệ mở không đổi. Tăng tỉ lệ thì người đã có vẫn giữ.
- App lấy thiết lập khi mở và khi quay lại sau một lúc. Mất mạng thì dùng bản lưu gần nhất. Chưa có bản nào thì coi như tắt.
- **Server cũng kiểm tra**, không chỉ ẩn nút trên app.
- Tắt khi user đang ở trong trang: báo "Tính năng tạm dừng" và quay về màn trước, không làm app lỗi.
- Tắt mua hàng không ảnh hưởng gói đã mua: quyền lợi và gia hạn vẫn chạy.
- Mỗi thay đổi có lịch sử: ai đổi, lúc nào, từ gì sang gì.

## Kỹ thuật

- Đã có sẵn `GET /v1/app-config` và trang App trong `/admin` với lịch sử thay đổi. Dùng lại cách làm này.
- API hiện cho lưu tạm 5 phút và không cần đăng nhập. Thiết lập theo user cần API riêng, đề xuất `GET /v1/features`, không lưu tạm chung.
- User chưa đăng nhập thì tính tỉ lệ theo ID cài đặt.

## Còn mở

- Sau khi mở 100% và chạy ổn, có gỡ thiết lập khỏi code không? Đề xuất: có, để code không rối.
