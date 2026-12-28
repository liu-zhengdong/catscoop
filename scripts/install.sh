#!/bin/sh
# CatScoop one-line installer for macOS and Linux.
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/liu-zhengdong/catscoop/main/scripts/install.sh | sh
#   CATSCOOP_VERSION=v0.2.0 INSTALL_DIR=/usr/local/bin sh install.sh
set -eu

REPO="${CATSCOOP_REPO:-liu-zhengdong/catscoop}"
VERSION="${CATSCOOP_VERSION:-latest}"
INSTALL_DIR="${INSTALL_DIR:-$HOME/.local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
EXT=""
case "$OS" in
  darwin|linux) ;;
  mingw*|msys*|cygwin*) OS="windows"; EXT=".exe" ;;
  *) echo "[catscoop] unsupported OS: $OS" >&2; exit 1 ;;
esac

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "[catscoop] unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

ASSET="catscoop-${OS}-${ARCH}${EXT}"
if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "[catscoop] downloading ${BASE_URL}/${ASSET} ..."
curl -fsSL "${BASE_URL}/${ASSET}" -o "${TMP_DIR}/${ASSET}"

if curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMP_DIR}/checksums.txt" 2>/dev/null; then
  EXPECTED="$(awk -v f="$ASSET" '$2 == f { print $1 }' "${TMP_DIR}/checksums.txt")"
  if [ -n "$EXPECTED" ]; then
    if command -v sha256sum >/dev/null 2>&1; then
      ACTUAL="$(sha256sum "${TMP_DIR}/${ASSET}" | awk '{ print $1 }')"
    else
      ACTUAL="$(shasum -a 256 "${TMP_DIR}/${ASSET}" | awk '{ print $1 }')"
    fi
    if [ "$ACTUAL" != "$EXPECTED" ]; then
      echo "[catscoop] checksum mismatch! expected=${EXPECTED} actual=${ACTUAL}" >&2
      exit 1
    fi
  fi
fi

mkdir -p "$INSTALL_DIR"
chmod +x "${TMP_DIR}/${ASSET}"
mv "${TMP_DIR}/${ASSET}" "${INSTALL_DIR}/catscoop${EXT}"
echo "[catscoop] installed to ${INSTALL_DIR}/catscoop${EXT}"
"${INSTALL_DIR}/catscoop${EXT}" --version || true
