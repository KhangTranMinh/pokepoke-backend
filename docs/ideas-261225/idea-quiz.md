# Mini game: đoán tên Pokémon

## Mục tiêu

Người chơi nhìn bóng đen của một Pokémon và chọn đúng tên. Trả lời đúng thì được credit.

## Đã chốt

- Có dashboard để tạo quiz: ảnh bóng đen kèm các lựa chọn tên.
- Chủ dự án là người tạo quiz.
- App tải danh sách quiz ngẫu nhiên.
- Làm đúng thì được credit, dùng để đổi quà ([idea-rewards.md](idea-rewards.md)) và hỏi chatbot ([idea-chatbot.md](idea-chatbot.md)).

## Luồng chính

1. Admin tạo quiz trên `/admin` và bật quiz.
2. App tải một nhóm quiz ngẫu nhiên mà user chưa trả lời.
3. User chọn một tên, app gửi lựa chọn lên server.
4. Server chấm. Sai mà còn lượt thử lại thì chỉ báo sai. Còn lại thì trả kết quả, đáp án đúng, ảnh đầy đủ và số credit mới.

## Đề xuất

**Dashboard**

- Chọn Pokémon, server tự tạo bóng đen từ ảnh đã lưu. Cần kiểm tra ảnh có nền trong suốt không.
- Nhập 3 tên sai, hoặc bấm để hệ thống gợi ý.
- Xem trước, bật/tắt từng quiz.
- Upload ảnh riêng để làm sau. Giới hạn request hiện là 16 KB nên cần mở riêng cho trang này.

**Chống gian lận**

- API không trả đáp án khi tải quiz.
- Tên file ảnh bóng đen là chuỗi ngẫu nhiên, không chứa ID Pokémon.
- Mỗi user chỉ trả lời mỗi quiz một lần. Có gói thì câu sai được trả lời lại 1 lần (tháng) hoặc 2 lần (năm), xem [idea-payments.md](idea-payments.md). Mỗi (user, quiz) chỉ có một dòng kết quả, kèm số lần đã thử. Credit chỉ được cộng một lần.
- Chấm điểm và cộng credit nằm trong cùng một transaction.

**Credit**

- Đúng: +10. Sai: 0, không trừ điểm.
- Tối đa **10 quiz mỗi ngày** cho mỗi user, tính theo giờ Việt Nam, reset lúc 0 giờ. Câu sai cũng tính vào 10 câu.
- Tặng 20 credit lần đầu, để user thử được chatbot trước khi chơi.
- Các con số nằm trong cấu hình. Bảng đầy đủ: [ideas-overview.md](ideas-overview.md).
- Lưu lịch sử từng lần cộng/trừ kèm lý do, không chỉ lưu số dư.

**Khi hết quiz**

- Hết lượt trong ngày: hiện "Mai quay lại nhé" kèm thời gian còn lại.
- Đã trả lời hết quiz đang có: báo chưa có quiz mới. Mỗi quiz chỉ trả lời một lần, nên user chơi đều cần khoảng 300 quiz mỗi tháng. Nên có nút tạo quiz hàng loạt: chọn nhiều Pokémon, hệ thống tự làm bóng đen và chọn tên sai, admin duyệt lại.

## Dữ liệu dự kiến

| Bảng | Nội dung |
|---|---|
| `quiz` | Pokémon đúng, tên file bóng đen, trạng thái bật/tắt |
| `quiz_option` | Các lựa chọn tên của quiz |
| `quiz_answer` | User, quiz, các lựa chọn đã thử, số lần thử, kết quả, thời điểm; duy nhất theo (user, quiz) |

Credit dùng chung `credit_accounts` và `credit_entries` của đợt 0.

## API dự kiến

| Method | Đường dẫn | Việc |
|---|---|---|
| GET | `/v1/quizzes/random?limit=10` | Lấy quiz ngẫu nhiên chưa trả lời |
| POST | `/v1/quizzes/{id}/answer` | Gửi lựa chọn, nhận kết quả |

Số dư và lịch sử credit: [wave-0-api.md](wave-0-api.md) §14.

## Còn mở

- Duyệt lại các con số credit ở phần đề xuất.

Mặc định nếu không có ý kiến khác:

- Phải đăng nhập mới chơi được.
- Tên lựa chọn dùng tên tiếng Anh như trong app hiện tại.
