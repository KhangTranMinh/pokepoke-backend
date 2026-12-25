# Đợt 0: danh sách task

> **Đã chép (2026-12-25), không sửa ở đây nữa.** Bản chính: [../tasks.md](../tasks.md) (backend), [crossplatform-tasks.md](crossplatform-tasks.md) (C00, C01), `docs/tasks.md` của repo Android và iOS. Bản chính có vài thay đổi, ghi ở [../decisions.md](../decisions.md).

> Chép từng phần vào `docs/tasks.md` của repo tương ứng. Quy trình theo `CLAUDE.md` của repo đó: mỗi task một branch, một commit, một PR, chỉ user merge. Hợp đồng: [wave-0-api.md](wave-0-api.md).

## Thứ tự và phần chạy song song

| Bước | Luồng 1: backend + web | Luồng 2: app |
|---|---|---|
| 1 | Đưa hợp đồng vào `docs/api.md` (PR docs) | Chờ PR này merge |
| 2 | B25 | C01, rồi T36 (mock) |
| 3 | B26 | T37, T38 (mock) |
| 4 | B27 | T39 |
| 5 | Deploy dev | T40: ghép API thật |
| 6 | Viết hợp đồng đợt 1 | I22 → I26 |

Không cần mở nhiều hơn 2 PR cùng lúc.

---

## Repo `pokepoke-backend`

**Việc docs đi trước** (branch `docs/phase3-wave0`): thêm nội dung `wave-0-api.md` vào `docs/api.md`. Trong `docs/tasks.md`, sửa B16 và B17: bỏ số migration cố định (`007`, `008`), ghi "số kế tiếp lúc làm", vì 007 đã thuộc về B24.

- [ ] **B25: Bật/tắt tính năng.** Đọc api.md §13, §12; plan.md §8b (cách làm trang App của B24).
  - Migration `008_feature_flags.sql`: `feature_flags` (key, bật chung, android, ios, phiên bản tối thiểu từng nền tảng, tỉ lệ 0–100, cập nhật lúc nào, bởi ai), `feature_flag_users` (key, user), `feature_flag_history`.
  - Danh sách key khai báo trong Go. Key chưa có dòng trong DB là tắt. Dòng DB có key không còn trong code thì bỏ qua.
  - `internal/feature/flags`: hàm `Enabled(ctx, key, subject)` và middleware `Require(key)` trả `403 feature_disabled`, để các đợt sau dùng.
  - `GET /v1/features`. Đọc `X-Installation-Id`, `X-App-Platform`, `X-App-Version`.
  - `/admin/features`: danh sách tính năng; sửa hai bước, CSRF, lịch sử, giống `/admin/app`. Thêm user bật riêng bằng email chính xác.
  - Test: đủ thứ tự xét ở §13.2; tỉ lệ 0 và 100; tăng tỉ lệ thì user đã bật vẫn bật; cùng user cho cùng kết quả; thiếu header; Bearer hết hạn → 401; sửa có hiệu lực ngay; thiếu CSRF → 403.

- [ ] **B26: Sổ credit.** Đọc api.md §14.
  - Migration `009_credit.sql`: `credit_accounts` (user, số dư, `CHECK (balance >= 0)`), `credit_entries` (user, số lượng khác 0, số dư sau, lý do, mã chống trùng, ghi chú, người tạo, thời điểm), duy nhất theo (user, mã chống trùng). Xóa user thì xóa theo.
  - `internal/feature/credit`: hàm `Apply(tx, ...)` nhận transaction có sẵn, để đợt sau gộp với quiz, chat, đổi quà. Trùng mã chống trùng: trả kết quả cũ, không ghi thêm. Thiếu credit: lỗi `insufficient_credit`, không ghi gì.
  - Tặng lần đầu trong `EnsureAccount`, mã chống trùng `welcome`. Số lượng ở cấu hình `CREDIT_WELCOME` (mặc định 20).
  - `GET /v1/me/credit`, `GET /v1/me/credit/entries`.
  - `/admin/credit`: tìm user bằng email chính xác; số dư, lịch sử; form cộng/trừ từ 1 đến 10.000, bắt buộc ghi chú, hai bước, CSRF. Bấm lưu hai lần chỉ ghi một lần.
  - Quyết định cần ghi: hai trang mới được hiện tên và email đã che bớt (`a***@example.com`), khác với quy tắc không hiện email của các trang cũ. Không ghi email vào log.
  - Test: 50 lần trừ song song khi số dư chỉ đủ 10 lần → đúng 10 lần thành công, số dư 0; số dư luôn bằng tổng các dòng; gọi lần đầu song song chỉ tặng một lần; user cũ cũng được tặng; phân trang không sót, không lặp; không xem được lịch sử của user khác.

- [ ] **B27: Nhận sự kiện.** Đọc api.md §15.
  - Migration `010_events.sql`: `events` (id, user có thể trống, bản cài, phiên, thứ tự, tên, nguồn `client`/`server`, thuộc tính JSON, giờ xảy ra, giờ nhận). Index theo (tên, giờ), (user, giờ), (phiên). Xóa user thì xóa theo.
  - `internal/feature/events`: danh sách sự kiện và thuộc tính cho phép khai báo trong Go; hàm `Record(tx, ...)` cho sự kiện server.
  - `POST /v1/events`; gắn user cho sự kiện cùng phiên sau khi đăng nhập; ghi `user_registered`, `logged_in`.
  - Job hằng ngày xóa sự kiện quá 90 ngày, báo vào jobstatus.
  - `/admin/events`: số lượng theo tên trong 24 giờ và 7 ngày; 100 sự kiện mới nhất, lọc theo tên và nguồn. Không hiện email.
  - Không ghi thuộc tính sự kiện vào log.
  - Test: trùng id; tên lạ; thuộc tính lạ hoặc sai kiểu; quá cũ; giờ ở tương lai; 31 sự kiện → 400; cờ tắt → 403; nối user đúng phiên và không đụng phiên khác; transaction đăng ký lỗi thì không có sự kiện.

---

## Repo mới `pokepoke-crossplatform`

```
pokepoke-crossplatform/
  docs/            HostApi, tasks.md, decisions.md
  cmp/rewards/     trang đổi quà (Compose Multiplatform)
  flutter/collection/   bộ sưu tập thẻ (Flutter, đợt 3b)
```

Mã task: `Cxx` cho CMP, `Fxx` cho Flutter. Tag riêng từng phần: `cmp-v0.1.0`, `flutter-v0.1.0`. CI chỉ chạy phần có thay đổi.

Đợt 0 chỉ là thử tích hợp. Trang đổi quà thật làm ở đợt 3.

- [ ] **C00 (user):** tạo repo trống `pokepoke-crossplatform`, cài công cụ Kotlin Multiplatform.

- [ ] **C01: Khung Compose Multiplatform.**
  - Đặt ở `cmp/rewards`. Đầu ra: thư viện Android `com.khangtm.pokepoke.rewards` và XCFramework `PokePokeRewards` cho iOS simulator.
  - Viết `docs/host-api.md`: hợp đồng giữa app chính và trang, để Flutter dùng lại sau này.
  - Một màn thử: hiện ngôn ngữ, chế độ sáng/tối nhận từ app; nút gọi `HostApi.send("GET", "v1/features", null)` rồi hiện mã trạng thái; nút "Đóng" báo về app; danh sách 200 dòng có ảnh để thử cuộn.
  - `HostApi`, `HostConfig`, `HostCallbacks` là interface công khai. Module không giữ token, không tự gọi mạng cho API.
  - App mẫu chạy độc lập với `HostApi` giả.
  - Ghi vào README: cách build, version Kotlin và Compose, cách app chính lấy thư viện.
  - DoD: build được cả hai đầu ra; app mẫu Android chạy; test phần không phải giao diện.

---

## Repo `pokepoke-android`

T36 đến T38 dùng mock là JSON trong `wave-0-api.md`, đặt ở `src/test/resources` như các file `backend_*.json` hiện có. Bản dev chạy được với API giả khi backend chưa deploy.

- [ ] **T36: Tính năng bật/tắt.** Đọc api.md §13.
  - Header `X-Installation-Id` trên mọi request, dùng lại ID của heartbeat.
  - Repository cờ: tải, lưu, làm mới theo §13.3. Màn khác quan sát được thay đổi.
  - `403 feature_disabled` xử lý chung một chỗ.
  - Debug tool: xem cờ hiện tại, ép bật/tắt trên máy. Không có ở prod.
  - Test: chưa có bản lưu → tắt hết; mất mạng → dùng bản lưu; đăng nhập/đăng xuất tải lại; key lạ; không gọi lại trong 5 phút.

- [ ] **T37: Credit trong màn Me.** Đọc api.md §14.
  - Dòng số dư trong màn Me, chỉ hiện khi đã đăng nhập và cờ `credit_balance` bật. Bấm vào mở màn lịch sử credit có phân trang.
  - Lý do hiển thị theo en/vi, giá trị lạ hiện "Khác".
  - Trạng thái: đang tải, trống, lỗi, mất mạng có số đã lưu.
  - Test: đủ trạng thái, phân trang, đăng xuất xóa bản lưu, cờ tắt thì ẩn. Ảnh chụp màn hình sáng/tối.

- [ ] **T38: Gửi sự kiện.** Đọc api.md §15.
  - Quản lý phiên, `seq`, hàng chờ trong Room, gửi theo §15.5. Header `X-Session-Id`.
  - `screen_viewed` gắn ở tầng điều hướng, không rải trong từng màn.
  - Công tắc "Chia sẻ dữ liệu sử dụng" trong màn Me, mặc định bật, có một dòng giải thích.
  - Debug tool: xem hàng chờ, gửi ngay.
  - Test: phiên mới sau 30 phút và sau đăng xuất; sự kiện của user cũ không gửi kèm Bearer của user mới; hàng đầy; mất mạng rồi có lại; tắt công tắc xóa hàng chờ; xoay màn hình không tạo sự kiện thừa.

- [ ] **T39: Nhúng thử màn CMP.** Cần C01.
  - Module mới mở màn CMP từ debug tool, sau cờ `cross_platform_demo`. Cầu nối `HostApi` dùng OkHttp có sẵn, nên có đủ token, refresh và header.
  - Ghi vào `decisions.md`: dung lượng APK tăng bao nhiêu, thời gian mở lần đầu, có xung đột version Compose không.
  - Test: token hết hạn giữa chừng → app tự refresh, màn CMP nhận kết quả bình thường; đóng màn khi đang gọi thì request bị hủy.

- [ ] **T40: Ghép API thật.** Cần B25 đến B27 trên dev. Bỏ mock ở bản dev, sửa chỗ lệch, kiểm tay theo mục "Nghiệm thu".

---

## Repo `pokepoke-ios`

Làm sau khi màn Android tương ứng được duyệt. Lúc đó API thật đã có, nên không cần bước ghép riêng.

- [ ] **I22: Tính năng bật/tắt.** Như T36: header, store cờ trong `AppState`, lưu bản gần nhất, `403 feature_disabled`, ép cờ trong debug tool (dev, qa).
- [ ] **I23: Credit trong màn Me.** Như T37, theo kiểu SwiftUI sẵn có.
- [ ] **I24: Gửi sự kiện.** Như T38. Hàng chờ dùng SwiftData. Cập nhật `App/PrivacyInfo.xcprivacy` cho dữ liệu sử dụng.
- [ ] **I25: Nhúng thử màn CMP.** Như T39. Lấy XCFramework từ C01. Ghi thêm: thời gian build tăng bao nhiêu, cách gọi hàm bất đồng bộ giữa Swift 6 và Kotlin, cuộn và chữ có khác lạ không.
- [ ] **I26: Kiểm tay đợt 0** theo mục "Nghiệm thu", sửa chỗ lệch.

---

## Nghiệm thu đợt 0

Làm trên dev, với Android và iOS simulator:

1. Tắt `credit_balance` trên `/admin/features`. Mở lại app sau 5 phút hoặc khởi động lại: dòng credit biến mất. Bật lại: hiện ra.
2. Đặt tỉ lệ 0% và bật riêng cho tài khoản của bạn: chỉ tài khoản đó thấy.
3. Tài khoản cũ mở màn Me: có 20 credit, đúng một dòng "Tặng lần đầu".
4. Cộng 50 credit trên `/admin/credit`: app hiện 70 và có dòng lịch sử mới.
5. Mở app, đăng nhập, xem 3 Pokémon: `/admin/events` có đủ sự kiện đúng thứ tự.
6. Bật chế độ máy bay, xem vài màn, tắt chế độ máy bay: sự kiện được gửi bù, không trùng.
7. Tắt chia sẻ dữ liệu: không có sự kiện mới từ app.
8. Màn CMP mở được trên cả hai app, gọi API thành công, đóng được.

## Quyết định sau màn thử CMP

- **Ổn trên cả hai app:** đợt 3 làm trang đổi quà bằng CMP như kế hoạch.
- **iOS vướng nặng:** xem lại Flutter hoặc làm native, trước khi bắt đầu đợt 3.
