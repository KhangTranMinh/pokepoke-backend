# Pokepoke: tổng quan ý tưởng mới

> Cập nhật 2026-12-25. **Cả 6 đợt đã có hợp đồng ([../api.md](../api.md) §13–§22), kế hoạch ([../plan.md](../plan.md) §13) và task** ([../tasks.md](../tasks.md); app ở repo riêng). Thư mục này giữ ý tưởng và lý do; khác nhau thì theo các file trên. Trong mỗi file, **Đã chốt** là điều chủ dự án đã quyết; **Đề xuất** là gợi ý, còn đổi được; **Còn mở** là điều cần quyết trước khi viết task.

Đọc theo thứ tự: file này → [roadmap.md](roadmap.md) (thứ tự làm, việc của từng bên) → [wave-0-tasks.md](wave-0-tasks.md) và [wave-0-api.md](wave-0-api.md) (đợt 0). Bộ mẫu câu chatbot: [chat-rules.json](chat-rules.json).

| File | Ý tưởng | Trạng thái |
|---|---|---|
| [idea-quiz.md](idea-quiz.md) | Mini game đoán tên Pokémon qua bóng đen, đúng thì được credit | Hướng chính đã chốt |
| [idea-rewards.md](idea-rewards.md) | Kho quà ảo số lượng có hạn, đổi bằng credit | Hướng chính đã chốt |
| [idea-chatbot.md](idea-chatbot.md) | Chatbot Pokémon chạy theo mẫu câu, nhiều loại bubble | Hướng chính đã chốt |
| [idea-payments.md](idea-payments.md) | Nạp credit, gói tháng/năm, thanh toán giả lập bằng thẻ ảo | Hướng chính đã chốt, cần duyệt giá |
| [idea-crm.md](idea-crm.md) | CRM mini: tracking, user journey, nhóm user, chiến dịch push và in-app, đo hiệu quả | Hướng chính đã chốt |
| [idea-feature-flags.md](idea-feature-flags.md) | Bật/tắt tính năng từ dashboard | Hướng chính đã chốt |
| [idea-others.md](idea-others.md) | Gửi email, thông báo trên iOS, bỏ chặn màn chi tiết | Mới trao đổi |

## Quan hệ giữa các ý tưởng

- **Quiz tạo ra credit. Chatbot và kho quà tiêu credit.** Cả hai đều cần phần credit có trước.
- **Bật/tắt tính năng** nên có trước, để các phần mới đều nằm sau công tắc.
- **CRM mini** dùng sự kiện từ quiz, giỏ quà, thanh toán và gói, nên cần các phần đó ghi sự kiện ngay từ đầu.
- **Nạp tiền** là nguồn credit thứ hai. Chỉ có một loại credit, một số dư. **Gói subscription** không tặng credit, chỉ giảm giá đổi thẻ, cho trả lời lại câu sai, và mở khung avatar, giao diện theo hệ, đổi icon app (chỉ iOS).

## Bảng credit (đề xuất, đặt trong cấu hình để dễ chỉnh)

| Việc | Credit |
|---|---|
| Tặng khi dùng lần đầu (một lần mỗi tài khoản) | +20 |
| Trả lời đúng một quiz | +10 |
| Trả lời lại đúng (chỉ khi có gói) | +5 |
| Trả lời sai | 0 |
| Hỏi chatbot một câu được trả lời | -1 |
| Đổi thẻ thường / hiếm / rất hiếm | -100 / -300 / -500 |

Tối đa 10 quiz mỗi ngày, tức nhiều nhất 100 credit: đủ một thẻ thường, hoặc 100 câu hỏi. Thẻ rất hiếm cần ít nhất 5 ngày.

## Công nghệ từng phần

| Phần | Cách làm | Trạng thái |
|---|---|---|
| Quiz, chatbot, mua gói, giao diện | Native ở từng app | Đề xuất |
| Trang đổi quà | Compose Multiplatform | Đã chốt |
| Trang thanh toán | Web, mở bằng Custom Tab / SFSafariViewController | Đã chốt |
| Bộ sưu tập thẻ | Flutter, để thử và so sánh. Làm sau trang đổi quà | Đã chốt |

## Repo

| Repo | Nội dung |
|---|---|
| `pokepoke-backend` | API, trang `/admin`, trang thanh toán web |
| `pokepoke-android`, `pokepoke-ios` | App native |
| `pokepoke-crossplatform` (mới) | `cmp/rewards` và `flutter/collection` |

## Trang trong `/admin`

- Mẫu câu chatbot (chỉ xem, có ô thử câu)
- Thẻ ảo (danh sách, chi tiết trừ tiền)
- Gói đã mua, giao dịch, hoàn tiền, tài khoản test
- Quiz
- Quà, kho, đơn đã đổi
- Credit của user (lịch sử, cộng credit)
- Sự kiện (xem tracking chạy đúng chưa)
- CRM: user journey (dòng thời gian, sơ đồ luồng, phễu), hồ sơ user, nhóm user, chiến dịch, báo cáo
- Bật/tắt tính năng

## Hiện trạng liên quan

- Backend: Go + SQLite, một kết nối ghi duy nhất, mỗi môi trường một process giới hạn 200 MB RAM, VPS 1 GB.
- Đã có: danh sách, chi tiết và ảnh Pokémon, tìm tên gần đúng, đăng nhập Google, trang `/admin` có đăng nhập.
- Chưa có dữ liệu: chiêu thức, khắc chế hệ, nơi xuất hiện, màu sắc, mô tả.
- Migration mới nhất là 007. `docs/tasks.md` đang ghi B16 dùng `007_email_otp.sql` và B17 dùng 008: cần đánh số lại.
