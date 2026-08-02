# H2Speed 2.3.1

Công cụ Go đo tốc độ nhiều tuyến bằng Ookla Speedtest CLI. H2Speed tự chọn máy chủ phù hợp với vị trí VPS, kiểm tra TCP nhẹ trước, dùng cache cho các lần chạy sau và chỉ chạy download/upload tuần tự để tránh tranh băng thông.

## Cài đặt hoặc cập nhật

Hỗ trợ Ubuntu, Debian, CentOS, AlmaLinux, Rocky Linux, RHEL, Oracle Linux, Alpine và openSUSE:

```bash
bash <(curl -Ls https://raw.githubusercontent.com/DauDau432/H2Speed/main/install.sh)
```

Sau khi cài xong:

```bash
h2speed
```

Cập nhật về bản mới nhất:

```bash
h2speed --update
```

Bộ cài dùng chung cho máy mới và máy đã cài:

- Chỉ cài dependency còn thiếu.
- Giữ nguyên Ookla Speedtest CLI nếu đã có đúng bản.
- So sánh checksum và chỉ tải H2Speed khi cần cập nhật.
- Tự cập nhật cấu hình mặc định nếu người dùng chưa sửa.
- Giữ cấu hình tùy chỉnh; bản mới được lưu tại `/etc/h2speed/servers.json.new`.
- Cài đặt chạy âm thầm; chỉ in nhật ký chi tiết khi có lỗi.

## Cơ chế đo

1. Đọc máy chủ đã chọn từ `/etc/h2speed/cache.json`.
2. Kiểm tra TCP nhẹ tới máy cached; không chạy thêm Speedtest ở bước chọn máy.
3. Nếu cache lỗi, lấy danh sách máy chủ gần VPS bằng Ookla CLI và API Speedtest.
4. Với Viettel và FPT Việt Nam, ưu tiên máy gần vị trí VPS.
5. Với Singapore, Đài Loan, Hong Kong, Nhật Bản và Mỹ, tìm máy gần tọa độ khu vực cần đo.
6. Chỉ chấp nhận máy hoàn thành phép đo `Idle Latency`.
7. Chạy download/upload lần lượt từng điểm.
8. In bảng căn thẳng cột, phân cấp màu và rút gọn tên nhà cung cấp.

VPS Hà Nội thường chọn máy phía Bắc; VPS TP.HCM thường chọn máy phía Nam. Không cần tạo cấu hình riêng cho từng vùng.

## Giao diện

Thông tin chính được làm nổi bật:

- Ping: vàng.
- Download: xanh lá.
- Upload: xanh dương.
- Trạng thái thành công: xanh lá.
- Lỗi: đỏ.
- Tên máy chủ và thông tin phụ: màu tối.

Tên nhà cung cấp hiển thị dạng cây:

```text
Hong Kong
└─ CMHK Mobile
```

Lỗi Speedtest dạng JSON được chuyển thành thông báo ngắn trong chế độ thường. Dữ liệu gốc chỉ hiện khi bật `--debug`.

## Lệnh sử dụng

Chạy kiểm tra:

```bash
h2speed
```

Cập nhật:

```bash
h2speed --update
```

Xem phiên bản:

```bash
h2speed --version
```

Xem ID, jitter và lỗi kỹ thuật gốc:

```bash
h2speed --debug
```

Không dùng cache trong lần chạy hiện tại:

```bash
h2speed --no-cache
```

Không xóa màn hình khi bắt đầu:

```bash
h2speed --no-clear
```

Có thể đặt biến môi trường cho cả bộ cài và chương trình:

```bash
NO_CLEAR=1 h2speed
NO_CLEAR=1 bash <(curl -Ls https://raw.githubusercontent.com/DauDau432/H2Speed/main/install.sh)
```

Tắt màu ANSI:

```bash
h2speed --no-color
```

Xuất CSV:

```bash
h2speed --csv > result.csv
```

Xem danh sách điểm đo:

```bash
h2speed --list
```

Chỉ định cấu hình khác:

```bash
h2speed --config /duong-dan/servers.json
```

Điều chỉnh timeout:

```bash
h2speed \
  --probe-timeout 4s \
  --discovery-timeout 12s \
  --timeout 2m \
  --pause 1s
```

## Giới hạn yêu cầu của Ookla

Bước chọn máy chủ dùng kết nối TCP nhẹ, không gọi một bài Speedtest phụ cho từng ứng viên. Nếu Ookla vẫn trả `Limit reached` hoặc `Too many requests`, H2Speed dừng các bài còn lại để tránh gửi thêm yêu cầu và hiển thị thông báo chờ rồi chạy lại.

## Cấu hình

Cấu hình mặc định:

```text
/etc/h2speed/servers.json
```

Cache máy chủ:

```text
/etc/h2speed/cache.json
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

## Hệ điều hành và kiến trúc

Trình quản lý gói:

- `apt`: Ubuntu, Debian.
- `dnf` hoặc `yum`: CentOS, AlmaLinux, Rocky Linux, RHEL, Oracle Linux.
- `apk`: Alpine Linux.
- `zypper`: openSUSE.

Binary tĩnh:

- x86_64/amd64.
- ARM64/aarch64.
- ARMv7/armhf.
- i386/i686.

Ookla Speedtest CLI được tải trực tiếp từ `install.speedtest.net`, không phụ thuộc Packagecloud và không bắt buộc Snap.

## Biến cài đặt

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
