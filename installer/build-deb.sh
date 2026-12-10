#!/usr/bin/env bash
# 打 Linux .deb 安装包（dpkg-deb，不依赖 wails packaging）。
# 用法：build-deb.sh <version> <arch> <source-binary>
#   version 形如 v0.6.0；arch 为 amd64|arm64（映射成 deb 的 x86_64|aarch64）。
# 产物：dist/todo-mcp_<version>_<arch>.deb（deb 惯例用下划线命名）。
set -euo pipefail

VERSION="${1:?version required (e.g. v0.6.0)}"
ARCH="${2:?arch required (amd64|arm64)}"
SOURCE="${3:?source binary required}"

VER_NO_V="${VERSION#v}"
case "$ARCH" in
  amd64) DEB_ARCH="amd64" ;;
  arm64) DEB_ARCH="arm64" ;;
  *) echo "unsupported arch: $ARCH" >&2; exit 1 ;;
esac

ROOT="$(mktemp -d)"
trap 'rm -rf "$ROOT"' EXIT

# 目录结构：/usr/bin 放可执行文件，/usr/share/doc 放文档。
mkdir -p "$ROOT/DEBIAN" "$ROOT/usr/bin" "$ROOT/usr/share/doc/todo-mcp"
install -m 0755 "$SOURCE" "$ROOT/usr/bin/todo-mcp"
install -m 0644 README.md "$ROOT/usr/share/doc/todo-mcp/README.md"
install -m 0644 docs/mcp.md "$ROOT/usr/share/doc/todo-mcp/mcp.md"

# WebKitGTK 是运行时依赖（wails v3 Linux 后端），GTK4 同理。
# 用 Recommends 而非 Depends：各发行版包名不同（Ubuntu 24.04 为 libwebkitgtk-6.0-4，
# 其它版本可能不同），硬编码 Depends 写错会让 apt install 直接失败；
# Recommends 不阻断安装，装完缺库时启动会报错，用户按提示补装即可。
cat > "$ROOT/DEBIAN/control" <<EOF
Package: todo-mcp
Version: ${VER_NO_V}
Section: utils
Priority: optional
Architecture: ${DEB_ARCH}
Maintainer: linCoder96 <noreply@github.com>
Recommends: libgtk-4-1, libwebkitgtk-6.0-4
Description: 待办 todo-mcp——单 exe 双模式桌面待办应用
 GUI 给人用，MCP 给 AI 用，两边读写同一份 SQLite 数据。
 无参数启动 GUI；加 --mcp 以 stdio 运行 MCP 服务器。
 运行时需要系统 WebKitGTK（GTK4 + WebKitGTK 6.0）——
 缺失时启动报错，按发行版包名补装即可。
EOF

# 安装后提示（可选，不阻断安装）。
cat > "$ROOT/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
echo "todo-mcp 已安装。启动 GUI：todo-mcp；MCP 模式：todo-mcp --mcp"
EOF
chmod 0755 "$ROOT/DEBIAN/postinst"

mkdir -p dist
OUT="dist/todo-mcp_${VER_NO_V}_${DEB_ARCH}.deb"
dpkg-deb --build --root-owner-group "$ROOT" "$OUT"
echo "built: $OUT"
