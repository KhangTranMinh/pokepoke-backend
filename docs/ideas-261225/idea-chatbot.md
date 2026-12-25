# Chatbot Pokémon chạy theo mẫu câu

## Mục tiêu

Khung chat cho cảm giác như trợ lý AI, nhưng bên dưới là rule. Dùng để demo bằng các mẫu câu được gợi ý.

## Đã chốt

- Không dùng AI.
- Chỉ nói về Pokémon. Chủ đề khác thì không xử lý và báo là chỉ nói về Pokémon.
- Dữ liệu lấy từ PokeAPI (backend đã lưu sẵn).
- Khung chat hiển thị được nhiều loại bubble: chữ, hình...
- **Rule nằm trong code.** Thêm hoặc sửa rule là cập nhật code và deploy.
- **Dashboard chỉ để xem:** hướng dẫn các mẫu câu và xem trước câu trả lời. Không sửa rule trên dashboard.
- Mở bằng **nút nổi**, bấm vào thì sang **màn hình mới**.
- **Cần đăng nhập** mới dùng được.
- **Mỗi câu hỏi tốn credit**, credit kiếm từ quiz ([idea-quiz.md](idea-quiz.md)).
- **Không có quiz, credit hay quà trong mẫu câu.** Ba phần này có màn riêng. Màn chat chỉ hiện số credit còn lại.
- Câu so sánh chỉ cần hiện bảng so sánh, không cần nói thẳng con nào thắng.

## Luồng chính

1. User bấm nút nổi. Chưa đăng nhập thì mở màn đăng nhập, xong vào thẳng màn chat.
2. App gửi câu hỏi lên backend.
3. Backend so câu với danh sách mẫu, lấy ra tên Pokémon hoặc hệ.
4. Kiểm tra credit, tra dữ liệu, trừ credit, trả về bubble, câu gợi ý và số credit còn lại.
5. App vẽ từng bubble theo loại.

## Đề xuất: tính credit

| Trường hợp | Credit |
|---|---|
| Câu hỏi về Pokémon được trả lời | -1 |
| Không khớp mẫu, hoặc ngoài chủ đề | Miễn phí |
| Chào hỏi, trợ giúp | Miễn phí |
| Lỗi server | Không trừ |
| Xem trước trên dashboard | Không trừ |

- Màn chat luôn hiện số credit còn lại.
- Hết credit: trả bubble chữ "Bạn đã hết credit" kèm nút **Chơi quiz** và **Nạp credit**. Hai nút này mở màn hình riêng, không chạy trong chat. Các câu miễn phí vẫn dùng được.
- App gửi mã chống trùng cho mỗi câu, để mạng gửi lại không bị trừ hai lần.
- Để demo thoải mái: admin cộng credit được cho một tài khoản trên dashboard, có ghi lịch sử.

## Vị trí trong app

- Nút nổi ở góc dưới bên phải, nằm trên thanh tab, có ở các tab chính.
- Ẩn ở onboarding, đăng nhập, checkout và khi bàn phím đang mở.
- Đặt khoảng đệm cuối danh sách để nút không che nội dung.

## Mẫu câu ban đầu

| Mẫu câu | Dữ liệu | Bubble |
|---|---|---|
| `{pokemon}` | Thông tin chung | Chữ + thẻ Pokémon |
| `{pokemon} hệ gì` | Hệ | Chữ + thẻ Pokémon |
| `chỉ số {pokemon}` | Chỉ số | Chữ + chỉ số |
| `kỹ năng của {pokemon}` | Kỹ năng | Chữ |
| `{pokemon} tiến hóa thành gì` | Tiến hóa | Chữ + chuỗi tiến hóa |
| `{pokemon} cao bao nhiêu` | Chiều cao, cân nặng | Chữ |
| `cho xem hình {pokemon}` | Ảnh | Chữ + ảnh |
| `so sánh {pokemon} và {pokemon}` | Chỉ số hai con | Chữ + so sánh |
| `pokemon hệ {hệ}` | Danh sách theo hệ | Chữ + danh sách |
| `con nào nhanh nhất` | Xếp theo chỉ số | Chữ + danh sách |
| `pokemon ngẫu nhiên` | Một con bất kỳ | Chữ + thẻ Pokémon |
| `danh sách yêu thích của tôi` | Yêu thích | Chữ + danh sách |

Câu không khớp mẫu nào: "Mình chỉ nói về Pokémon thôi" kèm vài gợi ý.

File [chat-rules.json](chat-rules.json) có bộ mẫu đầy đủ hơn, dùng làm điểm khởi đầu. Từ B30 file này chỉ để tham khảo; bản server dùng là [`internal/feature/chat/rules.json`](../../internal/feature/chat/rules.json). Phần nhận diện phức tạp trong đó (gõ sai tên, viết tắt, hỏi nối tiếp) không bắt buộc cho bản demo.

## Loại bubble

| Loại | Hiển thị |
|---|---|
| `text` | Đoạn chữ |
| `image` | Một ảnh lớn |
| `pokemon_card` | Ảnh, tên, hệ; bấm mở màn chi tiết |
| `pokemon_list` | Danh sách ngang, tối đa 10 con |
| `stats` | Thanh chỉ số |
| `evolution_chain` | Chuỗi ảnh kèm điều kiện |
| `compare` | Hai Pokémon cạnh nhau |

- App gặp loại lạ thì hiện phần chữ dự phòng, để bản cũ không lỗi.
- Thêm loại bubble mới thì phải cập nhật app. Thêm mẫu câu thì không.

## Dashboard

Một tab mới trong `/admin`:

- Danh sách mẫu câu kèm ví dụ và loại bubble, đọc thẳng từ file rule.
- Ô nhập câu để xem trước: khớp mẫu nào, trả bubble gì. Chạy cùng đoạn code mà app dùng.
- Hình bubble trên web chỉ gần giống trong app.

## Đề xuất: tạo cảm giác như AI

- Hiện "đang nhập..." khoảng 1 giây, rồi chữ chạy dần (làm ở app).
- Mỗi mẫu có 3-4 cách trả lời, chọn ngẫu nhiên.
- Tách thành nhiều bubble nối nhau.
- Nút gợi ý lấy từ danh sách mẫu nên bấm là chắc chắn khớp.
- Gọi là "trợ lý Pokémon", nói rõ là chạy theo mẫu câu nếu có người hỏi.

## API dự kiến

`POST /v1/chat` (cần đăng nhập)

```json
{ "messageId": "b7c1...", "text": "Pikachu tiến hóa thành gì" }
```

```json
{
  "intent": "evolution",
  "bubbles": [
    { "type": "text", "text": "Chuỗi tiến hóa của Pikachu:" },
    { "type": "evolution_chain", "pokemonId": 25, "fallbackText": "Pichu, Pikachu, Raichu" }
  ],
  "suggestions": ["Chỉ số Pikachu", "So sánh Pikachu và Raichu"],
  "creditCost": 1,
  "creditBalance": 19
}
```

Ví dụ rút gọn: bubble thật cần kèm đủ dữ liệu để app vẽ mà không phải gọi thêm API.

## Quy trình thêm rule

1. Nêu mẫu câu mới và câu trả lời mong muốn.
2. Sửa file rule, thêm câu ví dụ vào phần test.
3. Chạy lại toàn bộ test, tạo PR, deploy.

## Còn mở

- Duyệt lại mức 1 credit mỗi câu và danh sách câu miễn phí.

Mặc định nếu không có ý kiến khác:

- Không lưu lịch sử chat, mở lại là trống.
- Bản đầu chỉ hiểu và trả lời tiếng Việt.
