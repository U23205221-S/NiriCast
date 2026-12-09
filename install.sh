#!/usr/bin/env bash
set -euo pipefail

REPO="${NIRICAST_REPO:-U23205221-S/NiriCast}"
BIN_DIR="${NIRICAST_BIN_DIR:-$HOME/.local/bin}"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
SKIP_DEPS=false
FROM_SOURCE=false
WITH_VKMS=false
WITH_UFW=false

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Options:
  --skip-deps     Skip installing system GStreamer/PipeWire dependencies
  --from-source   Build from the local checkout or clone instead of downloading a release
  --with-vkms     Enable vkms virtual monitor now and persist in /etc/modules-load.d/vkms.conf
  --with-ufw      Allow TCP port 3131 in ufw
  -h, --help      Show this help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --skip-deps) SKIP_DEPS=true ;;
    --from-source) FROM_SOURCE=true ;;
    --with-vkms) WITH_VKMS=true ;;
    --with-ufw) WITH_UFW=true ;;
    -h|--help) usage; exit 0 ;;
    *) echo "Unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
  shift
done

install_deps() {
  if command -v pacman >/dev/null 2>&1; then
    echo "Installing dependencies via pacman..."
    sudo pacman -S --needed --noconfirm \
      gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad \
      gst-plugin-pipewire gst-plugin-va python-gobject \
      xdg-desktop-portal xdg-desktop-portal-gnome pipewire
  elif command -v dnf >/dev/null 2>&1; then
    echo "Installing dependencies via dnf..."
    sudo dnf install -y \
      gstreamer1 gstreamer1-plugins-base gstreamer1-plugins-good \
      gstreamer1-plugins-bad-free gstreamer1-plugin-pipewire \
      gstreamer1-vaapi python3-gobject xdg-desktop-portal \
      xdg-desktop-portal-gnome pipewire
  elif command -v apt-get >/dev/null 2>&1; then
    echo "Installing dependencies via apt..."
    sudo apt-get update
    sudo apt-get install -y \
      gstreamer1.0-tools gstreamer1.0-plugins-base gstreamer1.0-plugins-good \
      gstreamer1.0-plugins-bad gstreamer1.0-pipewire gstreamer1.0-vaapi \
      python3-gi xdg-desktop-portal xdg-desktop-portal-gnome pipewire
  else
    echo "Unsupported package manager. Install GStreamer, PipeWire, PyGObject, and xdg-desktop-portal manually." >&2
  fi
}

install_binary() {
  mkdir -p "$BIN_DIR" "$APP_DIR"
  if [ "$FROM_SOURCE" = true ] || [ -f "./cmd/niricast/main.go" ]; then
    if ! command -v go >/dev/null 2>&1; then
      echo "Go is required for --from-source installation." >&2
      exit 1
    fi
    echo "Building niricast from source..."
    go build -ldflags="-s -w" -o "$BIN_DIR/niricast" ./cmd/niricast
    if [ -f "./packaging/niricast.desktop" ]; then
      cp ./packaging/niricast.desktop "$APP_DIR/niricast.desktop"
    fi
    return
  fi

  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) goarch="amd64" ;;
    aarch64|arm64) goarch="arm64" ;;
    *) echo "Unsupported architecture: $arch" >&2; exit 1 ;;
  esac

  tmp_dir="$(mktemp -d)"
  trap 'rm -rf "$tmp_dir"' EXIT

  api_url="https://api.github.com/repos/$REPO/releases/latest"
  tag="$(curl -fsSL "$api_url" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  if [ -z "$tag" ]; then
    echo "No GitHub release found for $REPO. Re-run from a local clone with --from-source." >&2
    exit 1
  fi
  ver="${tag#v}"
  archive="niricast_${ver}_linux_${goarch}.tar.gz"
  tar_url="https://github.com/$REPO/releases/download/$tag/$archive"
  checksum_url="https://github.com/$REPO/releases/download/$tag/checksums.txt"
  echo "Downloading $tar_url..."
  curl -fsSL "$tar_url" -o "$tmp_dir/$archive"
  if curl -fsSL "$checksum_url" -o "$tmp_dir/checksums.txt" 2>/dev/null; then
    expected="$(awk -v f="$archive" '$2 == f || $2 == ("*" f) { print $1; exit }' "$tmp_dir/checksums.txt")"
    if [ -n "$expected" ]; then
      if command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$tmp_dir/$archive" | awk '{print $1}')"
      elif command -v shasum >/dev/null 2>&1; then
        actual="$(shasum -a 256 "$tmp_dir/$archive" | awk '{print $1}')"
      else
        actual=""
      fi
      if [ -n "$actual" ] && [ "$actual" != "$expected" ]; then
        echo "Checksum mismatch for $archive (expected $expected, got $actual)." >&2
        exit 1
      fi
    fi
  fi
  tar -xzf "$tmp_dir/$archive" -C "$tmp_dir"
  install -m 755 "$tmp_dir/niricast" "$BIN_DIR/niricast"
  if [ -f "$tmp_dir/packaging/niricast.desktop" ]; then
    install -m 644 "$tmp_dir/packaging/niricast.desktop" "$APP_DIR/niricast.desktop"
  fi
}

if [ "$SKIP_DEPS" = false ]; then
  install_deps
fi

install_binary

if [ "$WITH_VKMS" = true ]; then
  sudo modprobe vkms
  echo vkms | sudo tee /etc/modules-load.d/vkms.conf >/dev/null
fi

if [ "$WITH_UFW" = true ] && command -v ufw >/dev/null 2>&1; then
  sudo ufw allow 3131/tcp
fi

echo ""
echo "Installed niricast to $BIN_DIR/niricast"
echo "Desktop entry installed to $APP_DIR/niricast.desktop"
echo "Running diagnostics:"
"$BIN_DIR/niricast" doctor || true
