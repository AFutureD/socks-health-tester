#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
APP_PATH="$ROOT_DIR/build/ProxyPulse.app"
MACOS_DIR="$APP_PATH/Contents/MacOS"
RES_DIR="$APP_PATH/Contents/Resources"

echo "==> 清理旧包并构建 ProxyPulse (Go + MyGo Metal Native UI + mihomo)..."
rm -rf "$APP_PATH"
mkdir -p "$MACOS_DIR" "$RES_DIR"

(
  cd "$ROOT_DIR/core"
  go build -ldflags="-s -w" -o "$MACOS_DIR/ProxyPulse" ./cmd/proxypulse
)
chmod +x "$MACOS_DIR/ProxyPulse"

cat > "$APP_PATH/Contents/Info.plist" <<'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key>
  <string>ProxyPulse</string>
  <key>CFBundleDisplayName</key>
  <string>ProxyPulse · 代理线路健康体检仪</string>
  <key>CFBundleIdentifier</key>
  <string>dev.proxypulse.native</string>
  <key>CFBundleVersion</key>
  <string>2.0.0</string>
  <key>CFBundleShortVersionString</key>
  <string>2.0.0</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleExecutable</key>
  <string>ProxyPulse</string>
  <key>LSMinimumSystemVersion</key>
  <string>13.0</string>
  <key>NSHighResolutionCapable</key>
  <true/>
  <key>NSSupportsAutomaticGraphicsSwitching</key>
  <true/>
</dict>
</plist>
EOF

codesign --force --deep --sign - "$APP_PATH"

echo "==> 打包完成: $APP_PATH"
ls -lh "$MACOS_DIR/ProxyPulse"
