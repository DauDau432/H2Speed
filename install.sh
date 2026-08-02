#!/usr/bin/env bash
set -Eeuo pipefail

# H2Speed installer/updater
# Chạy từ GitHub:
#   bash <(curl -Ls https://raw.githubusercontent.com/DauDau432/H2Speed/main/install.sh)

REPO="${H2_REPO:-DauDau432/H2Speed}"
BRANCH="${H2_BRANCH:-main}"
RAW_BASE="${H2_RAW_BASE:-https://raw.githubusercontent.com/${REPO}/${BRANCH}}"
SPEEDTEST_VERSION="${SPEEDTEST_VERSION:-1.2.0}"
INSTALL_DIR="${H2_INSTALL_DIR:-/usr/local/bin}"
CONFIG_DIR="${H2_CONFIG_DIR:-/etc/h2speed}"
FORCE_SPEEDTEST="${H2_FORCE_SPEEDTEST:-0}"
FORCE_BINARY="${H2_FORCE_BINARY:-0}"
FORCE_CONFIG="${H2_FORCE_CONFIG:-0}"

SCRIPT_SOURCE="${BASH_SOURCE[0]:-}"
SCRIPT_DIR=""
if [[ -n "$SCRIPT_SOURCE" && -f "$SCRIPT_SOURCE" ]]; then
  SCRIPT_DIR="$(cd -- "$(dirname -- "$SCRIPT_SOURCE")" && pwd)"
fi
LOCAL_SOURCE="${H2_LOCAL_SOURCE:-$SCRIPT_DIR}"

TMP_DIR="$(mktemp -d)"
LOG_FILE="$TMP_DIR/install.log"
INSTALL_MESSAGE_SHOWN=0

cleanup() {
  rm -rf "$TMP_DIR"
}

show_error() {
  local code=$?
  trap - ERR
  printf '\nCài đặt thất bại. Chi tiết cuối:\n' >&2
  if [[ -s "$LOG_FILE" ]]; then
    tail -n 40 "$LOG_FILE" >&2
  else
    printf 'Không có nhật ký bổ sung.\n' >&2
  fi
  exit "$code"
}

trap cleanup EXIT
trap show_error ERR

fail() {
  printf '%s\n' "$*" >>"$LOG_FILE"
  return 1
}

run_quiet() {
  "$@" >>"$LOG_FILE" 2>&1
}

clear_screen() {
  if [[ -t 1 && -z "${NO_CLEAR:-}" && "${TERM:-dumb}" != "dumb" ]]; then
    printf '\033[2J\033[H'
  fi
}

show_installing() {
  if [[ "$INSTALL_MESSAGE_SHOWN" -eq 0 ]]; then
    printf 'Đang cài đặt hoặc cập nhật H2Speed...\n'
    INSTALL_MESSAGE_SHOWN=1
  fi
}

[[ ${EUID:-$(id -u)} -eq 0 ]] || fail "Hãy chạy bằng root hoặc sudo."
umask 022
clear_screen
show_installing

have_ca_certificates() {
  [[ -s /etc/ssl/certs/ca-certificates.crt ]] ||
  [[ -s /etc/pki/tls/certs/ca-bundle.crt ]] ||
  [[ -s /etc/ssl/cert.pem ]]
}

have_hash_tool() {
  command -v sha256sum >/dev/null 2>&1 ||
  command -v shasum >/dev/null 2>&1 ||
  command -v openssl >/dev/null 2>&1
}

install_dependencies() {
  local packages=()

  if ! command -v curl >/dev/null 2>&1 && ! command -v wget >/dev/null 2>&1; then
    packages+=(curl)
  fi
  command -v tar >/dev/null 2>&1 || packages+=(tar)
  command -v gzip >/dev/null 2>&1 || packages+=(gzip)
  have_ca_certificates || packages+=(ca-certificates)
  have_hash_tool || packages+=(coreutils)

  if (( ${#packages[@]} == 0 )); then
    DEP_STATUS="đã đầy đủ"
    return 0
  fi

  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    run_quiet apt-get update -qq
    run_quiet apt-get install -y -qq "${packages[@]}"
  elif command -v dnf >/dev/null 2>&1; then
    run_quiet dnf -q -y install "${packages[@]}"
  elif command -v yum >/dev/null 2>&1; then
    run_quiet yum -q -y install "${packages[@]}"
  elif command -v apk >/dev/null 2>&1; then
    run_quiet apk add --no-cache --quiet "${packages[@]}"
  elif command -v zypper >/dev/null 2>&1; then
    run_quiet zypper --non-interactive --quiet install "${packages[@]}"
  else
    fail "Không tìm thấy apt, dnf, yum, apk hoặc zypper để cài: ${packages[*]}"
  fi

  command -v update-ca-certificates >/dev/null 2>&1 && run_quiet update-ca-certificates || true
  command -v update-ca-trust >/dev/null 2>&1 && run_quiet update-ca-trust || true
  DEP_STATUS="đã cài phần còn thiếu"
}

download_file() {
  local url="$1"
  local output="$2"

  if command -v curl >/dev/null 2>&1; then
    curl -fsSL \
      --retry 3 \
      --retry-delay 2 \
      --connect-timeout 15 \
      --max-time 240 \
      -A 'Mozilla/5.0 (X11; Linux x86_64)' \
      "$url" -o "$output" >>"$LOG_FILE" 2>&1
  else
    wget -q --timeout=30 --tries=3 -O "$output" "$url" >>"$LOG_FILE" 2>&1
  fi

  [[ -s "$output" ]] || fail "Tải file thất bại hoặc file rỗng: $url"
}

fetch_repo_file() {
  local relative="$1"
  local output="$2"
  local local_file="${LOCAL_SOURCE%/}/$relative"

  if [[ -n "$LOCAL_SOURCE" && -f "$local_file" ]]; then
    cp -f "$local_file" "$output"
  else
    download_file "${RAW_BASE}/${relative}" "$output"
  fi
}

hash_file() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print tolower($1)}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print tolower($1)}'
  else
    openssl dgst -sha256 "$file" | awk '{print tolower($NF)}'
  fi
}

map_architecture() {
  local machine
  machine="$(uname -m)"

  case "$machine" in
    x86_64|amd64)
      H2_ARCH="amd64"
      OOKLA_ARCH="x86_64"
      ;;
    aarch64|arm64)
      H2_ARCH="arm64"
      OOKLA_ARCH="aarch64"
      ;;
    armv7l|armv7|armhf)
      H2_ARCH="armv7"
      OOKLA_ARCH="armhf"
      ;;
    i386|i486|i586|i686|x86)
      H2_ARCH="386"
      OOKLA_ARCH="i386"
      ;;
    *)
      fail "Kiến trúc CPU chưa hỗ trợ: $machine"
      ;;
  esac
}

is_ookla_cli() {
  local path="$1"
  [[ -x "$path" ]] || return 1
  "$path" --version 2>&1 | grep -qi 'Speedtest by Ookla'
}

find_existing_speedtest() {
  local candidate=""
  candidate="$(command -v speedtest 2>/dev/null || true)"

  for candidate in \
    "$candidate" \
    "$INSTALL_DIR/speedtest" \
    /usr/local/bin/speedtest \
    /usr/bin/speedtest \
    /snap/bin/speedtest; do
    [[ -n "$candidate" ]] || continue
    if is_ookla_cli "$candidate"; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done

  return 1
}

install_speedtest() {
  local existing=""
  local archive="$TMP_DIR/ookla-speedtest.tgz"
  local extract_dir="$TMP_DIR/ookla"
  local url="https://install.speedtest.net/app/cli/ookla-speedtest-${SPEEDTEST_VERSION}-linux-${OOKLA_ARCH}.tgz"

  install -d -m 0755 "$INSTALL_DIR"

  if [[ "$FORCE_SPEEDTEST" != "1" ]]; then
    existing="$(find_existing_speedtest || true)"
  fi

  if [[ -n "$existing" ]]; then
    if [[ "$existing" != "$INSTALL_DIR/speedtest" ]]; then
      ln -sfn "$existing" "$INSTALL_DIR/speedtest"
    fi
    SPEEDTEST_STATUS="đã có, bỏ qua"
    return 0
  fi

  mkdir -p "$extract_dir"
  download_file "$url" "$archive"
  run_quiet tar -xzf "$archive" -C "$extract_dir"
  [[ -f "$extract_dir/speedtest" ]] || fail "Gói Ookla không chứa binary speedtest."

  install -m 0755 "$extract_dir/speedtest" "$INSTALL_DIR/speedtest"
  is_ookla_cli "$INSTALL_DIR/speedtest" || fail "Binary Ookla Speedtest CLI vừa cài không chạy được."
  SPEEDTEST_STATUS="đã cài mới"
}

read_expected_hash() {
  local relative="$1"
  awk -v file="$relative" '$2 == file || $2 == "*" file {print tolower($1); exit}' "$SUM_FILE"
}

install_h2speed() {
  local relative="bin/h2speed-linux-${H2_ARCH}"
  local expected=""
  local current=""
  local downloaded="$TMP_DIR/h2speed"
  local target="$INSTALL_DIR/h2speed"

  expected="$(read_expected_hash "$relative")"
  [[ "$expected" =~ ^[0-9a-f]{64}$ ]] || fail "Không tìm thấy checksum hợp lệ cho $relative."

  if [[ -f "$target" && "$FORCE_BINARY" != "1" ]]; then
    current="$(hash_file "$target")"
    if [[ "$current" == "$expected" ]]; then
      chmod 0755 "$target"
      H2_STATUS="đã là bản mới nhất"
      return 0
    fi
  fi

  fetch_repo_file "$relative" "$downloaded"
  [[ "$(hash_file "$downloaded")" == "$expected" ]] || fail "Checksum H2Speed không khớp."
  install -m 0755 "$downloaded" "$target"

  if [[ -n "$current" ]]; then
    H2_STATUS="đã cập nhật"
  else
    H2_STATUS="đã cài mới"
  fi
}

install_config() {
  local source="$TMP_DIR/servers.json"
  local target="$CONFIG_DIR/servers.json"
  local incoming="$CONFIG_DIR/servers.json.new"
  local state="$CONFIG_DIR/.servers.sha256"
  local new_hash=""
  local current_hash=""
  local managed_hash=""

  fetch_repo_file "servers.json" "$source"
  new_hash="$(hash_file "$source")"
  install -d -m 0755 "$CONFIG_DIR"

  if [[ ! -f "$target" ]]; then
    install -m 0644 "$source" "$target"
    printf '%s\n' "$new_hash" >"$state"
    rm -f "$incoming"
    CONFIG_STATUS="đã cài mới"
    return 0
  fi

  current_hash="$(hash_file "$target")"
  if [[ -s "$state" ]]; then
    managed_hash="$(tr -d '[:space:]' <"$state" | tr '[:upper:]' '[:lower:]')"
  fi

  if [[ "$FORCE_CONFIG" == "1" ]]; then
    cp -a "$target" "$target.bak.$(date +%Y%m%d-%H%M%S)"
    install -m 0644 "$source" "$target"
    printf '%s\n' "$new_hash" >"$state"
    rm -f "$incoming"
    CONFIG_STATUS="đã ghi đè, có bản sao lưu"
  elif [[ "$current_hash" == "$new_hash" ]]; then
    printf '%s\n' "$new_hash" >"$state"
    rm -f "$incoming"
    CONFIG_STATUS="đã là bản mới nhất"
  elif [[ -n "$managed_hash" && "$current_hash" == "$managed_hash" ]]; then
    install -m 0644 "$source" "$target"
    printf '%s\n' "$new_hash" >"$state"
    rm -f "$incoming"
    CONFIG_STATUS="đã cập nhật"
  else
    install -m 0644 "$source" "$incoming"
    CONFIG_STATUS="giữ cấu hình riêng; bản mới ở servers.json.new"
  fi
}

verify_installation() {
  is_ookla_cli "$INSTALL_DIR/speedtest" || fail "Không xác minh được Ookla Speedtest CLI."
  [[ -x "$INSTALL_DIR/h2speed" ]] || fail "Không tìm thấy H2Speed sau cài đặt."
  "$INSTALL_DIR/h2speed" --version >>"$LOG_FILE" 2>&1
}

install_dependencies
map_architecture

SUM_FILE="$TMP_DIR/SHA256SUMS"
fetch_repo_file "SHA256SUMS" "$SUM_FILE"

install_speedtest
install_h2speed
install_config
verify_installation

INSTALLED_VERSION="$($INSTALL_DIR/h2speed --version 2>/dev/null | awk 'NR==1 {print $2}')"
[[ -n "$INSTALLED_VERSION" ]] || INSTALLED_VERSION="2.3.2"

# Chỉ bật màu khi stdout là terminal và người dùng không đặt NO_COLOR.
if [[ -t 1 && -z "${NO_COLOR:-}" && "${TERM:-dumb}" != "dumb" ]]; then
  C_RESET=$'\033[0m'
  C_BOLD=$'\033[1m'
  C_DIM=$'\033[2m'
  C_GREEN=$'\033[1;32m'
  C_YELLOW=$'\033[1;33m'
  C_CYAN=$'\033[1;36m'
  C_WHITE=$'\033[1;37m'
else
  C_RESET=''
  C_BOLD=''
  C_DIM=''
  C_GREEN=''
  C_YELLOW=''
  C_CYAN=''
  C_WHITE=''
fi

status_color() {
  local status="$1"
  case "$status" in
    *"cập nhật"*|*"cài mới"*|*"ghi đè"*) printf '%s' "$C_YELLOW" ;;
    *"giữ cấu hình riêng"*)                   printf '%s' "$C_YELLOW" ;;
    *)                                        printf '%s' "$C_GREEN" ;;
  esac
}

print_status() {
  local label="$1"
  local status="$2"
  local padded_label=""
  local color
  color="$(status_color "$status")"

  case "$label" in
    'Phụ thuộc hệ thống') padded_label='Phụ thuộc hệ thống' ;;
    'Speedtest CLI')      padded_label='Speedtest CLI     ' ;;
    'H2Speed')            padded_label='H2Speed           ' ;;
    'Cấu hình')           padded_label='Cấu hình          ' ;;
    *)                    padded_label="$label" ;;
  esac

  printf '%s✔%s  %s%s%s : %s%s%s\n' \
    "$C_GREEN" "$C_RESET" \
    "$C_DIM" "$padded_label" "$C_RESET" \
    "$color" "$status" "$C_RESET"
}

printf '\n%s==========================================%s\n' "$C_DIM" "$C_RESET"
printf '              %s%sH2Speed %s%s\n' "$C_CYAN" "$C_BOLD" "$INSTALLED_VERSION" "$C_RESET"
printf '%s==========================================%s\n\n' "$C_DIM" "$C_RESET"

print_status 'Phụ thuộc hệ thống' "$DEP_STATUS"
print_status 'Speedtest CLI'       "$SPEEDTEST_STATUS"
print_status 'H2Speed'             "$H2_STATUS"
print_status 'Cấu hình'            "$CONFIG_STATUS"

printf '\n%sChạy kiểm tra:%s\n\n' "$C_DIM" "$C_RESET"
printf '    %s%sh2speed%s\n\n' "$C_WHITE" "$C_BOLD" "$C_RESET"
printf '%sCập nhật:%s\n\n' "$C_DIM" "$C_RESET"
printf '    %s%sh2speed --update%s\n\n' "$C_WHITE" "$C_BOLD" "$C_RESET"
printf '%s==========================================%s\n' "$C_DIM" "$C_RESET"
