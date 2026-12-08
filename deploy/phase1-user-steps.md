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

## B06: cache ảnh (biến env mới `IMAGE_DIR`)

Làm **trước** lần deploy ở mục cuối file. Không có `IMAGE_DIR` backend vẫn chạy nhưng không tải ảnh (mọi URL ảnh là placeholder).

```sh
# [MAC] vào VPS
ssh pokepoke
# [VPS] thêm IMAGE_DIR cho từng env nếu chưa có (không in nội dung env file)
for env in dev qa prod; do
  sudo grep -q '^IMAGE_DIR=' /etc/pokepoke/$env.env || echo "IMAGE_DIR=/srv/pokepoke/$env/images" | sudo tee -a /etc/pokepoke/$env.env > /dev/null
done
# [VPS] kiểm mỗi env có đúng 1 dòng IMAGE_DIR (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^IMAGE_DIR=' /etc/pokepoke/$env.env; done
# [VPS] PUBLIC_IMAGE_BASE_URL (bắt buộc từ B04): thêm nếu thiếu, mỗi env một URL riêng
for env in dev qa prod; do
  sudo grep -q '^PUBLIC_IMAGE_BASE_URL=' /etc/pokepoke/$env.env || echo "PUBLIC_IMAGE_BASE_URL=https://pokepoke-$env.duckdns.org/images" | sudo tee -a /etc/pokepoke/$env.env > /dev/null
done
# [VPS] kiểm mỗi env có đúng 1 dòng PUBLIC_IMAGE_BASE_URL (mong đợi: ba dòng "1")
for env in dev qa prod; do sudo grep -c '^PUBLIC_IMAGE_BASE_URL=' /etc/pokepoke/$env.env; done
# [VPS] kiểm thư mục ảnh thuộc user pokepoke, quyền 755 (mong đợi: "pokepoke pokepoke 755" cho cả ba)
stat -c '%U %G %a' /srv/pokepoke/dev/images /srv/pokepoke/qa/images /srv/pokepoke/prod/images
# [VPS] thoát
exit
```

Dừng và báo lại nếu số dòng khác 1 hoặc owner / quyền khác mong đợi (chạy lại `install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/<env>/images`, deploy.md §5).
Sau deploy, ảnh được tải nền (2 tải song song, trang đầu trước); vài phút đầu một số ảnh vẫn là placeholder, đó là bình thường. `SERVE_IMAGES` để mặc định (Caddy phục vụ `/images`).

## B07: fuzzy search

Không có việc nào cho user: không có biến env mới, không cần deploy riêng (deploy ở mục cuối file).
