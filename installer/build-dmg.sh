#!/usr/bin/env bash
# 打 macOS .app bundle 与 .dmg（用系统自带 hdiutil，不依赖 wails packaging）。
# 用法：build-dmg.sh <version> <arch> <source-binary>
#   version 形如 v0.6.0；arch 为 amd64|arm64。
# 产物：dist/todo-mcp-<version>-darwin-<arch>.dmg（内含 todo-mcp.app 与「应用程序」软链）。
# 未签名：首次打开需右键「打开」，或系统设置 → 隐私与安全性 → 仍要打开。
set -euo pipefail

VERSION="${1:?version required (e.g. v0.6.0)}"
ARCH="${2:?arch required (amd64|arm64)}"
SOURCE="${3:?source binary required}"

APP="todo-mcp.app"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

# ---- .app bundle 结构 ----
mkdir -p "$STAGE/$APP/Contents/MacOS" "$STAGE/$APP/Contents/Resources"
install -m 0755 "$SOURCE" "$STAGE/$APP/Contents/MacOS/todo-mcp"

# Info.plist：NSHighResolutionCapable 让 Retina 屏不糊；LSUIElement 保留（托盘常驻靠 app 自身）。
cat > "$STAGE/$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>CFBundleName</key>
    <string>todo-mcp</string>
    <key>CFBundleDisplayName</key>
    <string>待办</string>
    <key>CFBundleExecutable</key>
    <string>todo-mcp</string>
    <key>CFBundleIdentifier</key>
    <string>com.todomcp.app</string>
    <key>CFBundleVersion</key>
    <string>${VERSION#v}</string>
    <key>CFBundleShortVersionString</key>
    <string>${VERSION#v}</string>
    <key>CFBundlePackageType</key>
    <string>APPL</string>
    <key>CFBundleMinimumSystemVersion</key>
    <string>12.0</string>
    <key>NSHighResolutionCapable</key>
    <true/>
    <key>LSMinimumSystemVersion</key>
    <string>12.0</string>
</dict>
</plist>
EOF

# 图标：项目内嵌的是 PNG；失败不阻断（图标缺失只是没图，不影响安装）。
if [ -f assets/icon.png ]; then
  mkdir -p "$STAGE/iconset.iconset"
  for size in 16 32 128 256 512; do
    sips -z "$size" "$size" assets/icon.png --out "$STAGE/iconset.iconset/icon_${size}x${size}.png" >/dev/null 2>&1 || true
    sips -z $((size*2)) $((size*2)) assets/icon.png --out "$STAGE/iconset.iconset/icon_${size}x${size}@2x.png" >/dev/null 2>&1 || true
  done
  if iconutil -c icns "$STAGE/iconset.iconset" -o "$STAGE/$APP/Contents/Resources/icon.icns" >/dev/null 2>&1; then
    /usr/libexec/PlistBuddy -c "Add :CFBundleIconFile string icon" "$STAGE/$APP/Contents/Info.plist" 2>/dev/null || true
  fi
fi

# 「应用程序」软链：拖拽安装的常规做法。
ln -s /Applications "$STAGE/Applications"

# ---- .dmg ----
mkdir -p dist
OUT="dist/todo-mcp-${VERSION}-darwin-${ARCH}.dmg"
rm -f "$OUT"
hdiutil create -volname "todo-mcp ${VERSION}" -srcfolder "$STAGE" -ov -format UDZO "$OUT" >/dev/null
echo "built: $OUT"
