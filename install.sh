#!/bin/sh
# tfwhy installer for macOS and Linux.
#   curl -fsSL https://raw.githubusercontent.com/karthikmeduri91/tfwhy/main/install.sh | sh
set -eu

REPO="karthikmeduri91/tfwhy"
INSTALL_DIR="${TFWHY_INSTALL_DIR:-$HOME/.local/bin}"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
  linux|darwin) ;;
  *) echo "unsupported OS: $os (use: go install github.com/$REPO@latest)"; exit 1 ;;
esac

arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "unsupported architecture: $arch"; exit 1 ;;
esac

version="${TFWHY_VERSION:-$(curl -fsSL "https://api.github.com/repos/$REPO/releases/latest" \
  | grep '"tag_name"' | head -1 | cut -d'"' -f4)}"
if [ -z "$version" ]; then
  echo "could not determine latest release; set TFWHY_VERSION=vX.Y.Z and retry"; exit 1
fi
vernum="${version#v}"

url="https://github.com/$REPO/releases/download/$version/tfwhy_${vernum}_${os}_${arch}.tar.gz"
echo "Downloading tfwhy $version ($os/$arch)..."

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$url" -o "$tmp/tfwhy.tar.gz"

# Verify checksum when sha256sum/shasum is available.
if command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1; then
  curl -fsSL "https://github.com/$REPO/releases/download/$version/checksums.txt" -o "$tmp/checksums.txt"
  expected=$(grep "tfwhy_${vernum}_${os}_${arch}.tar.gz" "$tmp/checksums.txt" | cut -d' ' -f1)
  if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$tmp/tfwhy.tar.gz" | cut -d' ' -f1)
  else
    actual=$(shasum -a 256 "$tmp/tfwhy.tar.gz" | cut -d' ' -f1)
  fi
  if [ "$expected" != "$actual" ]; then
    echo "checksum mismatch! expected $expected got $actual"; exit 1
  fi
fi

tar -xzf "$tmp/tfwhy.tar.gz" -C "$tmp" tfwhy
mkdir -p "$INSTALL_DIR"
install -m 755 "$tmp/tfwhy" "$INSTALL_DIR/tfwhy"

echo "Installed: $INSTALL_DIR/tfwhy"
if ! command -v tfwhy >/dev/null 2>&1; then
  echo ""
  echo "NOTE: $INSTALL_DIR is not on your PATH. Add it with:"
  echo "  export PATH=\"\$PATH:$INSTALL_DIR\""
fi
"$INSTALL_DIR/tfwhy" version
