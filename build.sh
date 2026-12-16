#!/usr/bin/env bash
#
# build.sh — 多平台构建脚本
#
# 产物目标（单文件分发，一个可执行文件覆盖全部用法）:
#   - Windows x86      (windows/386)
#   - Linux x86_64     (linux/amd64)
#   - Linux arm64      (linux/arm64)
#   - macOS arm64      (darwin/arm64)
#   - macOS x86_64     (darwin/amd64)
#   - macOS Universal  (lipo 合并 arm64 + amd64)
#
# 主程序自带子命令，不需要额外的可执行文件:
#   music-tui              启动播放器界面
#   music-tui ctl ...      命令行控制运行中的播放器
#   music-tui mcp          以 stdio 方式运行 MCP server
#
# 播放器进程内还内置了 MCP HTTP 端点（默认 http://127.0.0.1:7777/mcp），
# AI 客户端填这个 URL 就能直接控制。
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
# 可用 PKG=... 覆盖主包路径。
build() {
    local goos="$1"; shift
    local goarch="$1"; shift
    local out="$1"; shift

    local pkg="${PKG}"
    local extra=()
    local arg
    for arg in "$@"; do
        case "${arg}" in
            PKG=*) pkg="${arg#PKG=}" ;;
            *) extra+=("${arg}") ;;
        esac
    done

    echo ">> 构建 ${goos}/${goarch} -> ${out}  (pkg=${pkg})"
    # macOS 自带 bash 3.2 在 set -u 下展开空数组会报错，用 ${arr[@]+...} 兜住。
    env \
        CGO_ENABLED="${CGO_ENABLED}" \
        GOOS="${goos}" \
        GOARCH="${goarch}" \
        ${extra[@]+"${extra[@]}"} \
        go build -trimpath -ldflags="${LDFLAGS_BASE}" -o "${OUT_DIR}/${out}" "${pkg}"
}

# ---------- 各平台 ----------
# build_all <goos> <goarch> <后缀> [额外env...]
# 每个平台只产出一个可执行文件：它同时是播放器、CLI 和 MCP server。
build_all() {
    local goos="$1"; shift
    local goarch="$1"; shift
    local suffix="$1"; shift

    build "${goos}" "${goarch}" "${APP}-${suffix}" "$@" PKG="."
}

# Windows x86 (32位)
build_all windows 386  "windows-x86.exe" GO386=sse2

# Linux x86_64 (amd64, v1 基线兼容老 CPU)
build_all linux   amd64 "linux-x86_64"   GOAMD64=v1

# Linux arm64
build_all linux   arm64 "linux-arm64"

# macOS arm64 (Apple Silicon)
build_all darwin  arm64 "darwin-arm64"

# macOS x86_64 (Intel)
build_all darwin  amd64 "darwin-x86_64"

# ---------- macOS 产物去除 quarantine 属性 ----------
env xattr -d com.apple.quarantine ${OUT_DIR}/${APP}-darwin-* 2>/dev/null || true

# ---------- macOS Universal 合并 ----------
merge_universal() {
    local universal="${APP}-darwin-universal"
    if command -v lipo >/dev/null 2>&1; then
        echo ">> 合并 macOS Universal -> ${universal}"
        lipo -create \
            "${OUT_DIR}/${APP}-darwin-arm64" \
            "${OUT_DIR}/${APP}-darwin-x86_64" \
            -output "${OUT_DIR}/${universal}"
        echo "   Universal 信息:"
        lipo -info "${OUT_DIR}/${universal}" | sed 's/^/     /'
    else
        echo "!! 未找到 lipo (非 macOS 环境), 跳过 ${universal} 合并"
        echo "   两个单架构 darwin 产物已保留, 可拷贝到 macOS 后执行:"
        echo "   lipo -create ${APP}-darwin-arm64 ${APP}-darwin-x86_64 -output ${universal}"
    fi
}
merge_universal

# ---------- 打包 AI 接入套件 ----------
# 一个 zip 里放齐：SKILL.md（AI 技能描述）、MCP 客户端配置示例与接入说明。
# 套件本身不含可执行文件——用哪个平台的二进制由用户自己选，
# AI 侧通过 MCP HTTP 端点或 `music-tui ctl` 子命令接入。
package_agent_kit() {
    local kit="${OUT_DIR}/${APP}-agent-kit.zip"
    local stage
    stage="$(mktemp -d)"

    mkdir -p "${stage}/music-tui-skill"
    cp "${ROOT}/skills/music-tui/SKILL.md" "${stage}/music-tui-skill/SKILL.md"
    if [ -f "${ROOT}/skills/music-tui/mcp-client.example.json" ]; then
        cp "${ROOT}/skills/music-tui/mcp-client.example.json" "${stage}/music-tui-skill/"
    fi
    if [ -f "${ROOT}/skills/music-tui/README-agent.md" ]; then
        cp "${ROOT}/skills/music-tui/README-agent.md" "${stage}/music-tui-skill/README.md"
    fi

    ( cd "${stage}" && zip -qr "${kit}" . )
    rm -rf "${stage}"
    echo ">> 打包 AI 接入套件 -> ${kit}"
}
package_agent_kit

# ---------- 校验和 ----------
# 先删掉旧的清单再算，避免把上一次的 SHA256SUMS.txt 一起算进去。
# 输出用纯文件名（不带 ./ 前缀），方便 sha256sum -c 直接校验。
rm -f "${OUT_DIR}/SHA256SUMS.txt"
(
    cd "${OUT_DIR}" || exit 1
    for f in *; do
        [ -f "$f" ] || continue
        [ "$f" = "SHA256SUMS.txt" ] && continue
        if command -v shasum >/dev/null 2>&1; then
            shasum -a 256 "$f"
        else
            sha256sum "$f"
        fi
    done > SHA256SUMS.txt
)

# ---------- 汇总 ----------
echo "=============================================="
echo " 构建完成, 产物:"
echo "=============================================="
( cd "${OUT_DIR}" && ls -lh )
echo "----------------------------------------------"
echo " 输出目录: ${OUT_DIR}"
