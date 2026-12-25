# Đợt 0: hợp đồng API

> **Đã chép (2026-12-25), không sửa ở đây nữa.** Bản chính: [../api.md](../api.md) §13–§15. Bản chính có vài thay đổi, ghi ở [../decisions.md](../decisions.md).

> Nội dung để thêm vào `docs/api.md` của `pokepoke-backend` (Phase 3, đợt 0). Lỗi, thời gian, rate limit theo quy ước có sẵn ở `api.md` §7 và `plan.md` §9. App dùng chính các JSON ở đây làm mock.

## Thêm vào §1: tổng hợp endpoint

| Method | Path | Auth | Phase | Mô tả |
|---|---|---|---|---|
| GET | `/v1/features` | – (Bearer nếu có) | 3 | Tính năng đang bật cho client này (§13) |
| GET | `/v1/me/credit` | Bearer | 3 | Số dư credit (§14) |
| GET | `/v1/me/credit/entries?cursor&limit` | Bearer | 3 | Lịch sử credit (§14) |
| POST | `/v1/events` | – (Bearer nếu có) | 3 | Gửi nhóm sự kiện (§15) |

## Thêm vào phần header chung

| Header | Giá trị | Ghi chú |
|---|---|---|
| `X-Installation-Id` | UUID, **dùng lại** `installationId` của heartbeat (§11) | Gửi mọi request |
| `X-Session-Id` | UUID của phiên sử dụng (§15.2) | Gửi mọi request. Không gửi khi user tắt theo dõi hành vi |

Thiếu hoặc sai định dạng: server coi như không có, không báo lỗi.

## Thêm vào §7: mã lỗi

| HTTP | `code` | Field phụ |
|---|---|---|
| 403 | `feature_disabled` | `feature`: key của tính năng |
| 409 | `insufficient_credit` | `balance`: số dư hiện tại. Đợt 0 chưa endpoint nào trả lỗi này |

## 13. Tính năng bật/tắt

### 13.1. `GET /v1/features`

```json
{
  "features": {
    "credit_balance": true,
    "event_tracking": true,
    "cross_platform_demo": false,
    "quiz": false,
    "chatbot": false,
    "rewards": false,
    "collection": false,
    "topup": false,
    "subscription": false,
    "inapp": false
  }
}
```

- Luôn trả đủ mọi key đã khai báo trong code của server.
- `Cache-Control: private, no-store`.
- Không có Bearer: xét theo `X-Installation-Id`. Có Bearer: xét theo user. Bearer sai hoặc hết hạn: `401` như bình thường.
- Kết quả có thể đổi sau khi đăng nhập hoặc đăng xuất.

### 13.2. Thứ tự xét ở server

1. Tắt chung → `false`.
2. Nền tảng không được bật, phiên bản app thấp hơn mức tối thiểu, hoặc thiếu header nền tảng/phiên bản → `false`.
3. User nằm trong danh sách bật riêng → `true`.
4. Tỉ lệ mở: lấy 4 byte đầu của `SHA-256("<key>:<user id hoặc installation id>")`, chia lấy dư cho 100. Nhỏ hơn tỉ lệ → `true`. Không có ID nào → chỉ `true` khi tỉ lệ là 100.

### 13.3. Client

- Gọi lúc khởi động, ngay sau đăng nhập/đăng xuất, và khi vào foreground nếu lần thành công gần nhất cách đây từ 5 phút.
- Lưu bản gần nhất. Lỗi mạng: dùng bản đã lưu. Chưa có bản nào: mọi tính năng là tắt.
- Key không có trong response là tắt. Key lạ thì bỏ qua.
- Không chặn giao diện để chờ.
- Nhận `403 feature_disabled` ở bất kỳ API nào: coi tính năng đó là tắt, tải lại `/v1/features`, hiện "Tính năng tạm dừng" và rời màn.

## 14. Credit

### 14.1. `GET /v1/me/credit`

```json
{ "balance": 20, "updatedAt": "2026-12-28T08:00:00Z" }
```

Tài khoản chưa có credit thì được tặng 20 ngay ở lần gọi đầu, chỉ một lần. Áp dụng cho cả tài khoản đã có từ trước.

### 14.2. `GET /v1/me/credit/entries?cursor=&limit=20`

`limit` từ 1 đến 50, mặc định 20. Mới nhất trước.

```json
{
  "items": [
    { "id": 42, "amount": 50, "balanceAfter": 70, "reason": "admin_adjust", "createdAt": "2026-12-28T09:00:00Z" },
    { "id": 17, "amount": 20, "balanceAfter": 20, "reason": "welcome", "createdAt": "2026-12-28T08:00:00Z" }
  ],
  "nextCursor": null
}
```

- `amount` dương là cộng, âm là trừ, không bao giờ bằng 0.
- `nextCursor` là chuỗi mờ, `null` khi hết. Cursor hoặc limit sai → `400 invalid_parameter`.
- `reason` đợt 0: `welcome`, `admin_adjust`. Sau này thêm: `quiz_correct`, `quiz_retry_correct`, `chat_question`, `reward_redeem`, `topup`, `refund`. **Client gặp giá trị lạ thì hiện "Khác".**
- Không trả ghi chú và tên admin.

### 14.3. Client

- Số dư luôn lấy từ server, không tự cộng trừ trên máy.
- Tải khi mở màn Me và sau mỗi thao tác làm đổi credit.
- Mất mạng: hiện số đã lưu gần nhất kèm dấu hiệu "chưa cập nhật". Xóa khi đăng xuất.

## 15. Sự kiện

### 15.1. `POST /v1/events`

```json
{
  "events": [
    {
      "id": "7d0b6c1e-2f7e-4a0b-8a53-0c5b1f3f9a10",
      "name": "app_opened",
      "sessionId": "c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33",
      "seq": 1,
      "occurredAt": "2026-12-28T08:00:00.120Z",
      "properties": {}
    },
    {
      "id": "0e9f4b57-9a0c-4b39-b0f7-6d2f7d1c5e21",
      "name": "screen_viewed",
      "sessionId": "c1a5f0c2-6a52-4c39-9a7a-4f1d2b8e7f33",
      "seq": 2,
      "occurredAt": "2026-12-28T08:00:00.480Z",
      "properties": { "screen": "home" }
    }
  ]
}
```

Response `200`:

```json
{ "accepted": 1, "duplicates": 0, "rejected": [ { "id": "0e9f4b57-9a0c-4b39-b0f7-6d2f7d1c5e21", "reason": "invalid_properties" } ] }
```

- Bắt buộc có `X-Installation-Id` hợp lệ, thiếu → `400 invalid_parameter`.
- 1 đến 30 sự kiện mỗi lần, body tối đa 16 KB như mọi API. Sai cấu trúc chung → `400 invalid_body`.
- Một sự kiện sai không làm hỏng cả nhóm: nó nằm trong `rejected`. `reason`: `unknown_event`, `invalid_properties`, `too_old` (quá 7 ngày).
- Trùng `id`: tính vào `duplicates`, không ghi lại.
- `occurredAt` nằm ở tương lai quá 5 phút so với giờ server: server thay bằng giờ nhận.
- Có Bearer: gắn user vào sự kiện, và gắn luôn vào các sự kiện chưa có user của **cùng phiên, cùng bản cài**.
- `event_tracking` bị tắt chung: `403 feature_disabled`. Client xóa hàng chờ và ngừng gửi cho đến khi cờ bật lại.

### 15.2. Phiên và thứ tự

- Phiên mới khi: khởi động app, vào foreground sau từ 30 phút ở nền, **hoặc sau khi đăng xuất**.
- `seq` bắt đầu từ 1 trong mỗi phiên, tăng 1 mỗi sự kiện.

### 15.3. Sự kiện client gửi ở đợt 0

| `name` | Thuộc tính | Khi nào |
|---|---|---|
| `app_opened` | – | Bắt đầu phiên mới |
| `screen_viewed` | `screen` (bắt buộc), `pokemonId` (chỉ `details`) | Màn hiện ra. Quay lại cùng màn từ nền không tính |
| `push_opened` | `topic` | Bấm notification |

`screen`: `onboarding`, `login`, `home`, `details`, `favourite`, `profile`, `sessions`, `credit_history`, `cross_platform_demo`.

Tên và danh sách màn khai báo ở server. Thêm mới phải sửa bảng này trước.

### 15.4. Sự kiện server tự ghi ở đợt 0

`user_registered`, `logged_in`. Ghi cùng transaction với hành động, lấy phiên từ `X-Session-Id` nếu có.

### 15.5. Client gửi

- Lưu hàng chờ trên máy, tối đa 500 sự kiện, đầy thì bỏ cái cũ nhất.
- Gửi khi đủ 20 sự kiện, mỗi 30 giây khi đang mở app, và khi xuống nền.
- Xóa khỏi hàng chờ khi nhận `200`, kể cả sự kiện bị từ chối. Lỗi mạng, `429`, `5xx`: giữ lại, thử ở lần sau.
- Mỗi sự kiện nhớ user lúc xảy ra. Chỉ gửi kèm Bearer những sự kiện của user đang đăng nhập; sự kiện của user khác gửi riêng, **không kèm Bearer**.
- User tắt theo dõi trong màn Me: xóa hàng chờ, ngừng ghi, bỏ header `X-Session-Id`.
- **Không gửi:** email, tên, từ khóa tìm kiếm, nội dung user nhập.
