# Quyết định

> Ghi mọi chỗ tài liệu chưa nói rõ mà đã chọn một phương án, và mọi chỗ lệch khỏi tài liệu (version, API thư viện khác thực tế). Mới nhất ở cuối. Mỗi dòng: ngày · task · quyết định · lý do ngắn.

| Ngày | Task | Quyết định | Lý do |
|---|---|---|---|
| 2026-12-08 | – | Thiết kế ban đầu chép từ `docs/backend/` của repo app `pokepoke` (PR #45); từ nay tài liệu gốc ở `docs/` của repo này | Backend là repo riêng |
| 2026-12-08 | – | Go + SQLite + Caddy + systemd trên một VPS; không Docker bắt buộc | README.md §Tóm tắt lựa chọn, plan.md §2.1 |
| 2026-12-08 | – | Phase 1 = Pokémon API + Google login + session + `/v1/me` + favourite + deploy + backup prod; MFA, email / mật khẩu / OTP sang Phase 2 | App Android dùng được sớm nhất; Phase 1 không cần SMTP |
| 2026-12-08 | – | 3 môi trường dev / qa / prod trên cùng VPS, mỗi env một instance; staging tạm bỏ (app `stg` gọi qa) | Chỉ khác base URL; VPS 1 GB đủ cho 3 instance |
| 2026-12-08 | D01 | VPS Việt Nam KVM 1 GB / 20 GB, IPv4 riêng `221.121.0.96`, không backup / snapshot; DuckDNS `pokepoke-{dev,qa,prod}` | vps-setup.md |
| 2026-12-08 | – | Repo `pokepoke-backend` **public** | Không chứa bí mật (IP / tên miền tra được qua DNS); GitHub Actions miễn phí không giới hạn phút. Không bao giờ commit `configs/credentials/`, env file thật, khóa |
