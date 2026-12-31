# Kho quà: đổi credit lấy thẻ bài

## Mục tiêu

User dùng credit đổi quà ảo là thẻ bài Pokémon. Số lượng quà có hạn, để học cách xử lý khi hai user cùng thêm một quà vào giỏ, cùng checkout và chỉ một người thành công.

## Đã chốt

- Quà là quà ảo: ảnh thẻ bài Pokémon.
- Danh sách quà có giới hạn số lượng.
- Có giỏ hàng và checkout.
- **Thêm vào giỏ không giữ chỗ.** Ai checkout thành công trước thì được quà.
- **Mỗi user đổi tối đa 1 thẻ mỗi loại.**
- **Quản lý quà trên dashboard**, giống cách tạo quiz.
- Trang đổi quà (danh sách, giỏ, checkout) làm bằng **Compose Multiplatform**, dùng chung cho hai app, để thử khả năng tích hợp cross-platform.
- App chính kiểm tra đăng nhập **trước khi mở** trang đổi quà.
- **App chính gọi API** thay cho trang đổi quà.
- **Trang Bộ sưu tập** làm bằng **Flutter**, sau khi trang đổi quà chạy ổn. Chỉ xem thẻ đã đổi, có lật thẻ và hiệu ứng. App chính cũng gọi API thay. Code ở `pokepoke-crossplatform/flutter/collection`.

## Luồng chính

1. User xem kho quà: ảnh, giá credit, số lượng còn lại.
2. Thêm quà vào giỏ.
3. Checkout: server kiểm kho và credit, trừ cả hai, tạo đơn.
4. Thành công thì thẻ vào bộ sưu tập. Thất bại thì báo hết hàng hoặc thiếu credit.

## Tích hợp trang đổi quà vào hai app

App chính đưa cho trang một hàm gửi request chung:

```kotlin
interface HostApi {
    suspend fun send(method: String, path: String, body: String?): HostResponse
}
```

| Bên | Lo việc gì |
|---|---|
| App chính | Token, làm mới token, header phiên bản app, xử lý bản app quá cũ, cầu nối `HostApi` |
| Trang đổi quà | Đường dẫn API, đọc JSON, trạng thái màn hình, hiển thị |

- **Nhận từ app chính:** `HostApi`, ngôn ngữ, sáng/tối, màu theo hệ.
- **Trả về app chính:** mở nạp credit, đã đổi xong (cập nhật số dư), đóng.
- Token không ra khỏi app chính. Ở trong trang lâu, token hết hạn thì app chính tự làm mới rồi gọi lại.
- Phiên bị hủy hẳn: app chính đóng trang và mở đăng nhập. Giỏ lưu ở server nên không mất.
- Tải lại dữ liệu khi mở giỏ, khi quay lại app, khi kéo để làm mới.
- Code ở repo `pokepoke-crossplatform`, thư mục `cmp/rewards`, build ra thư viện Android và XCFramework cho iOS.

**Tiêu chí đánh giá sau khi làm:** dung lượng app tăng bao nhiêu, thời gian mở trang lần đầu, cuộn có mượt không, công sức viết cầu nối, thời gian build iOS.

## Giỏ hàng khi không giữ chỗ

- Giỏ luôn hiện số lượng còn lại mới nhất khi mở, và ghi rõ "chưa giữ chỗ".
- Món đã hết thì làm mờ trong giỏ, user tự bỏ ra rồi checkout phần còn lại.
- Có gói thì được giảm 5% (tháng) hoặc 10% (năm), xem [idea-payments.md](idea-payments.md). Giỏ hiện cả giá gốc và giá đã giảm.
- Giá tính theo lúc checkout. Giá đổi so với lúc thêm vào giỏ thì báo user xác nhận lại.

## Đề xuất: dashboard quà

- Thêm quà: tìm thẻ từ TCGdex, chọn thẻ, server tải ảnh về.
- Đặt giá credit, số lượng, bật/tắt.
- Sửa số lượng bằng cách cộng thêm hoặc bớt đi, không ghi đè, để không sai khi có người đang đổi.
- Xem danh sách đơn đã đổi.

## Đề xuất: xử lý tranh quà

Trong **một transaction**:

1. Trừ kho:

   ```sql
   UPDATE rewards SET stock = stock - 1
   WHERE id = ? AND stock > 0;
   ```

   Cập nhật được 1 dòng thì đi tiếp. 0 dòng là hết hàng, hủy toàn bộ.
2. Trừ credit nếu đủ số dư. Không đủ thì hủy toàn bộ.
3. Tạo đơn và ghi lịch sử credit.

Kèm theo:

- App gửi một mã chống trùng cho mỗi lần checkout. Bấm hai lần hoặc mạng gửi lại thì server trả kết quả cũ, không trừ lần hai.
- Database chặn đổi trùng bằng ràng buộc duy nhất trên (user, quà). Thẻ đã có thì nút đổi chuyển thành "Đã sở hữu".
- Giỏ có nhiều món: thiếu một món thì hủy cả đơn và báo món nào hết.
- Test: 100 user cùng tranh 1 quà, đúng 1 người thành công, kho không âm, 99 người còn lại không mất credit.

## Có cần Redis không?

Không bắt buộc. SQLite của backend chỉ có một kết nối ghi nên các lệnh ghi tự xếp hàng. Redis hợp khi có nhiều server hoặc lượng truy cập rất lớn.

Nếu muốn học Redis: làm bản SQL trước, sau đó làm bản Redis với cùng bộ test để so sánh.

## Nguồn ảnh thẻ bài

- **Đề xuất: TCGdex** (<https://www.tcgdex.dev>): miễn phí, không cần key, mỗi thẻ có link ảnh.
- **Tránh: pokemontcg.io.** Một trang đối thủ dẫn GitHub của họ rằng API này ngừng từ 2027-03-01. Chưa kiểm tra trực tiếp tại nguồn.
- Tải ảnh các thẻ đã chọn về server, không gọi thẳng từ app.
- Giấy phép mở của TCGdex chỉ áp dụng cho dữ liệu. Hình thẻ thuộc The Pokémon Company: cần xem lại nếu phát hành rộng hoặc thu tiền.

## Dữ liệu dự kiến

| Bảng | Nội dung |
|---|---|
| `rewards` | Tên thẻ, ảnh, giá credit, số lượng còn lại (không âm), bật/tắt |
| `cart_item` | User, quà (mỗi quà một dòng) |
| `reward_order` | User, tổng credit, mã chống trùng, thời điểm |
| `reward_order_item` | Đơn, user, quà, giá lúc đổi; duy nhất theo (user, quà) |

## API dự kiến

| Method | Đường dẫn | Việc |
|---|---|---|
| GET | `/v1/rewards` | Danh sách quà |
| GET, PUT, DELETE | `/v1/me/cart/...` | Xem, thêm, xóa món trong giỏ |
| POST | `/v1/me/checkout` | Đổi quà |
| GET | `/v1/me/rewards` | Bộ sưu tập |

## Còn mở

- Duyệt giá đề xuất: thẻ thường 100, hiếm 300, rất hiếm 500 credit.
