> **Lưu trữ lịch sử, không còn dùng; xem [docs/ops/runbook.md](../ops/runbook.md).** Đường dẫn file trong nội dung là bố cục cũ.

# Nhật ký dựng VPS (D01–D03, deploy B02, D11) — giải thích từng lệnh

> Ghi lại **chính xác** những gì đã làm ngày 2026-12-08 để có VPS an toàn, sẵn sàng chạy backend; mỗi lệnh có giải thích **nó làm gì** và **vì sao cần**. Dùng file này để: hiểu lại sau này, dựng lại khi VPS hỏng / đổi nhà cung cấp (VPS không có backup / snapshot), và làm mẫu cho môi trường khác.
>
> Không có bí mật nào trong file này (mật khẩu, token, khóa riêng). IP và tên miền không phải bí mật: ai cũng tra được qua DNS.

## Mục lục

0. [Bức tranh tổng thể](#0-bức-tranh-tổng-thể)
1. [Chọn và mua VPS](#1-chọn-và-mua-vps)
2. [Kiểm tra VPS ngay sau khi nhận](#2-kiểm-tra-vps-ngay-sau-khi-nhận)
3. [Mở cổng 80 / 443 ở tường lửa của nhà cung cấp](#3-mở-cổng-80--443-ở-tường-lửa-của-nhà-cung-cấp)
4. [Tên miền miễn phí bằng DuckDNS](#4-tên-miền-miễn-phí-bằng-duckdns)
5. [Phần 1 — SSH key](#5-phần-1--ssh-key)
6. [Phần 2 — Cập nhật hệ thống, user `deploy`, swap, múi giờ](#6-phần-2--cập-nhật-hệ-thống-user-deploy-swap-múi-giờ)
7. [Phần 3 — Khóa cửa: tường lửa, SSH chỉ bằng key, fail2ban, tự vá](#7-phần-3--khóa-cửa)
8. [Kiểm tra cuối cùng (từ bên ngoài)](#8-kiểm-tra-cuối-cùng-từ-bên-ngoài)
9. [Phần 4 (D02): Caddy + HTTPS](#9-phần-4--d02-caddy--https-cho-3-tên-miền)
10. [Phần 5 (D03): systemd + deploy tay](#10-phần-5--d03-systemd--deploy-tay)
    - 10a. [B02: deploy bản có SQLite](#10a-b02-deploy-bản-có-sqlite)
    - 10b. [D11: Caddy chia file theo app](#10b-d11-caddy-chia-file-theo-app)
    - 10c. [Ứng dụng thứ hai: hanzi](#10c-ứng-dụng-thứ-hai-trên-cùng-vps-hanzi)
11. [Trạng thái hiện tại](#11-trạng-thái-hiện-tại)
12. [Khi có sự cố](#12-khi-có-sự-cố)
13. [Dựng lại từ đầu (tóm tắt lệnh)](#13-dựng-lại-từ-đầu-tóm-tắt-lệnh)
14. [Thuật ngữ](#14-thuật-ngữ)

---

## 0. Bức tranh tổng thể

Một VPS mới cài là một máy Linux **đặt trên Internet, có IP công khai**. Ngay vài phút sau khi bật, sẽ có bot tự động quét mọi IP trên thế giới để dò mật khẩu SSH (`root` / `123456`...), tìm cổng database mở, v.v. Nên việc đầu tiên **trước khi chạy bất kỳ ứng dụng nào** là đóng mọi cửa không cần thiết.

Các lớp bảo vệ đã dựng, từ ngoài vào trong:

```
Internet
  │
  ▼
[1] Tường lửa của nhà cung cấp   ← chỉ cho 22 / 80 / 443 đi vào (mục 3)
  │
  ▼
[2] Tường lửa trên VPS (ufw)      ← lớp thứ hai, cũng chỉ 22 / 80 / 443 (mục 7.1)
  │
  ▼
[3] SSH (cổng 22)                 ← chỉ chấp nhận SSH key, cấm root, cấm mật khẩu (mục 7.2)
  │      + fail2ban: IP thử sai nhiều lần bị chặn tạm (mục 7.3)
  ▼
[4] User thường `deploy`          ← làm việc hằng ngày; muốn quyền root phải `sudo` + mật khẩu (mục 6.2)
  │
  ▼
[5] Hệ điều hành tự cài bản vá bảo mật (mục 7.4)
```

Nguyên tắc chung xuyên suốt:

- **Phòng thủ nhiều lớp**: một lớp sai cấu hình thì lớp khác vẫn chặn.
- **Quyền tối thiểu**: mỗi người / chương trình chỉ có đúng quyền cần dùng (không làm việc bằng `root`).
- **Luôn chừa đường lui**: khi đổi cấu hình SSH / tường lửa, luôn giữ một phiên SSH đang mở và thử phiên mới trước khi đóng phiên cũ.
- **Kiểm tra từ bên ngoài**: "tôi đã cấu hình" chưa đủ, phải thử từ máy khác xem thực tế có đúng không.

---

## 1. Chọn và mua VPS

| Thông số đã mua | Giá trị | Vì sao đủ |
|---|---|---|
| CPU | 1 vCPU (Intel Xeon Platinum / AMD EPYC) | Backend Go gần như không tốn CPU khi rảnh; chỉ nặng lúc sync ảnh lần đầu |
| RAM | 1 GB | 3 instance backend (dev / qa / prod) × ~40–60 MB + Caddy ~30 MB + hệ điều hành ~150–280 MB ≈ 450 MB. Gói 512 MB quá sát |
| Disk | 20 GB SSD/NVMe | Hệ điều hành ~3 GB, ảnh Pokémon ~450 MB × 3 môi trường, log, DB vài MB |
| IP | 1 IPv4 **public riêng** | Bắt buộc để chạy HTTPS trên cổng 80 / 443 chuẩn (xem dưới) |
| Hệ điều hành | Ubuntu 24.04 LTS | LTS = hỗ trợ bảo mật 5 năm; tài liệu nhiều nhất |
| Backup / Snapshot | **Không có** | Bù bằng: tài liệu này (dựng lại được) + backup DB prod ra ngoài VPS (task D05) |
| Giá | 60.500 đ / tháng (gồm VAT), trả **1 tháng** | Trả ngắn hạn để tự kiểm tra trước khi cam kết lâu |

**Vì sao loại gói "IP NAT" trước đó:** IP NAT nghĩa là nhiều VPS dùng chung một IP, mỗi VPS chỉ được vài cổng lẻ (vd. `:20010`). Không có cổng 80 / 443 thì Let's Encrypt không cấp được chứng chỉ HTTPS theo cách thông thường, URL phải kèm số cổng, và gói NAT thường là container (LXC / OpenVZ) bị giới hạn tường lửa / swap.

**Câu hỏi nên hỏi nhà cung cấp trước khi mua** (bản ít kỹ thuật): IP có phải IP riêng không (hay NAT)? Có phải KVM không? Cài được Ubuntu 24.04 không? Có chặn cổng 80 / 443 không? Có nút cài lại hệ điều hành không? Có được hủy / hoàn tiền vài ngày đầu không?

---

## 2. Kiểm tra VPS ngay sau khi nhận

Nhà cung cấp gửi: `ssh root@221.121.0.96` + mật khẩu root. Đăng nhập lần đầu bằng mật khẩu (lần duy nhất), rồi chạy:

```sh
systemd-detect-virt
grep PRETTY_NAME /etc/os-release
ip -4 addr | grep inet
curl -4 -s ifconfig.me; echo
free -h
df -h /
```

| Lệnh | Làm gì | Kết quả thực tế | Ý nghĩa |
|---|---|---|---|
| `systemd-detect-virt` | Cho biết máy đang chạy trên công nghệ ảo hóa nào | `kvm` | KVM = máy ảo đầy đủ, có kernel riêng → dùng được tường lửa, swap, systemd đầy đủ. Nếu ra `lxc` / `openvz` (container) thì nhiều thứ bị hạn chế |
| `grep PRETTY_NAME /etc/os-release` | In tên + phiên bản hệ điều hành | `Ubuntu 24.04.2 LTS` | Đúng bản đã chọn |
| `ip -4 addr \| grep inet` | Liệt kê IPv4 gắn trên các card mạng của VPS | `221.121.0.96/24 ... eth0` | IP public nằm **trực tiếp** trên card mạng `eth0` (không phải IP nội bộ `10.x`, `172.16–31.x`, `192.168.x`) |
| `curl -4 -s ifconfig.me` | Hỏi một dịch vụ bên ngoài "bạn thấy tôi đến từ IP nào?" | `221.121.0.96` | **Trùng** với IP trên card mạng → không có NAT ở giữa |
| `free -h` | RAM và swap (`-h` = đơn vị dễ đọc) | 954 MiB RAM, swap 0 | RAM đủ; swap chưa có (tạo ở mục 6.3) |
| `df -h /` | Dung lượng ổ của phân vùng gốc `/` | 20 G, dùng 2.9 G | Đủ chỗ |

Kiểm tra VPS gọi ra Internet được (backend sẽ phải tải dữ liệu từ PokeAPI và ảnh từ GitHub). `nc` (netcat) chưa được cài nên dùng `curl`:

```sh
curl -sI https://pokeapi.co/api/v2/pokemon/1 | head -1
```

- `curl -s` (silent: không in thanh tiến trình), `-I` (chỉ lấy header, không tải nội dung), `| head -1` (chỉ in dòng đầu). Kết quả mong đợi: `HTTP/2 200`.

### 2.1. Kiểm tra cổng 80 / 443 từ bên ngoài vào

Cần hai cửa sổ Terminal: một SSH vào VPS, một chạy trên Mac.

```sh
# Trên VPS: dựng một web server tạm, nghe ở cổng 80
python3 -m http.server 80
```

- `python3 -m http.server 80`: Python có sẵn trên Ubuntu; module `http.server` phục vụ file trong thư mục hiện tại qua HTTP. Chỉ dùng để thử, `Ctrl+C` để tắt. Phải chạy bằng root vì cổng < 1024 là "cổng đặc quyền".

```sh
# Trên Mac
curl -m 5 -s http://221.121.0.96/ | head -3
```

- `-m 5`: chờ tối đa 5 giây. Thấy HTML → cổng mở; chờ hết 5 giây không thấy gì → bị chặn ở đâu đó.

**Cách đọc kết quả khi không có server nghe** (mẹo hữu ích, đã dùng để chẩn đoán):

| Hiện tượng khi `curl` tới một cổng | Mã thoát `curl` | Nghĩa là |
|---|---|---|
| Bị từ chối **ngay lập tức** ("connection refused") | `7` | Gói tin **đã tới VPS**, chỉ là không có chương trình nào nghe ở cổng đó → đường mạng thông |
| **Treo** tới hết thời gian chờ | `28` | Gói tin bị **vứt bỏ âm thầm** ở đâu đó (tường lửa) → bị chặn |

Kết quả lần đầu: cổng 22 tới được, còn **80 / 443 bị treo (`28`)**. Trên VPS không có tường lửa nào:

```sh
nft list ruleset          # trống: không có luật nftables
iptables -S               # trống: không có luật iptables
systemctl is-active firewalld   # inactive
ufw status                # "command not found": chưa cài ufw
```

- `nftables` / `iptables`: hai cơ chế tường lửa của kernel Linux (nftables là bản mới; `ufw` và `fail2ban` đều sinh luật cho chúng). Cả hai trống + firewalld tắt → VPS không chặn gì → chỗ chặn nằm **bên ngoài VPS**, tức tường lửa của nhà cung cấp.

---

## 3. Mở cổng 80 / 443 ở tường lửa của nhà cung cấp

Nhiều nhà cung cấp có **tường lửa mạng** đặt trước VPS (trong trang quản lý: "Tường lửa", "Firewall", "Security Group"). Mặc định chỉ mở SSH (22). Đã thêm 2 quy tắc:

| Trường | Quy tắc 1 | Quy tắc 2 | Giải thích |
|---|---|---|---|
| Hướng | Đầu vào (IN) | Đầu vào (IN) | Áp cho kết nối **từ Internet vào** VPS. Chiều ra (VPS gọi PokeAPI...) đã được phép sẵn |
| Hành động | ACCEPT | ACCEPT | Cho qua |
| Giao thức | TCP | TCP | HTTP / HTTPS chạy trên TCP |
| Nguồn · IP | All | All | Ai trên Internet cũng được truy cập web (app của người dùng ở khắp nơi) |
| Nguồn · Cổng | All | All | Cổng phía máy khách là ngẫu nhiên → không bao giờ giới hạn cổng nguồn |
| Đích · IP | All | All | (chỉ có một IP) |
| Đích · Cổng | **80** | **443** | 80: HTTP (Let's Encrypt dùng để xác minh tên miền + chuyển hướng sang HTTPS). 443: HTTPS (app gọi API) |

**Không** dùng quy tắc mặc định của form ("Mọi giao thức" + mọi cổng + ACCEPT): như vậy là mở toàn bộ cổng, kể cả cổng nội bộ của backend (`8081`...) hay database nếu sau này có.

Sau khi thêm, `curl` từ Mac tới 80 / 443 chuyển từ "treo" (`28`) sang "refused ngay" (`7`) → đường đã thông.

> Vì sao cần cả tường lửa nhà cung cấp **và** `ufw` trên VPS (mục 7.1)? Phòng thủ nhiều lớp: lỡ ai đó (hay chính mình) mở nhầm một quy tắc ở trang quản lý, `ufw` vẫn chặn; ngược lại, lỡ một chương trình trên VPS mở cổng lạ, tường lửa ngoài vẫn chặn. Nhớ: **thêm cổng mới thì phải mở ở cả hai nơi**.

---

## 4. Tên miền miễn phí bằng DuckDNS

**Vì sao cần tên miền:** app Android chặn HTTP không mã hóa (cleartext) theo mặc định → cần HTTPS. Chứng chỉ HTTPS miễn phí (Let's Encrypt) cấp cho **tên miền**; DuckDNS cho subdomain `*.duckdns.org` miễn phí (tối đa 5 / tài khoản), không phải mua domain.

Đã tạo trên duckdns.org (đăng nhập bằng Google / GitHub), mỗi tên điền **current ip = `221.121.0.96`** → *update ip*:

| Môi trường | Tên miền |
|---|---|
| dev | `pokepoke-dev.duckdns.org` |
| qa | `pokepoke-qa.duckdns.org` |
| prod | `pokepoke-prod.duckdns.org` |

- **Staging tạm bỏ** cho nhẹ: app flavor `stg` gọi vào backend **qa** (cùng Firebase project nên Google login vẫn chạy). Khi cần stg riêng: thêm 1 subdomain + 1 instance.
- IP VPS là IP tĩnh → chỉ cần đặt một lần, không cần script cập nhật IP định kỳ.
- **Token DuckDNS** (hiện ở đầu trang) là bí mật: ai có token đổi được IP của tên miền → chuyển người dùng sang máy của họ. Không cần dùng ở Phase 1; không chia sẻ / commit.
- Trang DuckDNS có lúc không mở được: thử cửa sổ ẩn danh, trình duyệt khác, tắt chặn quảng cáo / VPN (đăng nhập dùng popup).

Kiểm tra tên miền đã trỏ đúng (trên Mac):

```sh
dig +short pokepoke-dev.duckdns.org A
```

- `dig`: công cụ hỏi DNS. `+short`: chỉ in kết quả. `A`: hỏi bản ghi IPv4. Kết quả: `221.121.0.96`.

---

## 5. Phần 1 — SSH key

**Vì sao không dùng mật khẩu:** mật khẩu đoán / dò được (bot thử hàng nghìn mật khẩu mỗi giờ) và có thể lộ. SSH key là cặp khóa: **khóa riêng** nằm trên Mac (không bao giờ rời máy), **khóa công khai** đặt lên VPS. Khi đăng nhập, VPS gửi một "câu đố" chỉ khóa riêng mới giải được → không có gì đi qua mạng để bị đánh cắp, và không thể dò như mật khẩu.

### 5.1. Tạo key (trên Mac)

```sh
ssh-keygen -t ed25519 -C "pokepoke-vps" -f ~/.ssh/pokepoke_vps
```

| Phần | Ý nghĩa |
|---|---|
| `ssh-keygen` | Công cụ tạo cặp khóa SSH (có sẵn trên macOS) |
| `-t ed25519` | Thuật toán Ed25519: hiện đại, khóa ngắn, nhanh, an toàn (thay cho RSA cũ) |
| `-C "pokepoke-vps"` | Chú thích gắn vào khóa công khai, để sau này nhìn file `authorized_keys` biết khóa nào của máy nào / mục đích gì |
| `-f ~/.ssh/pokepoke_vps` | Tên file. Dùng key **riêng cho project** thay vì key mặc định → lộ / thu hồi key này không ảnh hưởng chỗ khác |

Kết quả: `~/.ssh/pokepoke_vps` (**khóa riêng**, không bao giờ gửi cho ai / commit) và `~/.ssh/pokepoke_vps.pub` (khóa công khai, đưa lên VPS thoải mái).

**Passphrase**: mật khẩu mã hóa chính file khóa riêng. Lỡ mất laptop / lộ file, người khác vẫn không dùng được nếu không biết passphrase. Lưu passphrase trong password manager.

### 5.2. Đưa khóa công khai lên VPS

```sh
ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@221.121.0.96
```

- `ssh-copy-id`: đăng nhập (bằng mật khẩu root, lần cuối cùng), rồi **thêm** nội dung file `.pub` vào cuối `/root/.ssh/authorized_keys` trên VPS với đúng quyền file. `authorized_keys` = danh sách khóa công khai được phép đăng nhập vào user đó.

### 5.3. Tên tắt trong `~/.ssh/config` (trên Mac)

```
Host pokepoke-root
    HostName 221.121.0.96
    User root
    IdentityFile ~/.ssh/pokepoke_vps
    IdentitiesOnly yes
    AddKeysToAgent yes
    UseKeychain yes
```

| Dòng | Ý nghĩa |
|---|---|
| `Host pokepoke-root` | Tên tắt: gõ `ssh pokepoke-root` thay cho cả dòng dài |
| `HostName` | Địa chỉ thật (IP hoặc tên miền) |
| `User` | User trên VPS |
| `IdentityFile` | Dùng khóa riêng nào |
| `IdentitiesOnly yes` | **Chỉ** thử đúng khóa này. Không có dòng này, SSH thử lần lượt mọi khóa đang có → có thể bị server ngắt vì "quá nhiều lần xác thực thất bại" (và fail2ban tính là lần thử sai) |
| `AddKeysToAgent yes` | Nạp khóa vào `ssh-agent` (chương trình giữ khóa đã mở khóa trong bộ nhớ) → không phải gõ passphrase mỗi lần |
| `UseKeychain yes` | (riêng macOS) Lưu passphrase vào Keychain → kể cả sau khi khởi động lại Mac cũng không phải gõ lại |

Kiểm tra: `ssh pokepoke-root` vào thẳng `root@PokePoke:~#` mà không hỏi mật khẩu root.

---

## 6. Phần 2 — Cập nhật hệ thống, user `deploy`, swap, múi giờ

Chạy bằng `root` (`ssh pokepoke-root`), từng khối.

### 6.1. Cập nhật và cài công cụ

```sh
export DEBIAN_FRONTEND=noninteractive
apt update && apt full-upgrade -y
apt install -y ufw fail2ban unattended-upgrades sqlite3 curl cron rsync
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `export DEBIAN_FRONTEND=noninteractive` | Bảo trình cài gói **không hiện hộp thoại hỏi** (vd. "giữ file cấu hình cũ hay dùng bản mới?", "restart service nào?") mà dùng lựa chọn mặc định. Tránh bị kẹt ở màn hình xanh khó thao tác qua SSH |
| `apt update` | Tải **danh sách** gói mới nhất từ kho của Ubuntu (chưa cài gì) |
| `&&` | Chỉ chạy lệnh sau nếu lệnh trước thành công |
| `apt full-upgrade -y` | Nâng cấp **mọi** gói đã cài lên bản mới (gồm bản vá bảo mật, kernel). `full-` cho phép cài thêm / gỡ gói khi cần để nâng cấp trọn vẹn. `-y` tự trả lời "yes". Image của nhà cung cấp thường cũ vài tháng → phải vá ngay |
| `apt install -y ...` | Cài công cụ cần dùng: |
| · `ufw` | "Uncomplicated Firewall": giao diện dễ dùng cho tường lửa của Linux (mục 7.1) |
| · `fail2ban` | Đọc log, tự chặn IP đăng nhập sai nhiều lần (mục 7.3) |
| · `unattended-upgrades` | Tự cài bản vá bảo mật hằng ngày (mục 7.4) |
| · `sqlite3` | Công cụ dòng lệnh mở file SQLite: để xem / backup DB của backend |
| · `curl` | Gọi HTTP từ dòng lệnh: kiểm tra API, tải file |
| · `cron` | Chạy lệnh theo lịch: backup DB prod lúc 03:00 UTC (D05). Image Ubuntu tối giản của nhà cung cấp **không có sẵn** (thêm 2026-12-09: VPS này cài bù ở bước D05) |
| · `rsync` | Chép file qua SSH, chỉ chép phần mới: `deploy/pull-backup.sh` kéo backup về Mac (cần `rsync` ở **cả hai** đầu). Cũng không có sẵn (cài bù 2026-12-09) |

### 6.2. Tạo user `deploy`

**Vì sao không làm việc bằng `root`:** `root` có toàn quyền, gõ nhầm một lệnh (vd. `rm -rf` sai thư mục) là hỏng cả máy, và nếu lộ, kẻ tấn công có ngay toàn quyền. User thường + `sudo` buộc mỗi thao tác quyền cao phải gõ `sudo` (có chủ đích) và nhập mật khẩu (thêm một lớp nếu key SSH bị lộ). Tên `root` cũng là tên mọi bot dò đầu tiên.

```sh
adduser deploy
```

- Tạo user `deploy` + thư mục `/home/deploy` + nhóm cùng tên. Hỏi mật khẩu: mật khẩu này **chỉ dùng cho `sudo`**, không dùng để SSH (SSH sẽ chỉ nhận key). Lưu trong password manager. Các câu hỏi Full Name... bỏ trống.

```sh
usermod -aG sudo deploy
```

- `usermod`: sửa user. `-a` (append) `-G sudo`: **thêm** vào nhóm `sudo` (thiếu `-a` sẽ **thay** toàn bộ nhóm phụ). Trên Ubuntu, thành viên nhóm `sudo` được chạy lệnh với quyền root bằng `sudo <lệnh>` + mật khẩu của chính mình.

```sh
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys
```

- `install` vừa tạo / sao chép vừa đặt quyền + chủ sở hữu trong một lệnh (thay cho `mkdir` + `cp` + `chmod` + `chown`).
- `-d`: tạo thư mục. `-m 700`: chỉ chủ sở hữu đọc / ghi / vào được. `-o deploy -g deploy`: chủ là user / nhóm `deploy`.
- Dòng 2: chép danh sách khóa được phép của root sang `deploy` (cùng khóa `pokepoke_vps` vào được cả hai user), quyền `600` (chỉ chủ đọc / ghi).
- **Vì sao quyền quan trọng:** SSH **từ chối dùng** `authorized_keys` nếu thư mục / file cho người khác ghi được (chống việc user khác chèn khóa của họ vào). Sai quyền → "Permission denied (publickey)" dù khóa đúng.

### 6.3. Swap 1 GB và múi giờ

**Swap** là phần ổ đĩa dùng làm RAM dự phòng. Với 1 GB RAM, khi có đột biến (sync ảnh, resize, cài gói), thiếu RAM thì kernel sẽ **giết** một process (OOM killer), có thể chính là backend. Có swap thì máy chậm đi một chút thay vì chết process.

```sh
fallocate -l 1G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab
echo 'vm.swappiness=10' > /etc/sysctl.d/99-swap.conf && sysctl -p /etc/sysctl.d/99-swap.conf
timedatectl set-timezone UTC
```

| Lệnh | Ý nghĩa |
|---|---|
| `fallocate -l 1G /swapfile` | Tạo file 1 GB (cấp phát ngay, không phải ghi từng byte nên rất nhanh) |
| `chmod 600 /swapfile` | Chỉ root đọc / ghi. Swap có thể chứa nội dung RAM (cả bí mật) → không cho user khác đọc |
| `mkswap /swapfile` | Định dạng file thành vùng swap |
| `swapon /swapfile` | Bật dùng ngay |
| `echo '...' >> /etc/fstab` | `/etc/fstab` = danh sách thứ cần gắn khi khởi động. Thêm dòng này để **sau reboot swap vẫn bật**. `>>` là **nối thêm** vào cuối file (`>` sẽ ghi đè cả file → mất cấu hình ổ đĩa → máy không khởi động được!) |
| `vm.swappiness=10` | Mức "thích dùng swap" của kernel (0–100, mặc định 60). Đặt 10 = chỉ dùng swap khi RAM thật sự gần hết, vì swap trên đĩa chậm hơn RAM nhiều |
| `/etc/sysctl.d/99-swap.conf` + `sysctl -p` | Ghi thiết lập vào file để giữ sau reboot, và `sysctl -p` áp dụng ngay bây giờ |
| `timedatectl set-timezone UTC` | Đặt giờ hệ thống UTC: log, cron, thời gian trong DB thống nhất, không bị lệch khi đổi giờ / so sánh với server khác. App tự đổi sang giờ địa phương khi hiển thị |

### 6.4. Khởi động lại

```sh
reboot
```

- `apt full-upgrade` có thể đã cài kernel mới; kernel chỉ được nạp khi khởi động lại. Đồng thời kiểm tra luôn: sau reboot swap còn bật không (tức `/etc/fstab` đúng).

### 6.5. Tên tắt cho `deploy` (trên Mac, `~/.ssh/config`)

```
Host pokepoke
    HostName 221.121.0.96
    User deploy
    IdentityFile ~/.ssh/pokepoke_vps
    IdentitiesOnly yes
    AddKeysToAgent yes
    UseKeychain yes
```

Kiểm tra: `ssh pokepoke` → `sudo whoami` (nhập mật khẩu `deploy`) in `root`; `free -h` dòng Swap = `1.0Gi`.

---

## 7. Phần 3 — Khóa cửa

Chạy bằng `deploy` (`ssh pokepoke`). **Luôn giữ một cửa sổ SSH đang mở** trong suốt phần này: nếu cấu hình sai khiến không đăng nhập mới được, phiên đang mở vẫn còn để sửa.

### 7.1. Tường lửa trên VPS (`ufw`)

```sh
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow OpenSSH
sudo ufw allow 80,443/tcp
sudo ufw enable
sudo ufw status verbose
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `default deny incoming` | Mặc định **chặn mọi kết nối đi vào**; chỉ cổng được liệt kê mới qua. Nguyên tắc "đóng hết, mở từng cái" |
| `default allow outgoing` | Cho VPS **gọi ra** tự do (tải gói, gọi PokeAPI, Let's Encrypt, Google). Chặn chiều ra phức tạp mà lợi ích nhỏ với project này |
| `allow OpenSSH` | Mở cổng 22 (tên "OpenSSH" là profile có sẵn). **Phải chạy trước `enable`**, nếu không bật tường lửa xong là tự khóa mình ở ngoài |
| `allow 80,443/tcp` | Mở HTTP / HTTPS cho Caddy (sau này) |
| `enable` | Bật tường lửa ngay và tự bật lại sau mỗi lần khởi động. Hỏi "may disrupt existing ssh connections" → `y` (an toàn vì đã allow SSH) |
| `status verbose` | Xem luật đang áp dụng: phải có `22/tcp (OpenSSH)` và `80,443/tcp` là ALLOW IN |

Backend (sẽ nghe ở `127.0.0.1:8081...`) **không cần mở cổng**: `127.0.0.1` là địa chỉ nội bộ, chỉ chương trình trên chính VPS (Caddy) gọi được. Đây là cách giấu backend sau reverse proxy.

> **Lưu ý về Docker (nếu sau này học D-task Docker):** Docker tự chèn luật tường lửa riêng và **bỏ qua `ufw`** khi publish cổng (`-p 8080:8080`). Khi dùng Docker phải publish vào `127.0.0.1:8080:8080`.

### 7.2. SSH chỉ bằng key, cấm root

```sh
sudo tee /etc/ssh/sshd_config.d/10-hardening.conf >/dev/null <<'EOF'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
EOF
sudo sshd -t && sudo systemctl restart ssh
sudo sshd -T | grep -E '^(permitrootlogin|passwordauthentication|kbdinteractiveauthentication) '
```

**Cách ghi file bằng quyền root:**

- `<<'EOF' ... EOF` ("heredoc"): đưa đoạn chữ giữa hai dấu `EOF` làm đầu vào cho lệnh. Dấu nháy trong `'EOF'` để shell **không** diễn giải `$` hay ký tự đặc biệt bên trong.
- `sudo tee <file>`: ghi đầu vào ra file với quyền root. (Không dùng được `sudo echo ... > file` vì phần `> file` do shell của user `deploy` thực hiện, không có quyền root.) `>/dev/null`: `tee` cũng in lại nội dung ra màn hình, bỏ đi cho gọn.

**Vì sao đặt trong `sshd_config.d/10-hardening.conf`** thay vì sửa `/etc/ssh/sshd_config`: file chính có dòng `Include /etc/ssh/sshd_config.d/*.conf` ở **đầu**, và với `sshd`, **giá trị xuất hiện đầu tiên sẽ thắng**. Các file trong thư mục được đọc theo thứ tự tên; image của nhà cung cấp có sẵn `50-cloud-init.conf` (thường chứa `PasswordAuthentication yes` để lần đầu đăng nhập bằng mật khẩu). Đặt tên `10-...` để **được đọc trước** `50-...` → giá trị của mình thắng. Không sửa file gốc thì nâng cấp gói `openssh-server` không bị xung đột cấu hình.

| Dòng cấu hình | Ý nghĩa |
|---|---|
| `PermitRootLogin no` | Cấm SSH vào `root` (kể cả có key). Kẻ tấn công phải đoán thêm tên user, và vào được cũng không có ngay quyền root |
| `PasswordAuthentication no` | Tắt đăng nhập bằng mật khẩu → bot dò mật khẩu vô dụng hoàn toàn |
| `KbdInteractiveAuthentication no` | Tắt kiểu "keyboard-interactive" (một đường khác để hỏi mật khẩu); không tắt thì mật khẩu vẫn có thể lọt qua đường này |
| `PubkeyAuthentication yes` | Chỉ dùng SSH key (mặc định đã bật, ghi rõ cho chắc) |

| Lệnh | Ý nghĩa |
|---|---|
| `sshd -t` | **Kiểm tra cú pháp** cấu hình. Không in gì = hợp lệ. Có `&&` nên cấu hình lỗi sẽ **không** restart (restart với cấu hình lỗi có thể làm SSH không khởi động được → mất đường vào) |
| `systemctl restart ssh` | Khởi động lại dịch vụ SSH để áp dụng. Phiên đang mở **không bị ngắt** |
| `sshd -T \| grep ...` | In cấu hình **thực tế** sau khi gộp mọi file (`-T` = test + dump). Xác nhận cả 3 giá trị là `no`, tức `10-hardening.conf` đã thắng `50-cloud-init.conf` |

👉 Sau bước này: mở **cửa sổ mới**, `ssh pokepoke` vào được rồi mới làm tiếp.

### 7.3. fail2ban

```sh
sudo systemctl enable --now fail2ban
sudo fail2ban-client status sshd
```

- fail2ban đọc log đăng nhập; IP nào thất bại nhiều lần trong thời gian ngắn thì bị **chặn tạm** bằng luật tường lửa (mặc định: 5 lần sai trong 10 phút → chặn 10 phút).
- Đã tắt mật khẩu thì bot không thể vào, nhưng fail2ban vẫn có ích: giảm rác trong log, giảm tải, chặn bot dò lỗ hổng khác của SSH.
- Cấu hình mặc định của Ubuntu (`/etc/fail2ban/jail.d/defaults-debian.conf`) đã bật jail `sshd`, đọc log qua **systemd journal** (`backend = systemd`) và chặn bằng **nftables** → không cần chỉnh gì.
- `systemctl enable --now`: `enable` = tự chạy khi khởi động; `--now` = chạy luôn bây giờ.
- `fail2ban-client status sshd`: xem jail `sshd` (số lần thất bại, IP đang bị chặn).
- **Cẩn thận:** chính mình thử sai nhiều lần (vd. thiếu `IdentitiesOnly yes`, SSH thử 5 key sai) cũng bị chặn 10 phút. Khi đó chờ hết thời gian, hoặc vào bằng console web của nhà cung cấp và chạy `sudo fail2ban-client set sshd unbanip <IP của bạn>`.

### 7.4. Tự cài bản vá bảo mật

```sh
sudo tee /etc/apt/apt.conf.d/20auto-upgrades >/dev/null <<'EOF'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
EOF
sudo systemctl enable --now unattended-upgrades
systemctl is-active unattended-upgrades
```

- `Update-Package-Lists "1"`: mỗi ngày tự `apt update`. `Unattended-Upgrade "1"`: mỗi ngày tự cài bản cập nhật **bảo mật** (mặc định chỉ kho `-security`, không nâng phiên bản lớn → ít rủi ro làm hỏng app).
- Lý do: lỗ hổng mới được công bố liên tục; một VPS cá nhân rất dễ bị quên vá hàng tháng.
- Không tự reboot: bản vá kernel cần khởi động lại mới có hiệu lực. Thỉnh thoảng SSH vào thấy thông báo `*** System restart required ***` thì chủ động `sudo reboot` (backend chạy bằng systemd sẽ tự lên lại).

---

## 8. Kiểm tra cuối cùng (từ bên ngoài)

Chạy trên Mac (không phải trên VPS), vì mục tiêu là xem **thế giới bên ngoài** thấy gì:

```sh
ssh -o BatchMode=yes pokepoke-root true
# → root@221.121.0.96: Permission denied (publickey).   ✅ root bị cấm, kể cả có key

ssh -o PubkeyAuthentication=no -o PreferredAuthentications=password,keyboard-interactive deploy@221.121.0.96 true
# → Permission denied (publickey).   ✅ server chỉ đưa ra phương thức "publickey", không còn mật khẩu

ssh pokepoke 'systemctl is-active fail2ban unattended-upgrades ssh'
# → active active active   ✅

for p in 80 443 8080 3306; do curl -s -o /dev/null -m 5 http://221.121.0.96:$p/; echo "$p exit=$?"; done
# → 80 exit=7, 443 exit=7       ✅ mở (refused ngay vì chưa có Caddy)
# → 8080 exit=28, 3306 exit=28  ✅ bị chặn (treo)
```

- `-o BatchMode=yes`: SSH không bao giờ hỏi gì (mật khẩu / passphrase); thất bại thì báo lỗi ngay. Dùng trong script / kiểm tra tự động.
- Lệnh thứ hai cố tình **chỉ** dùng mật khẩu: server trả "Permission denied (publickey)" nghĩa là danh sách phương thức server chấp nhận chỉ còn `publickey`.
- `ssh pokepoke-root` giờ không dùng được nữa: đúng ý đồ; có thể xóa khối `Host pokepoke-root` khỏi `~/.ssh/config`.

---

## 9. Phần 4 — D02: Caddy + HTTPS cho 3 tên miền

Làm ngày 2026-12-08, sau D01. Mục tiêu: `https://pokepoke-{dev,qa,prod}.duckdns.org` có cert Let's Encrypt hợp lệ, `http://` tự chuyển sang `https://`. Backend chưa chạy (D03) nên mọi đường dẫn qua proxy trả **502**: đó là kết quả đúng ở bước này. Bản "chạy từ đầu" ngắn gọn: [deploy/install.md](install.md).

**Caddy là gì và vì sao chọn:** *reverse proxy*: đứng ở cổng 80 / 443, nhận request từ Internet, chuyển vào backend đang nghe ở `127.0.0.1:808x`. Caddy **tự xin và gia hạn** cert Let's Encrypt cho từng tên miền, nên không phải tự chạy `certbot`. Backend không bao giờ lộ ra Internet trực tiếp.

### 9.1. Điều kiện

```sh
dig +short pokepoke-dev.duckdns.org        # lặp lại với qa, prod: phải ra 221.121.0.96
sudo ufw status                            # phải có 80 và 443 ALLOW
```

- `dig +short <tên>`: hỏi DNS tên đó trỏ về IP nào, `+short` chỉ in IP. Sai IP thì Let's Encrypt xác thực thất bại.
- Cổng 80 **bắt buộc mở** dù cuối cùng người dùng dùng HTTPS: Let's Encrypt xác thực quyền sở hữu tên miền bằng cách gọi vào `http://<tên>/.well-known/acme-challenge/...` (kiểu **HTTP-01**).

### 9.2. Cài Caddy từ kho apt chính thức

Kho Ubuntu có Caddy nhưng cũ; dùng kho do chính Caddy duy trì để được bản mới + cập nhật qua `apt upgrade` / `unattended-upgrades`.

```sh
sudo apt install --yes debian-keyring debian-archive-keyring apt-transport-https curl
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | sudo tee /etc/apt/sources.list.d/caddy-stable.list
sudo chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg
sudo chmod o+r /etc/apt/sources.list.d/caddy-stable.list
sudo apt update
sudo apt install caddy
caddy version
systemctl is-active caddy
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `apt install --yes debian-keyring debian-archive-keyring apt-transport-https curl` | Công cụ để apt làm việc với kho bên thứ ba qua HTTPS và kiểm chữ ký: `*-keyring` là khóa của Debian / Ubuntu, `apt-transport-https` cho apt tải qua HTTPS (bản apt mới đã tích hợp, gói chỉ là gói rỗng để tương thích), `curl` để tải khóa. `--yes` tự trả lời yes |
| `curl -1sLf '<url>/gpg.key'` | Tải **khóa công khai** của kho Caddy. `-1` = `--tlsv1`: chỉ chấp nhận TLS từ 1.0 trở lên (không lùi về SSL cũ), `-s` im lặng, `-L` theo redirect, `-f` lỗi HTTP (404...) thì **thất bại** thay vì in trang lỗi vào file |
| `\| sudo gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg` | Khóa tải về ở dạng chữ (ASCII). `--dearmor` đổi sang dạng nhị phân mà apt đọc; `-o` ghi vào `/usr/share/keyrings/` (thư mục chuẩn cho khóa của kho ngoài). `sudo` vì thư mục thuộc root. Mục đích: apt chỉ tin gói **ký bởi đúng khóa này** (nếu không, ai chen vào đường tải có thể đưa gói giả) |
| `curl ... debian.deb.txt \| sudo tee /etc/apt/sources.list.d/caddy-stable.list` | Tải file mô tả kho (dòng `deb [signed-by=...] https://... any-version main`) rồi ghi vào `sources.list.d`. `tee` thay cho `>` vì phần chuyển hướng `>` do shell của `deploy` làm, không có quyền ghi (như mục 7.2). `signed-by` buộc kho này chỉ được ký bằng khóa ở bước trên, không phải mọi khóa apt đang tin |
| `sudo chmod o+r <khóa> <list>` | Thêm quyền **đọc cho "others"**. Hai file tạo bằng umask hạn chế có thể không đọc được với user `_apt` (apt tải gói bằng user này để giảm quyền); thiếu bước này `apt update` báo lỗi "NO_PUBKEY" / "not readable" |
| `sudo apt update` | Tải lại danh sách gói, giờ có thêm kho Caddy |
| `sudo apt install caddy` | Cài Caddy. Gói tự tạo: **user hệ thống `caddy`**, service **`caddy.service`** (systemd, chạy bằng user `caddy`, tự bật khi khởi động, cho phép bind cổng < 1024 bằng capability `CAP_NET_BIND_SERVICE` nên không cần root), file cấu hình mẫu **`/etc/caddy/Caddyfile`**, thư mục dữ liệu / cert `/var/lib/caddy` |
| `caddy version`, `systemctl is-active caddy` | Kiểm tra: bản cài (v2.11.9) và service ở trạng thái `active` |

### 9.3. Thư mục log và ảnh

```sh
sudo install -d -m 755 -o caddy -g caddy /var/log/caddy
for env in dev qa prod; do
  sudo install -d -m 755 /srv/pokepoke/$env/images
done
```

- `install -d`: tạo thư mục (và cả thư mục cha) **kèm quyền / chủ sở hữu trong một lệnh** (thay cho `mkdir` + `chmod` + `chown`), chạy lại nhiều lần không lỗi. `-m 755` quyền (chủ đọc / ghi / vào, người khác đọc / vào), `-o caddy -g caddy` chủ / nhóm.
- `/var/log/caddy`: nơi Caddy ghi access log (`<env>.access.log`, xoay vòng 10 MiB × 5 file, theo Caddyfile). Phải thuộc `caddy`, vì Caddy chạy bằng user `caddy`; thuộc root thì báo `permission denied`.
- `/srv/pokepoke/<env>/images`: ảnh Pokémon sau này do backend ghi, Caddy phục vụ thẳng từ đây (`file_server`, nhanh hơn qua Go). D02 chỉ cần Caddy **đọc**, nên để `root:root 755`; D03 đổi chủ sang `pokepoke` để backend ghi được. File ảnh sẽ có quyền 644 để `caddy` đọc.
- `for env in dev qa prod; do ... done`: vòng lặp shell, `$env` lần lượt là `dev`, `qa`, `prod`.

### 9.4. Đưa Caddyfile lên, kiểm tra, nạp

> **Cập nhật D11:** `deploy/Caddyfile` nay chỉ là file gốc (`import sites/*.caddy`) và cấu hình pokepoke nằm ở `deploy/caddy/sites/pokepoke.caddy`; log đổi thành `pokepoke-<env>.access.log`. Các lệnh dưới là bản D02 gốc (nhật ký lịch sử); cách làm hiện tại ở [deploy/install.md mục D11](install.md#d11-caddy-cho-nhiều-app).

```sh
# Mac (thư mục repo)
scp deploy/Caddyfile pokepoke:/tmp/Caddyfile
# VPS
sudo install -m 644 -o root -g root /tmp/Caddyfile /etc/caddy/Caddyfile
caddy fmt --diff /etc/caddy/Caddyfile
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo systemctl reload caddy
journalctl -u caddy -n 50 --no-pager | grep -i certificate
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `scp <file> pokepoke:/tmp/Caddyfile` | Chép file từ Mac sang VPS qua SSH (dùng alias `pokepoke`). Đưa vào `/tmp` vì `deploy` không ghi được `/etc/caddy`; bước sau mới dùng `sudo` đặt vào đúng chỗ |
| `sudo install -m 644 -o root -g root <nguồn> <đích>` | Như `cp` nhưng **đặt luôn quyền và chủ sở hữu** (file cấu hình hệ thống: root sở hữu, mọi người đọc, chỉ root sửa). `cp` để owner là người chạy và quyền theo umask, dễ sai |
| `caddy fmt --diff <file>` | Kiểm kiểu **định dạng** chuẩn (thụt lề tab...). Không in gì = đã chuẩn. Chỉ là vệ sinh, không ảnh hưởng chạy |
| `sudo -u caddy caddy validate --config <file> --adapter caddyfile` | Nạp thử cấu hình và kiểm lỗi **mà không chạy**. `--adapter caddyfile` nói rõ file ở định dạng Caddyfile (Caddy nội bộ dùng JSON). Chạy `-u caddy` (đúng user của service) vì `validate` cũng mở thử các file log: chạy bằng `deploy` sẽ báo `permission denied` ở `/var/log/caddy` dù cấu hình đúng. Thành công in `Valid configuration` |
| `sudo systemctl reload caddy` | Bảo Caddy **đọc lại cấu hình** không dừng tiến trình: kết nối đang mở không bị ngắt; nếu cấu hình lỗi thì Caddy giữ bản cũ. `restart` thì dừng hẳn rồi chạy lại (ngắt kết nối), chỉ dùng khi reload không đủ |
| `journalctl -u caddy -n 50 --no-pager` | Xem 50 dòng log cuối của service `caddy` (`-u` đơn vị, `-n` số dòng, `--no-pager` in thẳng ra thay vì mở trình xem) |
| `\| grep -i certificate` | Lọc dòng có "certificate" (không phân biệt hoa thường): tìm `certificate obtained successfully` cho từng tên miền |

### 9.5. Kiểm tra (DoD)

Chạy trên Mac, vì mục tiêu là xem thế giới bên ngoài thấy gì:

```sh
for env in dev qa prod; do
  echo "== $env"
  curl -sSI https://pokepoke-$env.duckdns.org | head -n 1
  curl -sSI http://pokepoke-$env.duckdns.org | grep -iE '^(HTTP|location)'
  echo | openssl s_client -connect pokepoke-$env.duckdns.org:443 -servername pokepoke-$env.duckdns.org 2>/dev/null \
    | openssl x509 -noout -issuer -dates
done
```

- `curl -sSI`: `-I` chỉ lấy **header** (gửi HEAD), `-s` tắt thanh tiến trình, `-S` nhưng **vẫn in lỗi** nếu có (kết hợp `-sS` để im lặng khi ổn, ồn khi hỏng). Không dùng `-k`: nếu cert sai thì `curl` phải báo lỗi.
- `head -n 1`: chỉ lấy dòng trạng thái. `grep -iE '^(HTTP|location)'`: giữ dòng trạng thái và header `location` (nơi bị chuyển tới).
- **`HTTP/2 502 Bad Gateway`**: Caddy nhận request nhưng **không nối được** backend ở `127.0.0.1:808x` (chưa chạy). Đó là bằng chứng HTTPS / cert đã hoạt động, chỉ thiếu phía sau. (Cert lỗi thì `curl` đã dừng trước khi có status.)
- **`308 Permanent Redirect` + `location: https://...`**: HTTP chuyển vĩnh viễn sang HTTPS (Caddy làm mặc định). 308 giữ nguyên method và body, khác 301 có thể đổi POST thành GET.
- `openssl s_client -connect host:443 -servername host`: mở kết nối TLS và in chứng chỉ; `-servername` gửi **SNI** để server biết trả cert của tên nào (3 tên miền chung 1 IP). `echo |` đóng đầu vào để lệnh thoát ngay. `openssl x509 -noout -issuer -dates`: chỉ in bên cấp (issuer) và ngày hiệu lực.

**Kết quả thực tế (2026-12-08):**

| Mục | Giá trị |
|---|---|
| Caddy | v2.11.9, `active` |
| Cert | cả 3 tên miền do Let's Encrypt cấp (issuer `YE1` / `YE2`), hiệu lực đến **2027-03-08**; Caddy tự gia hạn (khoảng 30 ngày trước hạn) |
| `https://...` | `HTTP/2 502` (chưa có backend) |
| `http://...` | `308` → `https://...` |
| `/var/log/caddy` | `caddy:caddy` 755 |
| `/srv/pokepoke/{dev,qa,prod}/images` | `root:root` 755 |

### 9.6. Sự cố thường gặp

- **Không lấy được cert** (`journalctl -u caddy` có lỗi ACME / timeout): kiểm tra theo thứ tự (1) `dig +short <tên>` ra `221.121.0.96`; (2) cổng 80 / 443 mở ở trang quản lý nhà cung cấp **và** `sudo ufw status`; (3) từ máy ngoài `curl -I http://<tên>` có tới Caddy không.
- **Rate limit Let's Encrypt**: đừng thử liên tục; thử bằng CA staging (`acme_ca https://acme-staging-v02.api.letsencrypt.org/directory` trong khối global) rồi bỏ dòng đó.
- **Lỗi cú pháp sau khi sửa**: luôn `validate` trước `reload`.

---

## 10. Phần 5 — D03: systemd + deploy tay

Làm ngày 2026-12-08, sau D02. Mục tiêu: backend bản B01 (release `46da2ff`, chỉ có `/health/live`) chạy ở cả 3 môi trường dưới **systemd** (tự chạy lại khi lỗi hoặc khi máy khởi động lại), chỉ nghe ở `127.0.0.1`, deploy bằng `deploy/deploy.sh`. Bản "chạy từ đầu" ngắn gọn: [deploy/install.md](install.md) mục D03.

**systemd là gì và vì sao dùng:** trình quản lý dịch vụ của Ubuntu. Ta viết một **unit template** `pokepoke-backend@.service`; `@dev`, `@qa`, `@prod` là ba *instance* của cùng template (`%i` trong file = tên instance), nên 3 môi trường dùng chung một file cấu hình. systemd lo: chạy bằng user riêng, đọc env file, restart khi lỗi, bật khi boot, gom log vào `journalctl`, và sandbox (hạn chế quyền của process).

### 10.1. User hệ thống và thư mục

```sh
sudo useradd --system --no-create-home --shell /usr/sbin/nologin pokepoke

for env in dev qa prod; do
  sudo install -d -m 755 -o root -g root /opt/pokepoke/$env
  sudo install -d -m 700 -o pokepoke -g pokepoke /var/lib/pokepoke/$env
  sudo install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/$env/images
done
sudo install -d -m 755 /opt/pokepoke/releases
sudo install -d -m 700 /etc/pokepoke
sudo install -d -m 750 -o root -g deploy /var/backups/pokepoke

id pokepoke
ls -ld /opt/pokepoke/* /var/lib/pokepoke/* /srv/pokepoke/*/images /etc/pokepoke
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `useradd --system` | Tạo user **hệ thống**: UID thấp (< 1000), không hết hạn mật khẩu, không hiện ở màn hình đăng nhập |
| `--no-create-home` | Không tạo `/home/pokepoke`: user này không cần thư mục riêng |
| `--shell /usr/sbin/nologin` | Không đăng nhập được (SSH, `su`). Lý do: nếu backend bị chiếm quyền, kẻ tấn công chỉ có quyền của `pokepoke`: không `sudo`, không đọc được `/etc/pokepoke/*.env` |
| `install -d -m 755 -o root -g root /opt/pokepoke/$env` | Thư mục chứa symlink `current` / `previous`. **root sở hữu**: `pokepoke` chỉ chạy (đọc) binary, không thay được binary của chính mình |
| `install -d -m 700 -o pokepoke -g pokepoke /var/lib/pokepoke/$env` | Nơi để DB SQLite (từ B02). `700`: chỉ `pokepoke` vào được, vì DB có dữ liệu user. Cũng là thư mục duy nhất ngoài `images` mà unit cho ghi (`ReadWritePaths`) |
| `install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/$env/images` | D02 đã tạo (`root:root`); chạy lại để đổi chủ cho backend ghi được. `755` để Caddy (user khác) đọc được |
| `install -d -m 755 /opt/pokepoke/releases` | Nơi mỗi bản build nằm trong thư mục riêng `releases/<version>/`, dùng chung cho mọi env (qa / prod chạy **đúng binary** đã thử ở dev) |
| `install -d -m 700 /etc/pokepoke` | Env file: chỉ root vào được thư mục (systemd đọc bằng root rồi mới hạ quyền) |
| `install -d -m 750 -o root -g deploy /var/backups/pokepoke` | Chỗ backup DB prod (D05): root sở hữu, nhóm `deploy` đọc được để kéo về Mac. Tạo sớm cho đủ bộ thư mục |
| `id pokepoke`, `ls -ld ...` | Kiểm tra: user có uid / gid; owner / quyền từng thư mục đúng như trên |

### 10.2. Env file (Mac → VPS)

```sh
# Mac
for env in dev qa prod; do scp deploy/env/$env.env.example pokepoke:/tmp/$env.env; done
# VPS
for env in dev qa prod; do sudo install -m 600 -o root -g root /tmp/$env.env /etc/pokepoke/$env.env; done
rm -f /tmp/dev.env /tmp/qa.env /tmp/prod.env
sudo ls -l /etc/pokepoke
```

- Mẫu `deploy/env/<env>.env.example` **không có bí mật** (Phase 1 không có biến bí mật nào) nên commit được; file thật `/etc/pokepoke/<env>.env` thì không bao giờ commit. Lúc này chỉ có `ENV` và `ADDR` (biến B01 đọc).
- `scp` vào `/tmp` vì `deploy` không ghi được `/etc/pokepoke`; `install -m 600 -o root -g root` đặt file kèm quyền: `600` = chỉ root đọc / ghi. Sau này file có thêm cấu hình nhạy cảm nên tạo đúng quyền ngay từ đầu.
- Không `cat` các file này (quy tắc: không in nội dung env file). Sau này thêm biến bằng `sudo nano /etc/pokepoke/<env>.env`.

### 10.3. Unit systemd

```sh
# Mac
scp deploy/pokepoke-backend@.service pokepoke:/tmp/pokepoke-backend@.service
# VPS
sudo install -m 644 -o root -g root /tmp/pokepoke-backend@.service /etc/systemd/system/pokepoke-backend@.service
rm -f /tmp/pokepoke-backend@.service
systemd-analyze verify pokepoke-backend@dev.service
sudo systemctl daemon-reload
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `install -m 644 ... /etc/systemd/system/` | `/etc/systemd/system` là chỗ unit do **admin** đặt (ưu tiên hơn unit của gói). `644 root:root` là quyền chuẩn của unit file |
| `systemd-analyze verify <unit>` | Kiểm cú pháp, tên directive, đường dẫn **mà không chạy**. Mac không có công cụ này nên kiểm trên VPS. Trước lần deploy đầu nó cảnh báo `Command /opt/pokepoke/dev/current/pokepoke-backend is not executable`: bình thường vì chưa có binary; mọi cảnh báo khác là lỗi thật |
| `systemctl daemon-reload` | Bảo systemd **đọc lại** các file unit. Bắt buộc sau mỗi lần thêm / sửa unit, nếu không systemd dùng bản cũ trong bộ nhớ |

Unit gồm: `User=pokepoke`, `EnvironmentFile=/etc/pokepoke/%i.env`, `ExecStart=/opt/pokepoke/%i/current/pokepoke-backend`, `Restart=on-failure` (+ `RestartSec=3`), `KillSignal=SIGTERM` + `TimeoutStopSec=15` (khớp graceful shutdown ≤ 10 s của backend), `MemoryMax=200M`, và sandbox: `NoNewPrivileges`, `ProtectSystem=strict` (cả hệ thống chỉ đọc), `ProtectHome`, `PrivateTmp`, `ReadWritePaths=/var/lib/pokepoke/%i /srv/pokepoke/%i/images` (chỉ hai chỗ này ghi được).

### 10.4. Deploy lần đầu (Mac)

```sh
git switch main && git pull --ff-only
deploy/deploy.sh dev
V=$(git rev-parse --short HEAD)
deploy/deploy.sh qa $V
deploy/deploy.sh prod $V
```

`deploy.sh <env>` làm (chi tiết deploy.md §8.2):

1. Từ chối chạy nếu working tree bẩn (version phải truy ngược về một commit); `ALLOW_DIRTY=1` cho phép với version `<sha>-dirty-<giờ UTC>`.
2. `make build-linux VERSION=<sha>`: binary **tĩnh** `linux/amd64` (`CGO_ENABLED=0`), nhúng version vào log khởi động.
3. `scp` binary lên `/tmp` của VPS.
4. **Một** phiên `ssh -t pokepoke "sudo bash -c ..."` chạy bằng root: `install` binary vào `releases/<version>/`; nếu `current` đang trỏ bản khác thì `previous` := `current`; `current` := bản mới (`ln -sfn`); `systemctl restart`; dọn release (giữ 5 bản mới nhất + mọi bản đang được `current` / `previous` của env nào trỏ tới). `-t` cấp terminal để `sudo` hỏi mật khẩu; gom vào một phiên nên chỉ nhập **một lần** mỗi deploy (sudoers không mật khẩu để dành D16).
5. Chạy `deploy/smoke.sh https://pokepoke-<env>.duckdns.org` (thử lại tối đa ~30 s vì restart mất ~1 s). Fail thì in lệnh rollback và thoát mã 1.

`deploy.sh qa $V` **không build lại**: dùng đúng binary đã thử ở dev, chỉ trỏ symlink và restart.

### 10.5. Tự chạy khi khởi động

```sh
sudo systemctl enable pokepoke-backend@dev pokepoke-backend@qa pokepoke-backend@prod
systemctl is-enabled pokepoke-backend@{dev,qa,prod}
systemctl is-active pokepoke-backend@{dev,qa,prod}
```

- `enable` tạo liên kết để systemd tự `start` unit khi boot. `deploy.sh` chỉ `restart` (chạy ngay, **không** bật lúc boot), nên `enable` làm riêng, sau lần deploy đầu (enable trước khi có binary sẽ lỗi `203/EXEC`).
- `is-enabled` / `is-active`: bật lúc boot hay chưa; đang chạy hay chưa. `{dev,qa,prod}` là brace expansion của shell: mở thành 3 đối số.

### 10.6. Kiểm tra (DoD)

```sh
# Mac: smoke 3 env
for env in dev qa prod; do deploy/smoke.sh https://pokepoke-$env.duckdns.org; done
# VPS: chỉ nghe ở 127.0.0.1
sudo ss -tlnp | grep pokepoke
```

- `ss -tlnp`: `-t` TCP, `-l` đang listen, `-n` hiện số (không dịch tên), `-p` hiện tiến trình (cần sudo để thấy tiến trình của user khác). Phải thấy `127.0.0.1:8081`, `:8082`, `:8083`; **không** được có `0.0.0.0` hay `[::]` (nghĩa là lộ ra Internet không qua Caddy).

**Thử rollback (dev).** Deploy một bản thứ hai (`ALLOW_DIRTY=1 deploy/deploy.sh dev` → version `46da2ff-dirty-20261208093615`), kiểm `current` / `previous` khác nhau, rồi rollback về `46da2ff` và smoke.

> Lưu ý: lần thử ngày 2026-12-08 dùng lệnh rollback **cũ** `ln -sfn $(readlink previous) current && systemctl restart ...`. Lệnh đó chỉ **sao chép** `previous` sang `current`, nên sau đó `current == previous == 46da2ff`: bản vừa rollback từ đó (`...-dirty-...`) không còn được symlink nào trỏ tới (bị dọn ở lần deploy sau) và không tiến lên lại được. Kết quả: dev đang ở `current = previous = 46da2ff` (đúng bản chuẩn, không hại gì). Lỗi này đã sửa: rollback giờ **hoán đổi** `current` ↔ `previous`:
>
> ```sh
> deploy/deploy.sh <env> --rollback     # một phiên ssh -t: swap current <-> previous, restart, rồi smoke
> deploy/deploy.sh <env> --rollback     # chạy lần nữa = tiến lên lại bản vừa rollback
> ```
>
> Hai bản luôn còn được symlink trỏ tới nên không bị dọn. Từ chối (thoát mã 1, không đổi gì) khi chưa có `previous`, khi `current == previous` (như dev hiện giờ), hoặc khi binary của `previous` không còn. Lần deploy kế tiếp lên dev sẽ tự có `previous` khác `current` và `--rollback` dùng được.

**Thử reboot.** `sudo reboot` lúc 2026-12-08 09:37:47 UTC; chờ ~1 phút, SSH lại: `systemctl is-active pokepoke-backend@{dev,qa,prod}` → `active` x3, `uptime -p` xác nhận máy vừa khởi động, smoke 3 env xanh.

**Kết quả thực tế (2026-12-08, user xác nhận DoD, reviewer kiểm):**

| Mục | Giá trị |
|---|---|
| Release | `46da2ff` ở cả dev / qa / prod |
| Dịch vụ | `pokepoke-backend@{dev,qa,prod}` `active` + `enabled` |
| Cổng | `ss -tln` chỉ `127.0.0.1:8081` / `8082` / `8083` |
| Smoke | xanh cả 3 env qua HTTPS |
| Rollback (dev) | deploy `46da2ff-dirty-20261208093615` → rollback về `46da2ff` → smoke xanh (bằng lệnh cũ, xem lưu ý trên) |
| Reboot | `sudo reboot` 09:37:47 UTC → cả 3 env tự `active`, smoke xanh |

### 10.7. Sự cố thường gặp

- `status=226/NAMESPACE`: một đường dẫn trong `ReadWritePaths` chưa tồn tại → làm lại 10.1.
- `status=203/EXEC`: chưa deploy (không có `current`) hoặc binary sai kiến trúc.
- `status=1` + log "ENV is required" / "DB_PATH is required": env file thiếu biến (đã thêm `DB_PATH` từ B02: xem PR của B02).
- Smoke 502 từ Caddy: backend chưa nghe cổng; kiểm `ADDR` trong env file khớp port của Caddyfile (8081 / 8082 / 8083).
- Log: `journalctl -u pokepoke-backend@<env> -f`.

---

## 10a. B02: deploy bản có SQLite

Làm ngày 2026-12-08, sau khi PR B02 và D11 đã merge (`main` = `6e53153`). B02 thêm DB, nên backend **không khởi động** nếu env file thiếu `DB_PATH`: phải thêm biến vào env file **trước** khi deploy.

### 10a.1. Thêm `DB_PATH` vào env file (VPS)

```sh
for env in dev qa prod; do
  sudo grep -q '^DB_PATH=' /etc/pokepoke/$env.env \
    || echo "DB_PATH=/var/lib/pokepoke/$env/pokepoke.db" | sudo tee -a /etc/pokepoke/$env.env >/dev/null
done
for env in dev qa prod; do sudo grep -c '^DB_PATH=' /etc/pokepoke/$env.env; done
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `sudo grep -q '^DB_PATH=' FILE` | `-q` = không in gì, chỉ trả mã thoát (0 = đã có dòng, 1 = chưa). `^` = khớp đầu dòng, để không khớp nhầm dòng comment `# DB_PATH=`. **Phải `sudo`**: `/etc/pokepoke` là `root` quyền 700 nên `deploy` không vào được; `grep` không sudo luôn thất bại (không đọc được file), mã thoát khác 0 và dòng bị thêm lại **mỗi lần** chạy. Đó là lỗi của lệnh B02 ban đầu (sửa ở D11) |
| `\|\|` | Chỉ chạy vế sau khi vế trước thất bại, tức chỉ thêm khi chưa có dòng: lệnh chạy lại được nhiều lần (idempotent) |
| `echo "..." \| sudo tee -a FILE >/dev/null` | `>>` do shell của `deploy` mở nên không ghi được vào file của root; `sudo tee -a` chạy bằng root và **nối thêm** (`-a`). `>/dev/null` để `tee` không in lại dòng vừa ghi |
| `sudo grep -c '^DB_PATH=' FILE` | Đếm số dòng khớp; phải là `1` ở cả 3 file (số `2` nghĩa là lệnh cũ đã thêm trùng, xóa bớt bằng `sudo nano`) |

Kết quả: `1 1 1` (mỗi env đúng một dòng).

### 10a.2. Deploy (Mac)

```sh
git switch main && git pull --ff-only     # main = 6e53153 (sau khi D11 merge)
deploy/deploy.sh dev                      # build + scp + symlink + restart + smoke (xem 10.4)
deploy/deploy.sh qa 6e53153               # cùng binary đã thử ở dev, không build lại
deploy/deploy.sh prod 6e53153
```

Kết quả thực tế: cả dev / qa / prod chạy release `6e53153` (`current`), `previous` = `46da2ff` (bản B01; `deploy.sh --rollback` đưa về được). Smoke xanh cả 3 env. `GET /health/ready` trả **503 `not_ready`**: đúng và chưa phải lỗi, vì catalog chưa được sync (B04 mới có `CatalogSync`); `/health/live` vẫn 200.

---

## 10b. D11: Caddy chia file theo app

Làm ngày 2026-12-08, sau B02. Mục tiêu: `/etc/caddy/Caddyfile` chỉ còn `import sites/*.caddy`; cấu hình pokepoke ở `/etc/caddy/sites/pokepoke.caddy`; log đổi thành `/var/log/caddy/pokepoke-<env>.access.log`. Lý do: VPS sắp có app thứ hai (mục 10c) và mỗi app một file `sites/<app>.caddy` thì không đè nhau. Bản "chạy từ đầu": [deploy/install.md](install.md) mục D11; quy ước: [deploy.md §7.1](../ops/deploy.md#71-quy-ước-nhiều-app-trên-một-vps).

**Thứ tự quan trọng:** cài `sites/pokepoke.caddy` **trước**, file gốc **sau**. File gốc mới thay hẳn file cũ (đang chứa 3 site); cài gốc khi chưa có file site thì glob rỗng và `reload` gỡ cả 3 site.

```sh
# Mac: đưa 2 file lên /tmp (deploy không ghi được /etc/caddy)
scp deploy/caddy/sites/pokepoke.caddy pokepoke:/tmp/pokepoke.caddy
scp deploy/Caddyfile pokepoke:/tmp/Caddyfile.new
# VPS
sudo install -d -m 755 /etc/caddy/sites
sudo install -m 644 -o root -g root /tmp/pokepoke.caddy /etc/caddy/sites/pokepoke.caddy
sudo cp /etc/caddy/Caddyfile /etc/caddy/Caddyfile.d02.bak
sudo install -m 644 -o root -g root /tmp/Caddyfile.new /etc/caddy/Caddyfile
caddy fmt --diff /etc/caddy/Caddyfile
caddy fmt --diff /etc/caddy/sites/pokepoke.caddy
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
sudo systemctl reload caddy
journalctl -u caddy -n 30 --no-pager
rm -f /tmp/pokepoke.caddy /tmp/Caddyfile.new
```

| Lệnh | Ý nghĩa / lý do |
|---|---|
| `install -d -m 755 /etc/caddy/sites` | Tạo thư mục (`-d`) với quyền 755 để user `caddy` đọc được; mọi app thả file `.caddy` vào đây |
| `install -m 644 -o root -g root SRC DST` | `cp` + đặt chủ / quyền trong một lệnh. File site cài **trước** vì chưa ai `import` nó nên chưa có tác dụng |
| `cp Caddyfile Caddyfile.d02.bak` | Sao lưu file gốc cũ để quay lại được (`sudo cp` ngược lại, rồi chưa `reload`); giữ lại ít ngày |
| `caddy fmt --diff` | So với định dạng chuẩn; không in gì là chuẩn (chỉ là vệ sinh, không ảnh hưởng chạy) |
| `sudo -u caddy caddy validate ...` | Kiểm cấu hình mà không áp dụng, bằng **user `caddy`** vì chỉ user đó mở được file log ở `/var/log/caddy`. Phải in `Valid configuration` và **không** có cảnh báo `No files matching import glob pattern` |
| `systemctl reload caddy` | Nạp cấu hình mới không ngắt kết nối đang có; cấu hình lỗi thì Caddy giữ bản cũ |
| `journalctl -u caddy -n 30` | Xem 30 dòng log gần nhất của Caddy để chắc không có lỗi sau reload |

Kết quả thực tế (user xác nhận, reviewer kiểm chỉ-đọc):

| Mục | Giá trị |
|---|---|
| `/etc/caddy/Caddyfile` | `import sites/*.caddy` |
| `/etc/caddy/sites/pokepoke.caddy` | đã cài |
| `caddy validate` | sạch (`Valid configuration`); `reload` OK |
| Smoke | OK trên dev / qa / prod |
| Log mới | `/var/log/caddy/pokepoke-{dev,qa,prod}.access.log` đang được ghi |
| Log cũ | `{dev,qa,prod}.access.log*` đã xóa (`sudo rm -f`) |
| Sao lưu | `/etc/caddy/Caddyfile.d02.bak` giữ lại tạm; xóa khi chắc |

---

## 10c. Ứng dụng thứ hai trên cùng VPS: `hanzi`

Từ 2026-12-08, VPS không còn chỉ chạy pokepoke. App `hanzi` (repo `KhangTranMinh/hanzi-writing-sheet`, có `deploy/install.md` riêng, do repo đó quản lý) cùng dùng Caddy theo quy ước [deploy.md §7.1](../ops/deploy.md#71-quy-ước-nhiều-app-trên-một-vps):

| Mục | Giá trị |
|---|---|
| User hệ thống | `hanzi` |
| Thư mục | `/opt/hanzi`, `/srv/hanzi/site`, `/etc/hanzi`, `/var/lib/hanzi` |
| systemd | `hanzi-api.service` (`MemoryMax=64M`, dùng ~2 MB) |
| Cổng | `127.0.0.1:8091` |
| Caddy | `/etc/caddy/sites/hanzi.caddy`; log `/var/log/caddy/hanzi.access.log` |
| Site | `https://hanzi-khang.duckdns.org` (không đăng nhập) |

Chi tiết bên trong hanzi nằm ở repo của nó, không ghi ở đây. Với pokepoke, điều cần nhớ: đừng sửa `/etc/caddy/sites/hanzi.caddy`, và đừng đặt cổng ngoài dải 8081–8089.

---

## 11. Trạng thái hiện tại

| Mục | Giá trị |
|---|---|
| IP | `221.121.0.96` (IPv4 riêng, KVM, Ubuntu 24.04 LTS) |
| Tên miền | `pokepoke-dev.duckdns.org`, `pokepoke-qa.duckdns.org`, `pokepoke-prod.duckdns.org` → cùng IP |
| Cổng mở | 22 (SSH), 80, 443 — ở **cả** tường lửa nhà cung cấp và `ufw` |
| Đăng nhập | `ssh pokepoke` (user `deploy`, key `~/.ssh/pokepoke_vps`); root và mật khẩu bị cấm |
| `sudo` | Cần mật khẩu của `deploy` (trong password manager) |
| Dịch vụ | `ssh`, `fail2ban` (jail sshd), `unattended-upgrades`, `caddy` (D02, v2.11.9; từ D11 chia `/etc/caddy/sites/*.caddy`), `pokepoke-backend@{dev,qa,prod}` (D03, systemd, `enabled`, nghe `127.0.0.1:8081/8082/8083`), `hanzi-api` (app thứ hai, `127.0.0.1:8091`, mục 10c) |
| Swap | 1 GB, swappiness 10 |
| Múi giờ | UTC |
| HTTPS | Cert Let's Encrypt hợp lệ cho 3 tên miền (đến 2027-03-08), HTTP → 308 → HTTPS; qua Caddy tới backend (smoke `/health/live` 200 cả 3 env) |
| Backend | Release `6e53153` (B02: SQLite + migration; `/health/ready` 503 `not_ready` đến B04) ở cả 3 env, `previous` = `46da2ff`; user `pokepoke`; env file `/etc/pokepoke/<env>.env` (600, root); deploy bằng `deploy/deploy.sh` (D03) |
| App khác | `hanzi` (mục 10c): `https://hanzi-khang.duckdns.org`, user `hanzi`, `MemoryMax=64M` |
| Chưa có | Google Cloud (D04), backup (D05): xem deploy.md |

**Bí mật cần giữ ngoài VPS** (password manager): passphrase của `~/.ssh/pokepoke_vps`, mật khẩu `deploy`, mật khẩu root ban đầu (chỉ dùng cho console web của nhà cung cấp), token DuckDNS, tài khoản trang quản lý VPS. **Backup file `~/.ssh/pokepoke_vps`**: mất file này và mất cả console web thì không vào được VPS.

---

## 12. Khi có sự cố

| Triệu chứng | Nguyên nhân thường gặp | Cách xử lý |
|---|---|---|
| `Permission denied (publickey)` với `deploy` | Sai key (thiếu `IdentityFile`), sai quyền `~/.ssh` trên VPS | `ssh -v pokepoke` xem chi tiết. Vào console web của nhà cung cấp → kiểm tra quyền `700` / `600` (mục 6.2) |
| SSH treo, không kết nối | IP bị fail2ban chặn; tường lửa | Chờ 10 phút; hoặc console web → `sudo fail2ban-client set sshd unbanip <IP>`; `sudo ufw status` |
| Lỡ khóa mình ở ngoài | Cấu hình SSH / ufw sai | **Console web** (VNC / "Console" trong trang quản lý) là đường vào không qua mạng / SSH: đăng nhập bằng `root` + mật khẩu ban đầu tại đó, sửa file / `ufw disable` |
| Web không vào được dù dịch vụ chạy | Thiếu cổng ở một trong hai tường lửa | `curl` từ Mac: `28` (treo) = tường lửa; `7` (refused) = không có gì nghe ở cổng |
| `*** System restart required ***` | Bản vá kernel đã cài | `sudo reboot` |
| Hết RAM / process bị giết | Đột biến bộ nhớ | `free -h`, `journalctl -k \| grep -i oom` |
| Hỏng nặng | — | Cài lại hệ điều hành từ trang quản lý → làm lại theo mục 13 (~20 phút) |

---

## 13. Dựng lại từ đầu (tóm tắt lệnh)

> **Từ D14 không phải dán các lệnh dưới đây nữa**: `deploy/bootstrap.sh` (idempotent, có `--dry-run`) làm trọn D01–D03 + D05 + D11, `deploy/provision.sh` chạy nó từ Mac rồi deploy 3 env; trình tự đầy đủ (VPS cũ còn sống / đã chết / chỉ restore) ở [deploy/migrate.md](../ops/runbook.md). Mục này giữ lại làm **bản lệnh tay** để hiểu từng bước hoặc khi script không dùng được.

Dùng khi cài lại hệ điều hành hoặc chuyển nhà cung cấp (VPS mới: cập nhật IP ở DuckDNS + `~/.ssh/config`, mở 80 / 443 ở tường lửa nhà cung cấp).

```sh
# Mac (đã có key thì bỏ qua ssh-keygen)
ssh-keygen -t ed25519 -C "pokepoke-vps" -f ~/.ssh/pokepoke_vps
ssh-keygen -R 221.121.0.96                       # xóa "dấu vân tay" của máy cũ nếu cài lại (tránh cảnh báo host key đổi)
ssh-copy-id -i ~/.ssh/pokepoke_vps.pub root@<IP>

# VPS, bằng root
export DEBIAN_FRONTEND=noninteractive
apt update && apt full-upgrade -y
apt install -y ufw fail2ban unattended-upgrades sqlite3 curl cron rsync
adduser deploy && usermod -aG sudo deploy
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
install -m 600 -o deploy -g deploy /root/.ssh/authorized_keys /home/deploy/.ssh/authorized_keys
fallocate -l 1G /swapfile && chmod 600 /swapfile && mkswap /swapfile && swapon /swapfile
echo '/swapfile none swap sw 0 0' >> /etc/fstab
echo 'vm.swappiness=10' > /etc/sysctl.d/99-swap.conf && sysctl -p /etc/sysctl.d/99-swap.conf
timedatectl set-timezone UTC
reboot

# VPS, bằng deploy (giữ một phiên SSH mở!)
sudo ufw default deny incoming && sudo ufw default allow outgoing
sudo ufw allow OpenSSH && sudo ufw allow 80,443/tcp && sudo ufw enable
printf 'PermitRootLogin no\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n' \
  | sudo tee /etc/ssh/sshd_config.d/10-hardening.conf >/dev/null
sudo sshd -t && sudo systemctl restart ssh        # thử ssh ở cửa sổ mới trước khi đóng phiên này
sudo systemctl enable --now fail2ban
printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' \
  | sudo tee /etc/apt/apt.conf.d/20auto-upgrades >/dev/null
sudo systemctl enable --now unattended-upgrades
```

Sau đó kiểm tra theo mục 8.

**D02 (Caddy + HTTPS)**, giải thích từng lệnh ở mục 9; bản đầy đủ có kiểm tra: [deploy/install.md](install.md):

```sh
# VPS, bằng deploy: cài Caddy từ kho chính thức (lệnh apt / gpg ở mục 9.2), rồi
sudo install -d -m 755 -o caddy -g caddy /var/log/caddy
for env in dev qa prod; do sudo install -d -m 755 /srv/pokepoke/$env/images; done
# Mac (D11: Caddy chia theo app): scp deploy/caddy/sites/pokepoke.caddy pokepoke:/tmp/pokepoke.caddy; scp deploy/Caddyfile pokepoke:/tmp/Caddyfile.new
sudo install -d -m 755 /etc/caddy/sites
sudo install -m 644 -o root -g root /tmp/pokepoke.caddy /etc/caddy/sites/pokepoke.caddy   # site TRƯỚC
sudo install -m 644 -o root -g root /tmp/Caddyfile.new /etc/caddy/Caddyfile              # file gốc (import sites/*.caddy) SAU
sudo -u caddy caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile && sudo systemctl reload caddy
```

**D03 (backend)**, giải thích từng lệnh ở mục 10; [deploy/bootstrap.md](bootstrap.md) gom toàn bộ từ VPS trắng đến 3 môi trường chạy:

```sh
# VPS, bằng deploy
sudo useradd --system --no-create-home --shell /usr/sbin/nologin pokepoke
for env in dev qa prod; do
  sudo install -d -m 755 -o root -g root /opt/pokepoke/$env
  sudo install -d -m 700 -o pokepoke -g pokepoke /var/lib/pokepoke/$env
  sudo install -d -m 755 -o pokepoke -g pokepoke /srv/pokepoke/$env/images
done
sudo install -d -m 755 /opt/pokepoke/releases && sudo install -d -m 700 /etc/pokepoke
sudo install -d -m 750 -o root -g deploy /var/backups/pokepoke
# Mac: scp deploy/env/<env>.env.example pokepoke:/tmp/<env>.env (3 env) và deploy/pokepoke-backend@.service pokepoke:/tmp/
# VPS: sudo install -m 600 -o root -g root /tmp/<env>.env /etc/pokepoke/<env>.env (3 env; nhớ DB_PATH từ B02)
sudo install -m 644 -o root -g root /tmp/pokepoke-backend@.service /etc/systemd/system/ && sudo systemctl daemon-reload
# Mac: deploy/deploy.sh dev; deploy/deploy.sh qa <sha>; deploy/deploy.sh prod <sha>
sudo systemctl enable pokepoke-backend@dev pokepoke-backend@qa pokepoke-backend@prod
```

---

## 14. Thuật ngữ

| Từ | Nghĩa |
|---|---|
| VPS | Máy chủ ảo: một phần của máy vật lý, có hệ điều hành riêng, mình toàn quyền |
| KVM / LXC / OpenVZ | Công nghệ ảo hóa. KVM = máy ảo đầy đủ (kernel riêng); LXC / OpenVZ = container dùng chung kernel, bị hạn chế |
| NAT | Nhiều máy dùng chung một IP public; chỉ một số cổng được chuyển tiếp vào từng máy |
| Cổng (port) | Số 0–65535 phân biệt dịch vụ trên cùng IP: 22 SSH, 80 HTTP, 443 HTTPS |
| SSH | Giao thức đăng nhập / điều khiển máy từ xa, có mã hóa |
| Reverse proxy | Chương trình đứng trước app, nhận request từ Internet rồi chuyển vào app nội bộ (ở đây: Caddy, task D02) |
| `sudo` | Chạy một lệnh với quyền root, có ghi log, cần mật khẩu của user |
| systemd / `systemctl` | Trình quản lý dịch vụ của Ubuntu: bật / tắt / tự khởi động / tự restart chương trình |
| journal / `journalctl` | Hệ thống log tập trung của systemd |
| Heredoc (`<<'EOF'`) | Cú pháp shell để đưa một đoạn văn bản nhiều dòng vào lệnh |
| Let's Encrypt | Tổ chức cấp chứng chỉ HTTPS miễn phí, tự động |
| DNS / bản ghi A | Hệ thống đổi tên miền → IP; bản ghi A = IPv4 |
