#!/usr/bin/env bash
# macOS 本机构建脚本：编译 Go 二进制、拉取 mihomo 内核、组装 ladder.app 并生成 .dmg / .tar.gz
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GO_DIR="$ROOT/go"
ARCH="${1:-$(uname -m)}"
if [ "$ARCH" = "x86_64" ]; then
  ARCH="amd64"
fi
VER="$(sed -n 's/.*Version *= *"\([^"]*\)".*/\1/p' "$GO_DIR/internal/version/version.go")"
OUT_DIR="$ROOT/dist/go"
STAGE="$OUT_DIR/darwin-$ARCH"
APP_DIR="$STAGE/ladder.app"
MACOS_DIR="$APP_DIR/Contents/MacOS"
RES_DIR="$APP_DIR/Contents/Resources"

echo "==> 构建 ladder v${VER} (darwin/${ARCH})"
mkdir -p "$MACOS_DIR" "$RES_DIR/ui" "$RES_DIR/bin/geodata"

(cd "$GO_DIR" && go test -count=1 ./...)
(cd "$GO_DIR" && CGO_ENABLED=1 GOOS=darwin GOARCH="$ARCH" go build -tags desktop,production -trimpath -ldflags "-s -w" -o "$MACOS_DIR/ladder" ./cmd/ladder)
chmod +x "$MACOS_DIR/ladder"

cp -R "$ROOT/ui/"* "$RES_DIR/ui/"
if [ -d "$ROOT/bin/geodata" ]; then
  cp -R "$ROOT/bin/geodata/"* "$RES_DIR/bin/geodata/"
fi

# 若本地已有 bin/mihomo 则直接打入，否则提示或用 DOWNLOAD_MIHOMO=1 自动下载
if [ -f "$ROOT/bin/mihomo" ]; then
  cp "$ROOT/bin/mihomo" "$RES_DIR/bin/mihomo"
  chmod +x "$RES_DIR/bin/mihomo"
elif [ "${DOWNLOAD_MIHOMO:-0}" = "1" ]; then
  MIHOMO_VER="${MIHOMO_VER:-v1.19.34}"
  URL="https://github.com/MetaCubeX/mihomo/releases/download/${MIHOMO_VER}/mihomo-darwin-${ARCH}-${MIHOMO_VER}.gz"
  echo "==> 下载 mihomo: $URL"
  curl -fL "$URL" -o "$RES_DIR/bin/mihomo.gz"
  gunzip -f "$RES_DIR/bin/mihomo.gz"
  chmod +x "$RES_DIR/bin/mihomo"
fi

# 生成 macOS AppIcon.icns（若本机有 sips + iconutil 且存在 assets/logo.png）
ICON_KEY=""
if [ -f "$ROOT/assets/logo.png" ] && command -v sips >/dev/null 2>&1 && command -v iconutil >/dev/null 2>&1; then
  ICONSET="$STAGE/AppIcon.iconset"
  mkdir -p "$ICONSET"
  for sz in 16 32 128 256 512; do
    sips -z "$sz" "$sz" "$ROOT/assets/logo.png" --out "$ICONSET/icon_${sz}x${sz}.png" >/dev/null
    sz2=$((sz * 2))
    sips -z "$sz2" "$sz2" "$ROOT/assets/logo.png" --out "$ICONSET/icon_${sz}x${sz}@2x.png" >/dev/null
  done
  iconutil -c icns "$ICONSET" -o "$RES_DIR/AppIcon.icns"
  rm -rf "$ICONSET"
  ICON_KEY="  <key>CFBundleIconFile</key>
  <string>AppIcon</string>"
fi

cat > "$APP_DIR/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>ladder</string>
  <key>CFBundleDisplayName</key>
  <string>ladder 代理控制台</string>
  <key>CFBundleIdentifier</key>
  <string>com.ladder-tool.ladder</string>
  <key>CFBundleVersion</key>
  <string>${VER}</string>
  <key>CFBundleShortVersionString</key>
  <string>${VER}</string>
  <key>CFBundleExecutable</key>
  <string>ladder</string>
${ICON_KEY}
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>LSMinimumSystemVersion</key>
  <string>12.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
EOF

TAR_PATH="$OUT_DIR/ladder-${VER}-darwin-${ARCH}.tar.gz"
tar -czf "$TAR_PATH" -C "$STAGE" ladder.app
echo "==> 已生成: $TAR_PATH"

if command -v hdiutil >/dev/null 2>&1; then
  DMG_PATH="$OUT_DIR/ladder-${VER}-darwin-${ARCH}.dmg"
  rm -f "$DMG_PATH"
  hdiutil create -volname "ladder ${VER}" -srcfolder "$APP_DIR" -ov -format UDZO "$DMG_PATH"
  echo "==> 已生成: $DMG_PATH"
fi
