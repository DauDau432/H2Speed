# H2Speed 2.2

Công cụ Go đo tốc độ nhiều tuyến bằng Ookla Speedtest CLI. Chương trình tự chọn máy chủ phù hợp với vị trí VPS, kiểm tra khả dụng trước và chỉ chạy download/upload tuần tự trên các máy hoạt động.

## Cài đặt hoặc cập nhật

Chạy một lệnh trên Ubuntu, Debian, CentOS, AlmaLinux, Rocky Linux, RHEL, Oracle Linux, Alpine hoặc openSUSE:

```bash
bash <(curl -Ls https://raw.githubusercontent.com/DauDau432/H2Speed/main/install.sh)
```

Sau khi cài xong:

```bash
h2speed
```

Cùng một lệnh cài đặt được dùng cho cả máy mới và máy đã cài:

- Thành phần còn thiếu sẽ được cài.
- Ookla Speedtest CLI đã có thì được giữ nguyên.
- H2Speed đã đúng checksum thì không tải lại binary.
- Có bản H2Speed mới thì tự cập nhật.
- Cấu hình mặc định chưa bị sửa thì tự cập nhật.
- Cấu hình đã tùy chỉnh được giữ nguyên; bản mới lưu tại `/etc/h2speed/servers.json.new`.
- Toàn bộ đầu ra cài gói và tải file được ghi ẩn. Nếu có lỗi, script mới in phần nhật ký cần thiết.

## Cơ chế đo

1. Lấy danh sách máy chủ gần VPS bằng Ookla CLI và API Speedtest.
2. Với Viettel và FPT Việt Nam, lọc theo nhà mạng rồi ưu tiên máy gần VPS.
3. Với Singapore, Đài Loan, Hong Kong, Nhật Bản và Mỹ, tìm máy gần tọa độ khu vực cần đo.
4. Kiểm tra `Idle Latency` từng ứng viên.
5. ID lỗi được bỏ qua và chuyển sang ứng viên dự phòng.
6. Chạy download/upload lần lượt để các bài đo không tranh băng thông.
7. In bảng kết quả căn thẳng cột.
8. Lưu máy chủ đã chọn vào `/etc/h2speed/cache.json`; lần sau ưu tiên cache và chỉ dò lại khi máy cached lỗi.

VPS Hà Nội thường chọn máy phía Bắc; VPS TP.HCM thường chọn máy phía Nam. Không cần dùng cấu hình riêng cho từng vùng.

## Lệnh sử dụng

Chạy cấu hình mặc định:

```bash
h2speed
```

Chỉ định cấu hình khác:

```bash
h2speed -config /duong-dan/servers.json
```

Xuất CSV:

```bash
h2speed -csv > result.csv
```

Xem danh sách điểm đo:

```bash
h2speed -list
```

Xem phiên bản:

```bash
h2speed -version
```

Điều chỉnh timeout:

```bash
h2speed \
  -probe-timeout 18s \
  -discovery-timeout 12s \
  -timeout 2m \
  -pause 1s
```

## Cài từ source đã tải về

```bash
sudo bash install.sh
```

`install.sh` tự dùng binary trong thư mục `bin/`. Khi chạy trực tiếp từ GitHub, script tải đúng binary theo kiến trúc CPU.

## Hệ điều hành và kiến trúc

Trình quản lý gói hỗ trợ:

- `apt`: Ubuntu, Debian.
- `dnf` hoặc `yum`: CentOS, AlmaLinux, Rocky Linux, RHEL, Oracle Linux.
- `apk`: Alpine Linux.
- `zypper`: openSUSE.

Binary H2Speed được build tĩnh cho:

- x86_64/amd64.
- ARM64/aarch64.
- ARMv7/armhf.
- i386/i686.

Ookla Speedtest CLI được tải trực tiếp từ `install.speedtest.net`, không phụ thuộc kho Packagecloud và không bắt buộc Snap.

## Cấu hình

Cấu hình mặc định được cài tại:

```text
/etc/h2speed/servers.json
```

Ví dụ điểm tự chọn Viettel gần VPS:

```json
{
  "name": "Viettel Việt Nam",
  "auto_nearest": true,
  "country_code": "VN",
  "sponsors": ["Viettel"],
  "max_candidates": 8,
  "server_ids": [54811, 59917, 59919, 59916]
}
```

Các biến cài đặt tùy chọn:

```bash
H2_FORCE_SPEEDTEST=1 bash install.sh
H2_FORCE_BINARY=1 bash install.sh
H2_FORCE_CONFIG=1 bash install.sh
```

`H2_FORCE_CONFIG=1` sao lưu cấu hình hiện tại trước khi ghi đè.

## Build

```bash
go test ./...
go vet ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/h2speed-linux-amd64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o bin/h2speed-linux-arm64 .
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o bin/h2speed-linux-armv7 .
CGO_ENABLED=0 GOOS=linux GOARCH=386 go build -trimpath -ldflags="-s -w" -o bin/h2speed-linux-386 .
sha256sum bin/h2speed-linux-* servers.json > SHA256SUMS
```

## Lưu ý giấy phép

H2Speed gọi Ookla Speedtest CLI. Cần đọc và tuân thủ điều khoản sử dụng của Ookla, đặc biệt khi dùng cho mục đích thương mại hoặc phân phối cho bên thứ ba.


## Cache và giao diện 2.2

- Cache mặc định: `/etc/h2speed/cache.json`.
- Bỏ cache cho một lần chạy: `h2speed -no-cache`.
- Xem ID và jitter: `h2speed -debug`.
- Tắt màu ANSI: `h2speed -no-color`.
- Thời gian tổng được hiển thị dạng `3 phút 49 giây`.
