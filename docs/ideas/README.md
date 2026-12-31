# Ý tưởng Phase 3

> **Cả 6 đợt đã làm xong ở backend.** Bản đang chạy: [api.md](../api.md) §13–§22 và [design.md](../design.md) §13; khác nhau thì theo hai file đó. Thư mục này giữ ý tưởng ban đầu và lý do (viết 2026-12-24, 2026-12-25), không cập nhật theo code. Trong mỗi file: **Đã chốt** là điều chủ dự án đã quyết, **Đề xuất** là gợi ý lúc đó, **Còn mở** là điều chưa quyết lúc đó.

Thứ tự các đợt: [roadmap.md](roadmap.md).

| File | Ý tưởng | Trạng thái |
|---|---|---|
| [idea-quiz.md](idea-quiz.md) | Mini game đoán tên Pokémon qua bóng đen, đúng thì được credit | Đã làm |
| [idea-rewards.md](idea-rewards.md) | Kho quà ảo số lượng có hạn, đổi bằng credit | Đã làm |
| [idea-chatbot.md](idea-chatbot.md) | Chatbot Pokémon chạy theo mẫu câu, nhiều loại bubble | Đã làm |
| [idea-payments.md](idea-payments.md) | Nạp credit, gói tháng/năm, thanh toán giả lập bằng thẻ ảo | Đã làm |
| [idea-crm.md](idea-crm.md) | CRM mini: tracking, user journey, nhóm user, chiến dịch push và in-app, đo hiệu quả | Đã làm |
| [idea-feature-flags.md](idea-feature-flags.md) | Bật/tắt tính năng từ dashboard | Đã làm |
| [idea-others.md](idea-others.md) | Gửi email, thông báo trên iOS, bỏ chặn màn chi tiết | Chưa chốt, chưa làm |

## Quan hệ giữa các ý tưởng

- **Quiz tạo ra credit. Chatbot và kho quà tiêu credit.** Cả hai đều cần phần credit có trước.
- **Bật/tắt tính năng** nên có trước, để các phần mới đều nằm sau công tắc.
- **CRM mini** dùng sự kiện từ quiz, giỏ quà, thanh toán và gói, nên cần các phần đó ghi sự kiện ngay từ đầu.
- **Nạp tiền** là nguồn credit thứ hai. Chỉ có một loại credit, một số dư. **Gói subscription** không tặng credit, chỉ giảm giá đổi thẻ, cho trả lời lại câu sai, và mở khung avatar, giao diện theo hệ, đổi icon app (chỉ iOS).

## Bảng credit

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

| Phần | Cách làm |
|---|---|
| Quiz, chatbot, mua gói, giao diện | Native ở từng app |
| Trang đổi quà | Compose Multiplatform |
| Trang thanh toán | Web, mở bằng Custom Tab / SFSafariViewController |
| Bộ sưu tập thẻ | Flutter, để thử và so sánh. Làm sau trang đổi quà |

## Repo

| Repo | Nội dung |
|---|---|
| `pokepoke-backend` | API, trang `/admin`, trang thanh toán web |
| `pokepoke-android`, `pokepoke-ios` | App native |
| `pokepoke-crossplatform` | `cmp/rewards` và `flutter/collection` |
