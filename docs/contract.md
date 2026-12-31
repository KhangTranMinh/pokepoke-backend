# Kiểm tra hợp đồng API tự động

> Trạng thái: **kế hoạch** (2026-12-31), chưa code. Task: backend B58, B59 ([tasks.md](tasks.md)); Android T77, iOS I52, cross-platform C15.

## Vấn đề

`api.md` viết tay. Mỗi app tự chép ví dụ JSON vào test của mình, nên khi backend đổi field thì test của app vẫn xanh với mẫu cũ, tới lúc chạy tay mới lộ.

## Cách làm

```
openapi.yaml ──kiểm──▶ response thật trong test của backend ──sinh──▶ contract/examples/*.json
                                                                            │ chép nguyên file
                                          Android · iOS · CMP · Flutter ◀───┘ giải mã bằng DTO thật
```

| File (repo backend) | Vai trò |
|---|---|
| `contract/openapi.yaml` | **Nguồn chuẩn về hình dạng**: đường dẫn, tham số, field, kiểu, bắt buộc hay không, `null`, enum, mã lỗi |
| `contract/examples/<operationId>.<trường hợp>.json` | JSON mẫu, **do test của backend sinh ra** từ handler thật, không viết tay |
| `docs/api.md` | Giữ phần OpenAPI không nói được: luật nghiệp vụ, thứ tự xét, khi nào gọi, ghi chú cho client |

Đổi API: sửa `openapi.yaml` và `api.md` → sửa backend → sinh lại mẫu → từng app chép mẫu mới, test đỏ ở đâu thì sửa ở đó.

## Quyết định

| Điểm | Chọn | Lý do |
|---|---|---|
| Version | OpenAPI 3.0.3, viết tay một file | Handler là `net/http` thuần, không sinh spec từ code; mức hỗ trợ 3.1 của thư viện Go chưa xác nhận được |
| Kiểm ở backend | `github.com/getkin/kin-openapi`, **chỉ import trong test** | Không vào binary. Bản mới nhất ngày 2026-12-31: v0.154.0; pin lúc làm |
| Field thừa | Test của backend báo lỗi khi response có field không khai trong spec | Đổi tên field phải đỏ cả hai chiều. App vẫn bỏ qua field lạ lúc chạy |
| App kiểm bằng gì | **Không thêm thư viện OpenAPI.** Giải mã mẫu bằng DTO thật rồi so với giá trị mong đợi | Mẫu đã được backend kiểm theo spec. Chỉ "giải mã không lỗi" thì chưa đủ: DTO có giá trị mặc định sẽ nuốt field bị đổi tên |
| App lấy mẫu | Script chép từ repo backend ở **một commit cố định**, ghi SHA vào `contract/VERSION` của app; mẫu được commit vào repo app | Test chạy được khi không có mạng và không cần repo backend nằm cạnh |
| Sinh code DTO từ spec | Không | DTO đang ít và gọn; sinh code thêm một bước build cho cả 4 client |
| Phạm vi | Mọi `/v1/*` đang chạy. Không gồm endpoint `(P2)`, `/admin`, `/pay`, `/images`, tin FCM | Những phần đó không phải JSON API của client hoặc chưa có |

## Backend kiểm những gì

1. **Response:** helper test `contracttest.Check(t, req, rec)` kiểm status, `Content-Type` và body theo spec. Gọi trong các `http_test.go` đang có, gồm cả trường hợp lỗi.
2. **Request:** body hợp lệ trong test phải khớp spec.
3. **Đủ endpoint, hai chiều:** route `/v1/*` có trong server mà thiếu trong spec thì đỏ, và ngược lại. `ServeMux` không liệt kê được route nên cần một chỗ ghi lại pattern lúc đăng ký; chọn cách nhỏ nhất khi làm.
4. **Mẫu còn mới:** `make contract-examples` sinh lại; `make ci` đỏ nếu kết quả khác file đã commit. Mẫu phải ổn định: `Clock` giả, id và token cố định.
5. **Không lộ dữ liệu thật:** mẫu chỉ dùng email `example.com` và token giả.

Mẫu tối thiểu cho mỗi endpoint: một thành công, từng lỗi có field phụ (api.md §7), và mỗi biến thể có hình dạng khác nhau (7 loại bubble, 5 kết quả quiz, 4 trạng thái gói).

## Mỗi app kiểm những gì

1. Mọi mẫu của endpoint app đang gọi được giải mã bằng DTO thật và so với giá trị mong đợi.
2. Body app gửi đi bằng đúng mẫu request.
3. Mẫu không dùng phải nằm trong danh sách bỏ qua kèm lý do. Nhờ vậy endpoint mới không bị quên.
4. Script `--check` báo mẫu trong app khác backend ở SHA đang ghi, hoặc backend `main` đã có mẫu mới hơn.

Mẫu cố ý sai (field lạ, bubble lạ, thiếu field) vẫn viết trong test của app, không đặt trong `contract/`.

## Giới hạn

Cách này bắt lỗi **hình dạng dữ liệu**. Nó không thay việc thử tay: push thật, trang thanh toán trong trình duyệt, hai máy tranh một món.
