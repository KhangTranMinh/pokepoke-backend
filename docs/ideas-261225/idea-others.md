# Các ý khác đã trao đổi

Chưa ý nào ở đây được chốt.

## 1. Gửi email từ app (liên quan D18, B16)

Câu hỏi ban đầu: tự dựng mail server trên VPS hiện có được không? **Được**, nếu chỉ gửi đi bằng Postfix và chấp nhận mail có thể vào spam.

Điều kiện để mail không bị từ chối hẳn:

- Nhà cung cấp VPS không chặn cổng 25 chiều ra. Đây là điều kiện quyết định.
- Reverse DNS của IP trỏ về `pokepoke-khang.duckdns.org`.
- Bản ghi SPF đặt trong TXT của DuckDNS.

Kiểm tra trên VPS:

```sh
nc -vz -w 5 gmail-smtp-in.l.google.com 25
dig +short -x 221.121.0.96
```

An toàn: Postfix chỉ nghe `127.0.0.1`, không mở cổng 25 chiều vào.

| Hướng | Hợp khi |
|---|---|
| Gmail SMTP (kế hoạch hiện tại) | Ít người dùng, muốn nhanh |
| Dịch vụ gửi mail + tên miền riêng | Mở cho người dùng thật |
| Tự dựng Postfix | Muốn học |

**Còn mở:** kết quả hai lệnh kiểm tra; có cần đăng ký bằng email lúc này không, khi app đã có đăng nhập Google.

## 2. Thông báo trên iOS khi không có Apple Developer

- Push thật, TestFlight và App Store đều cần tài khoản trả phí (99 USD/năm).
- Đề xuất: dùng **local notification** cho thông báo Pokémon ngẫu nhiên. App tự đặt lịch trên máy, không cần tài khoản trả phí.
- Cho người khác dùng trên iPhone: làm bản web (PWA), hoặc trả phí Apple Developer.
- Android: thiếu Google Play Console (25 USD, một lần) thì chỉ không đưa lên Google Play được.

## 3. Bỏ chặn đăng nhập ở màn chi tiết

App đang bắt đăng nhập mới xem được chi tiết Pokémon, trong khi API không yêu cầu. Đề xuất cho xem tự do, chỉ hỏi đăng nhập khi bấm yêu thích.

**Còn mở:** đây có phải chủ ý ban đầu không? Quy tắc này đang ghi trong yêu cầu của cả Android và iOS.
