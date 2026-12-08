# Phase 1 — việc user chạy tay (B05 → D05)

> Tạo trong chế độ batch (CLAUDE.md). Mỗi task thêm bước của mình **vào cuối** file này, theo đúng thứ tự cần chạy.
> Nhãn: **[MAC]** terminal trên Mac (kể cả lệnh tự `ssh` vào VPS), **[VPS]** sau khi `ssh pokepoke`, **[TRÌNH DUYỆT]** thao tác trên web (Google Cloud console...).
> Lỗi ở bước nào thì **dừng** và báo lại; đừng chạy tiếp. Không cần copy output: báo "xong" để agent tự kiểm tra (chỉ đọc).

## 0. Trước khi bắt đầu

- [MAC] PR Phase 1 đã được merge vào `main` (merge commit hoặc rebase, không squash).

```sh
# [MAC] lấy main mới nhất
cd /Users/khang.tm/qualgo-macbook/other-projects/pokepoke-backend
git switch main && git pull --ff-only
```

## B05: detail + warmup

Không có việc nào cho user: không có biến env mới, không cần deploy riêng (deploy một lần ở mục cuối file). Sau khi deploy, warmup chạy nền khoảng 5–15 phút; trong lúc đó `types` ở list có thể còn rỗng, đó là bình thường.
