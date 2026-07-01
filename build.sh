#!/usr/bin/env bash
# 编译 claude-code-guard 的多平台二进制产物。

set -euo pipefail

APP_NAME="claude-code-guard"
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BIN_DIR="${ROOT_DIR}/bin"
LDFLAGS="-s -w"

TARGETS=(
  "darwin/amd64"
  "darwin/arm64"
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
  "windows/arm64"
)

log_info() {
  printf '[build] %s\n' "$1"
}

require_go() {
  if ! command -v go >/dev/null 2>&1; then
    printf '[build] 错误：未找到 go，请先安装 Go 工具链\n' >&2
    exit 1
  fi
}

output_name() {
  local os="$1"
  local arch="$2"
  local name="${APP_NAME}-${os}-${arch}"

  if [[ "$os" == "windows" ]]; then
    name="${name}.exe"
  fi

  printf '%s' "$name"
}

build_target() {
  local target="$1"
  local os="${target%%/*}"
  local arch="${target##*/}"
  local output="${BIN_DIR}/$(output_name "$os" "$arch")"

  log_info "编译 ${os}/${arch} -> ${output}"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 \
    go build -trimpath -ldflags="${LDFLAGS}" -o "$output" .
}

write_checksums() {
  local checksum_file="${BIN_DIR}/SHA256SUMS"

  log_info "生成 SHA256 清单 -> ${checksum_file}"
  (
    cd "$BIN_DIR"
    if command -v shasum >/dev/null 2>&1; then
      shasum -a 256 "${APP_NAME}"-* > SHA256SUMS
    elif command -v sha256sum >/dev/null 2>&1; then
      sha256sum "${APP_NAME}"-* > SHA256SUMS
    else
      printf '[build] 警告：未找到 shasum 或 sha256sum，跳过 SHA256 清单\n' >&2
      return 0
    fi
  )
}

main() {
  require_go

  log_info "项目目录：${ROOT_DIR}"
  log_info "Go 版本：$(go version)"

  rm -rf "$BIN_DIR"
  mkdir -p "$BIN_DIR"

  log_info "运行测试"
  go test ./...

  for target in "${TARGETS[@]}"; do
    build_target "$target"
  done

  write_checksums
  log_info "完成，产物位于：${BIN_DIR}"
}

main "$@"
