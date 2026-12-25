# Repo `pokepoke-crossplatform`: hợp đồng và task

> **Bản chính đã chuyển (2026-12-25)** sang repo cross-platform: `docs/tasks.md` và `docs/host-api.md`. File này chỉ là bản lưu; không sửa ở đây. API backend: [`../api.md`](../api.md) §18.

```
pokepoke-crossplatform/
  docs/                 host-api.md, tasks.md, decisions.md
  cmp/rewards/          trang đổi quà (Compose Multiplatform)
  flutter/collection/   bộ sưu tập thẻ (Flutter)
```

Mã task: `Cxx` cho CMP, `Fxx` cho Flutter. Tag riêng: `cmp-v0.1.0`, `flutter-v0.1.0`. CI chỉ chạy phần có thay đổi.

## Hợp đồng `HostApi`

```kotlin
interface HostApi {
    /** path không có "/" đầu, vd. "v1/rewards". Ném HostNetworkException khi không có mạng; mã HTTP lỗi vẫn trả về bình thường. */
    suspend fun send(method: String, path: String, body: String?): HostResponse
}
data class HostResponse(val status: Int, val body: String?)
class HostNetworkException : Exception()

data class HostConfig(val language: String /* "en" | "vi" */, val darkTheme: Boolean, val themeId: String? /* api.md §20 */, val startPath: String /* "rewards" | "rewards/cart" */)

interface HostCallbacks {
    fun onClose()
    fun onOpenTopup()
    fun onCreditChanged(balance: Int)
    fun onScreenViewed(screen: String)      // "rewards" | "cart": app chính ghi screen_viewed
}
```

- App chính lo token, refresh, header, `426`, `403 feature_disabled`, mất phiên (đóng trang, mở đăng nhập). Trang không giữ token, không tự gọi API; ảnh thì tự tải theo URL.
- App chính chỉ cho `send` gọi đúng các đường dẫn §18, `v1/me/credit` và `v1/features`; khác → ném `IllegalArgumentException`.
- Đóng trang thì hủy request đang chạy.

## Đợt 0: thử tích hợp (xong trước đợt 3, không chặn đợt 1 và 2)

- [ ] **C00 (user):** tạo repo trống `pokepoke-crossplatform` trên GitHub, cài công cụ Kotlin Multiplatform, tạo `configs/credentials/.env` như các repo khác.
- [ ] **C01: Khung Compose Multiplatform.** `cmp/rewards`: thư viện Android `com.khangtm.pokepoke.rewards` + XCFramework `PokePokeRewards` cho iOS simulator. Màn thử: hiện ngôn ngữ, sáng / tối; nút gọi `send("GET", "v1/features", null)` rồi hiện mã trạng thái; nút đóng; danh sách 200 dòng có ảnh để thử cuộn. App mẫu chạy với `HostApi` giả.
  - Version Kotlin / Compose phải hợp với app Android (Kotlin 2.4.21, Compose BOM 2026.11.01 lúc viết). Cách app lấy thư viện: `mavenLocal` hoặc file trong repo, chọn cách đơn giản nhất và ghi vào README.
  - DoD: build được cả hai đầu ra; app mẫu Android chạy; test phần không phải giao diện.

Sau C01 + T39 (Android) + I25 (iOS): ổn trên cả hai app thì làm tiếp C02. iOS vướng nặng thì user chọn lại: Flutter hoặc native.

## Đợt 3: trang đổi quà

- [ ] **C02: Danh sách và giỏ.** api.md §18.1, §18.2. Trạng thái tải / trống / lỗi / mất mạng; hết hàng, đã sở hữu; giá gốc và giá đã giảm; giỏ ghi rõ "chưa giữ chỗ"; kéo để làm mới; en / vi; sáng / tối; màu theo `themeId`.
- [ ] **C03: Checkout.** api.md §18.3. `checkoutId` mới cho mỗi lần xác nhận, giữ nguyên khi gửi lại do lỗi mạng; đủ 5 lỗi; giá đổi thì hỏi lại; thành công thì hiện thẻ và gọi `onCreditChanged`.
  - DoD: kịch bản "hai người tranh món cuối" với `HostApi` giả.

## Đợt 3b: bộ sưu tập

- [ ] **F01: Bộ sưu tập Flutter.** api.md §18.4. `flutter/collection`, cùng hợp đồng `HostApi` qua platform channel. Lưới thẻ, lật thẻ, hiệu ứng. Ghi lại dung lượng tăng thêm và thời gian mở lần đầu để so với CMP.
