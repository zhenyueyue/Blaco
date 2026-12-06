#!/usr/bin/env sh
# One-line VPS / Linux installer for Blaco single binary + optional systemd service.
# Usage: curl -fsSL https://raw.githubusercontent.com/zhenyueyue/Blaco/main/scripts/install.sh | sh
set -eu

REPO="zhenyueyue/Blaco"
INSTALL_DIR="${BLACO_INSTALL_DIR:-/usr/local/bin}"
DATA_DIR="${BLACO_DATA_DIR:-/var/lib/blaco}"
PORT="${BLACO_PORT:-8788}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

echo "[blaco] Detecting platform: ${OS}/${ARCH}"
LATEST_URL="https://github.com/${REPO}/releases/latest/download/blaco_${OS}_${ARCH}.tar.gz"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "[blaco] Downloading ${LATEST_URL} ..."
curl -fsSL "$LATEST_URL" -o "${TMP_DIR}/blaco.tar.gz"
tar -xzf "${TMP_DIR}/blaco.tar.gz" -C "$TMP_DIR"

if [ -w "$INSTALL_DIR" ]; then
  mv "${TMP_DIR}/blaco" "${INSTALL_DIR}/blaco"
else
  sudo mv "${TMP_DIR}/blaco" "${INSTALL_DIR}/blaco"
fi
chmod +x "${INSTALL_DIR}/blaco"

echo "[blaco] Installed to ${INSTALL_DIR}/blaco"

if command -v systemctl >/dev/null 2>&1 && [ "$(id -u)" -eq 0 ]; then
  mkdir -p "$DATA_DIR"
  cat >/etc/systemd/system/blaco.service <<EOF
[Unit]
Description=Blaco — Lightweight Colab GPU & ComfyUI Controller
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${INSTALL_DIR}/blaco -addr :${PORT} -data ${DATA_DIR}
Restart=on-failure
RestartSec=3

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now blaco
  echo "[blaco] systemd service started on port ${PORT} (data: ${DATA_DIR})"
else
  echo "[blaco] Start immediately with:"
  echo "  blaco -addr :${PORT} -data ./data -open"
fi
