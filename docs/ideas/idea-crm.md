# CRM mini

## Mục tiêu

Hệ thống CRM đơn giản trong `/admin`: ghi hành vi user, chia nhóm, gửi push và in-app đúng người đúng lúc, đo hiệu quả. Tham khảo cách tổ chức của CleverTap, chỉ lấy phần cốt lõi.

## Đã chốt

- Có push theo hành vi.
- Mở rộng thành một hệ thống CRM đơn giản, tham khảo CleverTap.
- Có **tracking và vẽ user journey** trên dashboard.
- Làm theo phạm vi "Bản đầu" bên dưới, chạy thử rồi mới tính tiếp. Chưa làm chiến dịch nhiều bước.
- **Push Pokémon ngẫu nhiên giữ nguyên như hiện tại, tách biệt với CRM:** vẫn gửi theo topic, không tính vào giới hạn tần suất, không nằm trong báo cáo CRM.

Chi tiết bên dưới là **đề xuất**.

## Phạm vi

| Phần | Bản đầu | Để sau | Không làm |
|---|---|---|---|
| Sự kiện | Ghi sự kiện, xem theo user | | |
| User journey | Dòng thời gian, sơ đồ luồng, phễu | Cohort giữ chân, so sánh hai nhóm | Quay lại màn hình user, heatmap |
| Nhóm user | Lọc theo thuộc tính và hành vi | Nhóm cập nhật tức thì | Dự đoán bằng AI |
| Kênh | Push (Android), in-app (cả hai app) | Hộp thư trong app | SMS, ZNS, email |
| Chiến dịch | Gửi một lần, gửi theo hành vi | Lặp định kỳ, A/B test | |
| Chiến dịch nhiều bước | | Dạng danh sách bước | Kéo thả sơ đồ |
| Kiểm soát | Giới hạn tần suất, giờ yên lặng, nhóm đối chứng | Ưu tiên giữa các chiến dịch | |
| Báo cáo | Gửi, hiển thị, mở, chuyển đổi, so với đối chứng | | |

## 1. Sự kiện

**Server ghi** (đáng tin, app không gửi được giả):

| Sự kiện | Thuộc tính |
|---|---|
| `quiz_answered` | đúng/sai, credit nhận |
| `cart_added` | quà, giá |
| `reward_redeemed` | quà, credit |
| `credit_depleted` | |
| `payment_succeeded`, `payment_failed` | loại, gói, lý do lỗi |
| `subscription_started`, `subscription_renewed`, `subscription_expired` | gói |
| `chat_asked` | ý định (không lưu nội dung câu hỏi) |

**App gửi** theo gói nhỏ: `app_opened`, `screen_viewed`, `push_opened`, `inapp_shown`, `inapp_clicked`, `inapp_dismissed`.

- Sự kiện quan trọng ghi cùng transaction với hành động, nên không bị lệch.
- Danh sách sự kiện khai báo trong code. Tên lạ thì bị từ chối.
- Giữ dữ liệu thô 90 ngày, số tổng hợp theo ngày giữ lâu hơn.

### Quy tắc tracking

- **Phiên:** bắt đầu khi mở app, kết thúc sau 30 phút không hoạt động. Mỗi sự kiện mang mã phiên và số thứ tự.
- **Màn hình:** `screen_viewed` có tên màn cố định, khai báo chung cho hai app để dữ liệu gộp được (`home`, `details`, `quiz`, `rewards`, `cart`, `chat`, `subscription`...).
- **Trang CMP và Flutter:** gửi sự kiện qua app chính, không tự gửi. Trang thanh toán web: server ghi.
- **Chưa đăng nhập:** ghi theo ID cài đặt. Đăng nhập xong thì nối các sự kiện của phiên đó vào tài khoản.
- **Mất mạng:** lưu tạm trên máy rồi gửi sau, kèm giờ xảy ra thật. Mỗi sự kiện có mã riêng để không ghi trùng.
- **Không ghi:** nội dung chat, thông tin thẻ, email, từ khóa tìm kiếm nguyên văn.
- User tắt được phần theo dõi hành vi trong màn Me. Sự kiện cần cho vận hành (thanh toán, credit) vẫn ghi.

## 2. User journey

Ba cách xem, dùng chung bộ lọc: khoảng ngày, nền tảng, nhóm user.

**Dòng thời gian (một user)**

Từng phiên, từng bước, kèm giờ và thời gian ở mỗi màn. Tin CRM đã nhận hiện xen giữa, để thấy user làm gì sau khi nhận tin.

**Sơ đồ luồng (nhiều user)**

- Chọn điểm bắt đầu, ví dụ `app_opened`, rồi xem user đi tiếp đâu.
- Tối đa 5 bước, mỗi bước hiện 5 nhánh nhiều nhất, còn lại gộp vào "Khác".
- Luôn có nhánh "Thoát app". Độ dày nhánh theo số phiên.
- Đi lặp lại cùng một màn liên tiếp thì gộp làm một.
- Chọn được chiều ngược: trước khi đổi quà, user đã đi qua đâu.

**Phễu (nhiều user)**

- Chọn 2 đến 6 bước theo thứ tự và thời hạn hoàn thành.
- Hiện số user, tỉ lệ qua từng bước, thời gian giữa hai bước.
- Phễu có sẵn:

| Phễu | Các bước |
|---|---|
| Đổi quà | Xem kho quà → thêm giỏ → mở giỏ → đổi thành công |
| Mua gói | Xem trang gói → tạo thanh toán → thành công |
| User mới | Mở app → đăng nhập → quiz đầu tiên → chat đầu tiên |

**Từ journey sang chiến dịch:** bấm vào nhóm user bị rớt ở một bước thì tạo được nhóm user, rồi tạo chiến dịch cho nhóm đó.

**Kỹ thuật**

- Sơ đồ vẽ ở server dạng SVG, giống các biểu đồ đang có trong `/admin`.
- Giới hạn khoảng xem 30 ngày. Kết quả lưu tạm vài phút để không tính lại liên tục.

## 3. Hồ sơ user

Trang chi tiết một user: gói hiện tại, số credit, lần mở app gần nhất, thiết bị, có nhận được push không, dòng thời gian sự kiện, các tin đã nhận.

## 4. Nhóm user

Ghép điều kiện bằng VÀ / HOẶC:

- **Thuộc tính:** gói, số credit, nền tảng, phiên bản app, ngôn ngữ, ngày đăng ký.
- **Đã làm:** sự kiện X, ít nhất N lần, trong D ngày qua.
- **Chưa làm:** sự kiện X trong D ngày qua.

Màn tạo nhóm hiện ngay số user khớp và số người nhận được push.

## 5. Chiến dịch

**Hai kiểu**

- **Gửi một lần:** chọn nhóm, chọn giờ.
- **Theo hành vi:** khi có sự kiện A, chờ T phút, nếu **chưa** có sự kiện B thì gửi.

**Nội dung**

- Tiêu đề, nội dung, ảnh, nơi mở khi bấm (deeplink).
- Biến cá nhân hóa: `{ten}`, `{so_credit}`, `{ten_qua}`. Mỗi biến phải có giá trị thay thế khi trống.
- Xem trước và gửi thử cho tài khoản test.

**Trạng thái:** nháp → đang chạy → tạm dừng → kết thúc. Có nút dừng khẩn cấp cho toàn bộ chiến dịch.

**In-app hoạt động thế nào**

In-app không phải push. Tin chỉ hiện khi user đang mở app, do app tự vẽ, không qua FCM/APNs và không cần quyền thông báo. Vì vậy chạy được trên cả Android và iOS.

1. Có hành vi hoặc đến giờ: server chọn user, xét nhóm đối chứng và điều kiện, rồi tạo tin chờ với hạn dùng.
2. App hỏi `GET /v1/me/inapp-messages` khi mở app và khi quay lại app.
3. Đang dùng app mà có tin mới: server gắn header `X-InApp-Pending: 1` vào response của API bất kỳ, app thấy thì tải tin. Không cần giữ kết nối riêng.
4. App tải xong ảnh rồi mới hiện, ở đúng màn được phép.
5. User bấm thì mở deeplink, hoặc đóng. App gửi `inapp_shown`, `inapp_clicked`, `inapp_dismissed`.
6. Server đánh dấu đã hiện, không trả lại tin đó nữa.

| Quy tắc | Giá trị |
|---|---|
| Mẫu | Popup giữa màn hình, thanh ở đầu màn |
| Không hiện ở | Onboarding, đăng nhập, checkout, thanh toán, đang trả lời quiz |
| Tối đa | 1 tin mỗi lần mở app, tin dịch vụ được ưu tiên |
| Hết hạn | Mặc định 24 giờ, quá hạn thì bỏ |
| Mất mạng | Không hiện, trừ khi tin đã tải đủ |

Giờ yên lặng và giới hạn push không áp dụng cho in-app, vì user đang chủ động dùng app.

Ví dụ hết credit: user hỏi chatbot, server trừ về 0 và tạo tin. Response của câu hỏi đó mang header, app tải tin và hiện "Hết credit rồi, chơi quiz để kiếm thêm nhé".

## 6. Kiểm soát

- **Giới hạn tần suất:** tối đa 2 push mỗi ngày, 5 push mỗi tuần cho một user, tính chung mọi chiến dịch CRM.
- **Giờ yên lặng:** 22:00 đến 8:00. Tin rơi vào giờ này thì chờ đến 8:00, hoặc bỏ nếu quá hạn.
- **Hạn của tin:** quá hạn thì bỏ, không gửi tin đã cũ.
- **Kiểm tra lại ngay trước khi gửi:** user đã mua hoặc đã làm hành động đích thì không gửi.
- **Tắt nhận tin:** user tắt được tin khuyến khích trong màn Me.
- **Tin dịch vụ** (gia hạn lỗi, gói sắp hết hạn) không tính vào giới hạn tần suất, nhưng không được chứa nội dung khuyến khích.
- **Không gửi trùng:** database chặn theo (chiến dịch, user, lần kích hoạt).

## 7. Đo hiệu quả

- **Phễu:** đủ điều kiện → bị chặn (kèm lý do) → đã gửi → đã mở → chuyển đổi.
- **Chuyển đổi:** user làm sự kiện đích trong 24 giờ kể từ lúc gửi.
- **Nhóm đối chứng 10%:** đủ điều kiện nhưng không gửi. Mức tăng thật là chênh lệch tỉ lệ chuyển đổi giữa hai nhóm.
- Chia nhóm theo user ID và chiến dịch, nên một user luôn ở nguyên một nhóm.
- Ít user thì chênh lệch không có ý nghĩa. Báo cáo cần ghi rõ số người mỗi nhóm và cảnh báo khi mẫu quá nhỏ.

"Đã gửi" nghĩa là FCM đã nhận tin, không chắc điện thoại đã hiện.

## Chiến dịch mẫu

| Chiến dịch | Khi nào | Dừng nếu | Kênh |
|---|---|---|---|
| Bỏ quên giỏ | `cart_added`, chờ 30 phút | Đã đổi quà | Push, in-app |
| Quà trong giỏ sắp hết | Quà trong giỏ còn từ 3 trở xuống | Đã đổi quà | Push |
| Chưa chơi quiz | 19:00, chưa có `quiz_answered` hôm nay | Đã chơi | Push |
| Hết credit | `credit_depleted` | Đã có credit | In-app |
| Gia hạn lỗi | `payment_failed` khi gia hạn | Đã thanh toán | Push, in-app (dịch vụ) |
| Lâu không quay lại | Không mở app 7 ngày | Đã mở app | Push |

"Chưa chơi quiz" lặp mỗi ngày, nên cần kiểu lặp định kỳ hoặc làm riêng ở bản đầu.

## Kỹ thuật

- Push hiện chỉ gửi theo topic. Cần làm thêm: app đăng ký FCM token theo tài khoản, xóa token khi đăng xuất hoặc khi FCM báo token hỏng.
- iOS không có push thật. Kênh push ghi "Not available" cho user chỉ dùng iOS, in-app vẫn chạy.
- Một job nền chạy khoảng 30 giây một lần, tìm tin đến hạn rồi gửi. Server khởi động lại thì chạy tiếp, không gửi trùng.
- Đếm nhóm user bằng SQL trực tiếp, đủ dùng với quy mô nhỏ.
- **Chế độ test:** rút ngắn thời gian chờ (30 phút thành 30 giây) và bỏ qua giờ yên lặng cho tài khoản test.
- **Dữ liệu giả ở dev:** nút tạo vài trăm user và sự kiện giả, để xem nhóm và báo cáo có số liệu. Không gửi push cho user giả, không có ở prod.

## Dữ liệu dự kiến

| Bảng | Nội dung |
|---|---|
| `event` | Mã sự kiện, user hoặc ID cài đặt, phiên, số thứ tự, tên, thuộc tính, thời điểm |
| `device_token` | User, thiết bị, FCM token, trạng thái |
| `segment` | Tên, điều kiện |
| `campaign` | Kiểu, nhóm, điều kiện kích hoạt, nội dung, trạng thái |
| `campaign_entry` | User vào chiến dịch, nhóm gửi/đối chứng, giờ gửi, kết quả, lý do chặn |
| `message_preference` | User, có nhận tin khuyến khích không |

## API dự kiến

Phần sự kiện làm ở đợt 0, chi tiết chính xác ở [api.md §15](../api.md#15-sự-kiện-phase-3-đợt-0).

| Method | Đường dẫn | Việc |
|---|---|---|
| POST | `/v1/events` | App gửi nhóm sự kiện |
| PUT, DELETE | `/v1/me/devices/{installId}/push-token` | Đăng ký, gỡ token |
| GET | `/v1/me/inapp-messages` | Lấy tin in-app đủ điều kiện |
| GET, PUT | `/v1/me/message-preferences` | Bật/tắt nhận tin |

## Còn mở

- Giới hạn 2 push/ngày và 5 push/tuần có phù hợp không?
