#!/usr/bin/env bash
#
# build.sh — 多平台构建脚本
#
# 产物目标:
#   - Windows x86      (windows/386)
#   - Linux x86_64     (linux/amd64)
#   - Linux arm64      (linux/arm64)
#   - macOS arm64      (darwin/arm64)
#   - macOS x86_64     (darwin/amd64)
#   - macOS Universal  (lipo 合并 arm64 + amd64)
#
# 用法:
#   ./build.sh <version> [app_name]
#
# 环境变量 (可选):
#   PKG         main 包路径, 默认 "." (项目根). 例: PKG=./cmd/music
#   CGO_ENABLED 默认 0 (纯 Go 静态编译)
#
# 示例:
#   ./build.sh v1.0.0
#   ./build.sh v1.0.0 music
#   PKG=./cmd/music ./build.sh v1.0.0 music
#
set -euo pipefail

# ---------- 定位项目根目录: 从脚本目录向上找 go.mod ----------
find_project_root() {
    local dir
    dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
    while [ "$dir" != "/" ] && [ ! -f "$dir/go.mod" ]; do
        dir="$(dirname "$dir")"
    done
    if [ ! -f "$dir/go.mod" ]; then
        echo "错误: 找不到 go.mod, 无法确定项目根目录" >&2
        exit 1
    fi
    printf '%s' "$dir"
}

ROOT="$(find_project_root)"
cd "$ROOT"

# ---------- 参数 ----------
VERSION="${1:-}"
if [ -z "$VERSION" ]; then
    echo "错误: 缺少版本号参数" >&2
    echo "用法: $0 <version> [app_name]" >&2
    exit 1
fi

APP="${2:-MMusicTUI}"
PKG="${PKG:-.}"
CGO_ENABLED="${CGO_ENABLED:-0}"

# 版本注入路径: 默认 main.version, 可用 VERSION_VAR 覆盖
VERSION_VAR="${VERSION_VAR:-main.version}"
LDFLAGS_BASE="-s -w -X ${VERSION_VAR}=${VERSION}"

OUT_DIR="${ROOT}/dist/${VERSION}"

echo "=============================================="
echo " 项目根目录 : ${ROOT}"
echo " 应用名     : ${APP}"
echo " 版本       : ${VERSION}"
echo " main 包    : ${PKG}"
echo " CGO_ENABLED: ${CGO_ENABLED}"
echo " 输出目录   : ${OUT_DIR}"
echo "=============================================="

rm -rf "${OUT_DIR}"
mkdir -p "${OUT_DIR}"

# ---------- 构建函数 ----------
# build <goos> <goarch> <输出文件名> [额外env...]
build() {
    local goos="$1"; shift
    local goarch="$1"; shift
    local out="$1"; shift
    echo ">> 构建 ${goos}/${goarch} -> ${out}"
    env \
        CGO_ENABLED="${CGO_ENABLED}" \
        GOOS="${goos}" \
        GOARCH="${goarch}" \
        "$@" \
        go build -trimpath -ldflags="${LDFLAGS_BASE}" -o "${OUT_DIR}/${out}" "${PKG}"
}

# ---------- 各平台 ----------
# Windows x86 (32位)
build windows 386  "${APP}-windows-x86.exe" GO386=sse2

# Linux x86_64 (amd64, v1 基线兼容老 CPU)
build linux   amd64 "${APP}-linux-x86_64"   GOAMD64=v1

# Linux arm64
build linux   arm64 "${APP}-linux-arm64"

# macOS arm64 (Apple Silicon)
build darwin  arm64 "${APP}-darwin-arm64"

# macOS x86_64 (Intel)
build darwin  amd64 "${APP}-darwin-x86_64"

# ---------- macOS 产物去除 quarantine 属性 ----------
env xattr -d com.apple.quarantine ${OUT_DIR}/${APP}-darwin-* 2>/dev/null || true

# ---------- macOS Universal 合并 ----------
UNIVERSAL="${APP}-darwin-universal"
if command -v lipo >/dev/null 2>&1; then
    echo ">> 合并 macOS Universal -> ${UNIVERSAL}"
    lipo -create \
        "${OUT_DIR}/${APP}-darwin-arm64" \
        "${OUT_DIR}/${APP}-darwin-x86_64" \
        -output "${OUT_DIR}/${UNIVERSAL}"
    echo "   Universal 信息:"
    lipo -info "${OUT_DIR}/${UNIVERSAL}" | sed 's/^/     /'
else
    echo "!! 未找到 lipo (非 macOS 环境), 跳过 Universal 合并"
    echo "   两个单架构 darwin 产物已保留, 可拷贝到 macOS 后执行:"
    echo "   lipo -create ${APP}-darwin-arm64 ${APP}-darwin-x86_64 -output ${UNIVERSAL}"
fi

# ---------- 汇总 ----------
echo "=============================================="
echo " 构建完成, 产物:"
echo "=============================================="
( cd "${OUT_DIR}" && ls -lh ) 
echo "----------------------------------------------"
echo " 输出目录: ${OUT_DIR}"
