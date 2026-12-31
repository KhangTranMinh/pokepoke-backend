# Nạp credit và gói subscription (thanh toán giả lập)

## Mục tiêu

User nạp credit hoặc mua gói theo tháng/năm. Thanh toán hoàn toàn giả lập bằng thẻ ảo, để học luồng thanh toán, gia hạn và ghi giao dịch.

## Đã chốt

- Có nạp credit và có gói subscription theo **tháng** và **năm**.
- **Chỉ một loại credit**, một số dư.
- **Gói không tặng, không bù, không reset credit.** Credit chỉ đến từ quiz, nạp tiền và quà tặng lần đầu.
- Quyền lợi gói: **giảm giá 5% (tháng), 10% (năm)** và **trả lời lại câu sai 1 lần (tháng), 2 lần (năm)**.
- Quyền lợi thêm: **khung avatar**, **giao diện app theo hệ** và **đổi icon app** (chỉ iOS, Android ghi "Not available").
- **Chọn Pokémon làm avatar** miễn phí cho mọi người, khung mới cần gói.
- Giảm giá **chỉ áp dụng khi đổi thẻ bài**, không áp dụng khi nạp credit.
- Thanh toán giả lập: nhập đúng thông tin **thẻ ảo** thì được.
- Dashboard liệt kê đủ thẻ ảo với thông tin chính xác. Bấm vào một thẻ thì thấy số tiền bị trừ theo từng giao dịch.
- Test subscription theo kiểu Google Play: rút ngắn chu kỳ. **1 tháng = 3 phút, 1 năm = 10 phút.**
- Subscription có ghi transaction.
- Trang thanh toán là **trang web responsive**, mở bằng Chrome Custom Tabs (Android) và SFSafariViewController (iOS). **Không dùng webview.**

## Gói và quyền lợi

Giá là tiền giả lập, đang là đề xuất.

| | Miễn phí | Gói tháng | Gói năm |
|---|---|---|---|
| Giá | 0đ | 99.000đ | 990.000đ (bằng 10 tháng) |
| Giảm giá khi đổi thẻ bài | Không | 5% | 10% |
| Trả lời lại mỗi câu quiz bị sai | Không | 1 lần | 2 lần |
| Khung avatar | Không | Khung thường | Thêm khung riêng |
| Giao diện theo hệ | Mặc định | 3 mẫu | Tất cả |
| Đổi icon app (iOS) | Không | 2 icon | Tất cả |
| Đổi icon app (Android) | Not available | Not available | Not available |

**Chi tiết (đề xuất)**

- Giảm giá áp dụng cho giá credit của thẻ bài, tính lúc checkout, làm tròn xuống có lợi cho user. Ví dụ thẻ 300 credit: gói tháng 285, gói năm 270.
- Trả lời lại đúng thì được nửa số credit (5 thay vì 10). Quiz có 4 lựa chọn, nên nếu vẫn cho đủ thì gói năm gần như luôn được điểm tối đa.
- Khi sai mà còn lượt: chỉ báo sai và khóa lựa chọn đó, chưa hiện đáp án đúng.
- Lượt trả lời lại tính theo gói lúc bắt đầu câu.

**Khung avatar (đã chốt)**

- Gói tháng có khung thường, gói năm có thêm khung riêng.
- User chọn khung trong màn Me.
- Cả Android và iOS đang hiện chữ cái đầu của tên làm avatar, gắn khung vào được ngay.
- User chọn được một Pokémon làm avatar, miễn phí. Dùng ảnh có sẵn, không cần upload. Chưa chọn thì giữ chữ cái đầu.
- Lựa chọn avatar, khung và giao diện lưu trên server theo tài khoản, đăng nhập máy khác vẫn thấy.

**Giao diện theo hệ (đã chốt)**

- Đổi màu chủ đạo, nền và màu bong bóng chat theo hệ: Lửa, Nước, Điện, Cỏ...
- Gói tháng: 3 mẫu. Gói năm: tất cả.
- Mỗi mẫu có bản sáng và tối, chữ phải đủ tương phản để đọc.
- Đổi ngay trong app, không cần khởi động lại. Bộ màu nằm sẵn trong app, thêm mẫu mới thì phải cập nhật app.

**Khi hết gói:** khung và giao diện về mặc định. Lựa chọn cũ được nhớ lại để dùng tiếp nếu mua lại gói.

**Đổi icon app (đã chốt, chỉ iOS)**

- iOS: chọn icon trong màn Me, dùng API đổi icon chính thức của Apple. iOS hiện thông báo mỗi lần đổi.
- Android: không làm. Bảng quyền lợi vẫn hiện dòng này, ghi **"Not available"** (tiếng Việt: "Không hỗ trợ trên Android") và làm mờ.
- Đề xuất: gói tháng 2 icon, gói năm tất cả.
- Icon đóng gói sẵn trong app. Thêm icon mới thì phải cập nhật app.
- Dev và QA giữ dải nhãn môi trường trên mọi icon, để không nhầm với bản prod.
- Hết gói: lần mở app sau thì icon về mặc định.

Danh sách quyền lợi do server trả về, mỗi quyền lợi kèm nền tảng hỗ trợ (`ios`, `android`). App dựa vào đó để hiện "Not available", không viết cứng trong app.

**Gói nạp credit**

| Gói | Giá |
|---|---|
| 100 credit | 10.000đ |
| 300 credit | 25.000đ |
| 1.000 credit | 70.000đ |

## Test subscription kiểu Google Play

| | Thật | Chế độ test | Google Play (tham khảo) |
|---|---|---|---|
| Gói tháng | 1 tháng | **3 phút** | 5 phút |
| Gói năm | 1 năm | **10 phút** | 30 phút |

Đề xuất thêm, vì chu kỳ rút ngắn kéo theo các mốc khác:

| | Thật | Chế độ test |
|---|---|---|
| Thời gian chờ khi gia hạn lỗi | 3 ngày | 1 phút |
| Số lần tự gia hạn | Không giới hạn | 6 lần rồi tự hủy, để tài khoản test không gia hạn mãi |

- Vậy test hết một gói tháng gồm 6 lần gia hạn mất khoảng 21 phút, gói năm khoảng 70 phút.
- Bật theo **tài khoản test**, đánh dấu trên dashboard, giống license tester của Google. Tài khoản thường luôn dùng thời gian thật.
- Job gia hạn phải chạy dày, khoảng 10 giây một lần, để bắt kịp chu kỳ 3 phút.
- Màn gói của tài khoản test ghi rõ "Chế độ test" và giờ gia hạn tiếp theo.
- Giá và quyền lợi cũng nằm trong cấu hình. Đổi giá thì áp dụng từ kỳ sau.

## Đề xuất: thẻ ảo

Số thẻ bắt đầu bằng 9999, không thuộc các mạng thẻ phổ biến.

| Số thẻ | Số dư ban đầu | Kết quả |
|---|---|---|
| 9999 0000 0000 0103 | 100.000.000đ | Thành công |
| 9999 0000 0000 0202 | 1.000.000đ | Luôn bị từ chối |
| 9999 0000 0000 0301 | 0đ | Hết tiền |
| 9999 0000 0000 0400 | 1.000.000đ | Thẻ hết hạn |
| 9999 0000 0000 0509 | 1.000.000đ | Cần nhập OTP (mã hiện trên dashboard) |
| 9999 0000 0000 0608 | 1.000.000đ | Xử lý chậm: chờ khoảng 10 giây rồi thành công |
| 9999 0000 0000 0707 | 1.000.000đ | Lần đầu thành công, gia hạn thì bị từ chối |
| 9999 0000 0000 0806 | 150.000đ | Đủ một tháng, kỳ gia hạn sau thì hết tiền |

Mỗi thẻ có tên chủ thẻ, ngày hết hạn, CVV. Nhập sai bất kỳ thông tin nào thì báo sai thông tin thẻ.

**Dashboard: danh sách thẻ**

- Đủ thông tin: số thẻ, tên, ngày hết hạn, CVV, số dư hiện tại, kiểu kết quả. Bấm để sao chép.
- Dữ liệu lấy đúng từ bảng mà cổng thanh toán giả dùng, nên thông tin luôn khớp.

**Dashboard: chi tiết một thẻ**

| Thời điểm | Giao dịch | User | Trạng thái | Số tiền | Số dư sau |
|---|---|---|---|---|---|
| 22:06:00 | Gia hạn gói tháng | a***@example.com | Hết tiền | 0đ | 51.000đ |
| 22:03:00 | Mua gói tháng | a***@example.com | Thành công | -99.000đ | 51.000đ |
| 22:00:00 | Số dư ban đầu | | | +150.000đ | 150.000đ |

- Giao dịch lỗi vẫn hiện, nhưng không trừ tiền.
- Hoàn tiền thì cộng lại vào thẻ.
- Có nút nạp thêm tiền và đặt lại số dư ban đầu.
- Số dư luôn bằng tổng các dòng trong lịch sử, có test kiểm tra điều này.

**An toàn, bắt buộc**

- Màn thanh toán ghi rõ **"Mô phỏng, không nhập thẻ thật"**.
- Trang chặn ngay số thẻ không bắt đầu bằng 9999, không gửi lên server.
- Không ghi số thẻ và CVV vào log. Giao dịch chỉ lưu 4 số cuối và ID thẻ ảo.

## Luồng thanh toán

> **Đổi 2026-12-25:** trang thanh toán không biết deeplink của app. Bước 5, 6 và các chỗ nói tới deeplink bên dưới thay bằng [../api.md](../api.md) §19.2: user đóng trang, app tự hỏi server.

Dùng chung cho nạp credit và mua gói.

1. App gọi `POST /v1/payments` với **mã gói**, không gửi giá. Server tự tính tiền và tạo giao dịch `pending`.
2. Server trả `paymentId` và link trang web chứa một mã ngẫu nhiên, hết hạn sau 15 phút. Không đưa token đăng nhập vào link.
3. App mở link bằng Custom Tab hoặc SFSafariViewController.
4. User nhập thẻ ảo trên trang. Server xử lý:
   - Thành công: trong một transaction database, đổi giao dịch sang `succeeded`, trừ tiền thẻ ảo, cộng credit hoặc bật gói.
   - Thất bại: ghi lý do, cho thử thẻ khác ngay trên trang.
5. Trang chuyển về `pokepoke://payment/return?paymentId=...` (bản dev, qa dùng scheme tương ứng). Luôn có nút **"Quay lại app"**, vì trình duyệt có thể chặn tự chuyển.
6. App nhận deeplink, gọi `GET /v1/payments/{id}` để lấy kết quả.

**Quy tắc**

- Deeplink chỉ là tín hiệu quay lại. App không tin kết quả từ link.
- iOS: app tự đóng SFSafariViewController khi nhận deeplink. Android: mở lại đúng màn đang có.
- Không dùng `ASWebAuthenticationSession`: nó dành cho đăng nhập và hiện câu hỏi về đăng nhập.
- Bấm hai lần hoặc mạng gửi lại: nhờ mã chống trùng, chỉ thu tiền và cộng credit một lần.

**Khi không có callback**

- User tự đóng trang: app tự hỏi server khi quay lại màn hình.
- Thẻ xử lý chậm: app hiện "Đang xử lý" và hỏi lại vài giây một lần.
- App bị tắt giữa chừng: server vẫn cộng credit, mở lại app là thấy.

## Vòng đời subscription

| Trạng thái | Nghĩa | Còn quyền lợi |
|---|---|---|
| `active` | Đang dùng, tự gia hạn | Có |
| `canceled` | Đã hủy gia hạn, dùng đến hết kỳ | Có |
| `past_due` | Gia hạn lỗi, đang trong thời gian chờ | Có |
| `expired` | Đã hết | Không |

- Một job nền tìm gói tới hạn và thu tiền bằng thẻ ảo đã lưu.
- Gia hạn lỗi: vào `past_due`, cuối thời gian chờ thử lại một lần. Vẫn lỗi thì `expired`. User đổi thẻ trong lúc chờ thì thu lại ngay.
- Mỗi kỳ của một gói chỉ thu tiền thành công một lần, database chặn bằng ràng buộc duy nhất. Server khởi động lại giữa chừng cũng không thu trùng.
- Mỗi user chỉ có một gói tại một thời điểm.
- Đổi từ tháng sang năm: hiệu lực ngay, không hoàn phần còn lại của tháng. Đổi từ năm sang tháng: áp dụng khi hết năm.

## Giao dịch

Mọi lần thu tiền đều có một dòng, kể cả thất bại:

- Loại: nạp credit, mua gói, gia hạn, hoàn tiền.
- Số tiền, trạng thái, lý do lỗi, 4 số cuối của thẻ, kỳ áp dụng, thời điểm.

User xem ở màn **Lịch sử giao dịch**. Admin xem toàn bộ, lọc theo user/trạng thái, và hoàn tiền được. Giao dịch tiền và lịch sử credit là hai bảng riêng, nối nhau bằng mã giao dịch.

Hoàn tiền không xóa giao dịch cũ mà tạo dòng mới.

## Dữ liệu dự kiến

| Bảng | Nội dung |
|---|---|
| `plan` | Gói, giá, chu kỳ, quyền lợi, bật/tắt |
| `credit_pack` | Gói nạp, số credit, giá |
| `virtual_card` | Thông tin thẻ ảo, kiểu kết quả |
| `payment_transaction` | Mọi giao dịch, mã chống trùng |
| `subscription` | User, gói, trạng thái, ngày bắt đầu và kết thúc kỳ, thẻ dùng để gia hạn |
| `virtual_card_entry` | Từng lần cộng/trừ tiền của thẻ, nối với giao dịch |

## API dự kiến

| Method | Đường dẫn | Việc |
|---|---|---|
| GET | `/v1/store` | Danh sách gói và gói nạp |
| POST | `/v1/payments` | Tạo thanh toán, trả `paymentId` và link trang web |
| GET | `/v1/payments/{id}` | Lấy kết quả thật từ server |
| GET, POST | `/pay/{mã}` | Trang web: nhập thẻ, OTP, kết quả |
| GET | `/v1/me/subscription` | Gói hiện tại |
| POST | `/v1/me/subscription/cancel` | Hủy gia hạn |
| GET | `/v1/me/transactions` | Lịch sử giao dịch |

Phần gọi cổng thanh toán đặt sau một interface, để sau này thay cổng giả bằng cổng thật.

## Lưu ý nếu phát hành thật

Bán credit và gói số trong app trên App Store hoặc Google Play thường phải dùng hệ thống thanh toán của họ, không được tự thu thẻ. Bản giả lập này chỉ dùng để học và demo.

## Còn mở

- Duyệt lại giá.

Mặc định nếu không có ý kiến khác: không cho hoàn tiền nạp nếu số dư credit không đủ để trừ lại.
