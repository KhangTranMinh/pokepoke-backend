# Lộ trình: backend, web và app

> Kế hoạch viết 2026-12-24, trước khi làm. Cả 6 đợt đã xong ở backend; task thật: [tasks.md](../tasks.md#phase-3-quiz-credit-chatbot-kho-quà-thanh-toán-crm).

## Cách chạy song song

Mỗi đợt có 3 bước:

1. **Chốt API** (làm trước, một mình): viết endpoint, JSON mẫu và mã lỗi vào `docs/api.md` của backend.
2. **Làm song song:** backend + web làm thật. App làm giao diện với mock là chính các JSON mẫu đó.
3. **Ghép:** app đổi mock sang API thật ở môi trường dev, sửa chỗ lệch, bật công tắc tính năng cho tài khoản test.

Quy tắc:

- API đã chốt mà cần đổi thì sửa `api.md` trước, rồi cả hai bên sửa theo.
- Trong một repo vẫn làm từng task một. Song song là giữa các repo.
- Tối đa 2 luồng cùng lúc, vì mọi PR đều chờ một người review và merge.
- Android làm trước, iOS theo sau khi màn Android đã được duyệt. iOS không phải sửa lại nhiều lần.

## Đợt 0: Nền

Hợp đồng: [api.md](../api.md) §13–§15.

| | Việc |
|---|---|
| Backend | API tính năng bật/tắt; sổ credit (số dư, lịch sử, tặng 20 lần đầu); nhận và lưu sự kiện |
| Web admin | Trang tính năng; trang credit của user, có cộng credit; trang xem sự kiện |
| App | Đọc cờ tính năng; hiện số credit trong màn Me; bộ gửi sự kiện (phiên, màn hình, lưu tạm khi mất mạng); công tắc tắt theo dõi hành vi |
| Thử nghiệm | Màn "Hello" bằng CMP nhúng vào cả Android và iOS |

**Xong khi:** tắt một cờ trên web thì app ẩn tính năng; cộng credit trên web thì app thấy số mới; màn CMP mở được trên hai app.

## Đợt 1: Quiz

| | Việc |
|---|---|
| Backend | Tạo bóng đen từ ảnh có sẵn; API lấy quiz ngẫu nhiên và chấm; giới hạn 10 câu/ngày; cộng credit. Chừa sẵn cột số lần thử cho đợt 4 |
| Web admin | Tạo quiz, tạo hàng loạt, xem trước, bật/tắt |
| App | Màn quiz, kết quả đúng/sai, lộ ảnh, hết lượt, hết quiz |

**Xong khi:** quiz tạo trên web chơi được trong app, credit tăng đúng một lần.

## Đợt 2: Chatbot

| | Việc |
|---|---|
| Backend | Bộ rule; API chat; trừ credit, chống trừ trùng |
| Web admin | Danh sách mẫu câu, ô thử câu và xem bubble |
| App | Nút nổi, kiểm tra đăng nhập, màn chat, 7 loại bubble, nút gợi ý, hiệu ứng đang nhập, hết credit |

Nút "Nạp credit" ẩn bằng cờ cho đến đợt 4.

**Xong khi:** một câu gõ trên web và trong app trả cùng kết quả.

## Đợt 3: Kho quà

| | Việc |
|---|---|
| Backend | Lấy ảnh thẻ từ TCGdex; quà, giỏ, checkout trong một transaction; test 100 người tranh 1 quà |
| Web admin | Quản lý quà, số lượng, giá, đơn đã đổi |
| Trang CMP | Danh sách, giỏ, checkout. Repo `pokepoke-crossplatform`, chạy mock được không cần app |
| App | Cầu nối gọi API (`HostApi`), truyền ngôn ngữ và giao diện, kiểm tra đăng nhập trước khi mở |

**Đợt 3b:** Bộ sưu tập thẻ bằng Flutter, làm sau khi trang CMP chạy ổn. Backend chỉ thêm một API.

**Xong khi:** hai máy cùng checkout món cuối, một máy thành công, máy kia báo hết và không mất credit.

## Đợt 4: Thanh toán và gói

| | Việc |
|---|---|
| Backend | Thẻ ảo, cổng thanh toán giả, giao dịch, nạp credit, gói tháng/năm, job gia hạn, chế độ test |
| Web | Trang thanh toán responsive |
| Web admin | Danh sách và chi tiết thẻ ảo; gói đã mua; giao dịch, hoàn tiền; tài khoản test |
| App | Trang nạp credit và mua gói; mở Custom Tab / Safari và nhận deeplink; lịch sử giao dịch; gói hiện tại, hủy gia hạn |
| App, quyền lợi | Avatar Pokémon, khung avatar, giao diện theo hệ, đổi icon (iOS), trả lời lại quiz, giá đã giảm trong kho quà |

Chia hai phần: **4a** nạp credit, **4b** gói và quyền lợi. Trang thanh toán thử được bằng trình duyệt, không cần app.

**Xong khi:** mua gói tháng ở chế độ test, xem được 6 lần gia hạn, không lần nào thu trùng.

## Đợt 5: CRM mini

| | Việc |
|---|---|
| Backend | Tính journey và phễu; nhóm user; chiến dịch; in-app; push theo user; nhóm đối chứng |
| Web admin | Dòng thời gian, sơ đồ luồng, phễu, nhóm user, chiến dịch, báo cáo; nút tạo dữ liệu giả ở dev |
| App | Hiện in-app, thấy header có tin mới thì tải; tắt nhận tin; Android đăng ký FCM token |

Chia ba phần: **5a** tracking và journey (chỉ cần backend + web), **5b** in-app, **5c** push Android.

**Xong khi:** bỏ quà vào giỏ rồi rời đi, tài khoản test nhận đúng một tin; đã đổi quà thì không nhận.

## Hoãn lại

- Phase 2 trong `docs/tasks.md`: email + OTP, 2FA, Docker.
- D15 (backup liên tục lên R2) không phụ thuộc đợt nào, làm xen lúc nào cũng được. Nên xong trước đợt 4, vì từ đó dữ liệu có thêm giao dịch.
- D21 (diễn tập dựng lại VPS) do chủ dự án chạy.
