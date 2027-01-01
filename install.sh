#!/usr/bin/env bash
set -euo pipefail

REPO="${NIRICAST_REPO:-U23205221-S/NiriCast}"
BIN_DIR="${NIRICAST_BIN_DIR:-$HOME/.local/bin}"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
ICON_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/icons/hicolor/scalable/apps"
SKIP_DEPS=false
FROM_SOURCE=false
WITH_VKMS=false
WITH_UFW=false
NO_MODIFY_PATH=false
TMP_DIR=""

cleanup() {
  if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ]; then
    rm -rf "$TMP_DIR"
  fi
}
trap cleanup EXIT

if [ -t 1 ] && [ "${TERM:-}" != "dumb" ]; then
  C_RED='\033[0;31m'
  C_GREEN='\033[0;32m'
  C_YELLOW='\033[1;33m'
  C_BLUE='\033[0;34m'
  C_CYAN='\033[0;36m'
  C_BOLD='\033[1m'
  C_NC='\033[0m'
else
  C_RED='' C_GREEN='' C_YELLOW='' C_BLUE='' C_CYAN='' C_BOLD='' C_NC=''
fi

info()  { printf '%b[info]%b  %s\n' "$C_BLUE" "$C_NC" "$*"; }
ok()    { printf '%b[ok]%b    %s\n' "$C_GREEN" "$C_NC" "$*"; }
warn()  { printf '%b[warn]%b  %s\n' "$C_YELLOW" "$C_NC" "$*" >&2; }
error() { printf '%b[error]%b %s\n' "$C_RED" "$C_NC" "$*" >&2; }
step()  { printf '\n%b==>%b %b%s%b\n' "$C_CYAN" "$C_NC" "$C_BOLD" "$*" "$C_NC"; }

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Options:
  --skip-deps       Skip installing system GStreamer/PipeWire dependencies
  --from-source     Build from the local checkout instead of downloading a release
  --with-vkms       Enable vkms virtual monitor now and persist in /etc/modules-load.d/vkms.conf
  --with-ufw        Allow TCP port 3131 in ufw
  --no-modify-path  Do not modify shell profile files to add BIN_DIR to PATH
  -h, --help        Show this help
EOF
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --skip-deps) SKIP_DEPS=true ;;
    --from-source) FROM_SOURCE=true ;;
    --with-vkms) WITH_VKMS=true ;;
    --with-ufw) WITH_UFW=true ;;
    --no-modify-path) NO_MODIFY_PATH=true ;;
    -h|--help) usage; exit 0 ;;
    *) error "Unknown option: $1"; usage >&2; exit 1 ;;
  esac
  shift
done

install_deps() {
  step "Installing runtime dependencies"
  if command -v pacman >/dev/null 2>&1; then
    info "Detected pacman (Arch / CachyOS / derivatives)"
    sudo pacman -S --needed --noconfirm \
      gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad \
      gst-plugin-pipewire gst-plugin-va python-gobject \
      xdg-desktop-portal xdg-desktop-portal-gnome pipewire
  elif command -v dnf >/dev/null 2>&1; then
    info "Detected dnf (Fedora / RHEL family)"
    sudo dnf install -y \
      gstreamer1 gstreamer1-plugins-base gstreamer1-plugins-good \
      gstreamer1-plugins-bad-free pipewire-gstreamer \
      libnice-gstreamer1 gstreamer1-vaapi python3-gobject xdg-desktop-portal \
      xdg-desktop-portal-gnome pipewire
  elif command -v apt-get >/dev/null 2>&1; then
    info "Detected apt-get (Debian / Ubuntu / derivatives)"
    sudo apt-get update
    sudo apt-get install -y \
      gstreamer1.0-tools gstreamer1.0-plugins-base gstreamer1.0-plugins-good \
      gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly gstreamer1.0-gl \
      gstreamer1.0-nice gstreamer1.0-pipewire gstreamer1.0-vaapi \
      python3-gi gir1.2-gst-plugins-bad-1.0 \
      xdg-desktop-portal xdg-desktop-portal-gnome pipewire
  elif command -v zypper >/dev/null 2>&1; then
    info "Detected zypper (openSUSE)"
    sudo zypper --non-interactive install --no-recommends \
      gstreamer gstreamer-utils gstreamer-plugins-base gstreamer-plugins-good \
      gstreamer-plugins-bad gstreamer-plugins-vaapi gstreamer-libnice \
      gstreamer-plugin-pipewire typelib-1_0-GstWebRTC-1_0 \
      pipewire pipewire-modules-0_3 python3-gobject \
      xdg-desktop-portal xdg-desktop-portal-gnome
  elif command -v xbps-install >/dev/null 2>&1; then
    info "Detected xbps-install (Void Linux)"
    sudo xbps-install -Sy \
      gstreamer1 gst-plugins-base1 gst-plugins-good1 gst-plugins-bad1 \
      gst-plugins-ugly1 gstreamer1-pipewire libnice \
      pipewire python3-gobject \
      xdg-desktop-portal xdg-desktop-portal-gnome
  else
    warn "Unsupported package manager. Install GStreamer, PipeWire, PyGObject, and xdg-desktop-portal-gnome manually (or use flake.nix on NixOS)."
  fi
}

install_desktop_entry() {
  local src="$1"
  local dst="$APP_DIR/niricast.desktop"
  local bin_dir="${BIN_DIR%/}"
  if [ "$bin_dir" != "/usr/bin" ] && [ "$bin_dir" != "/usr/local/bin" ]; then
    sed "s|^Exec=niricast |Exec=${bin_dir}/niricast |" "$src" > "$dst"
    chmod 644 "$dst"
  else
    install -m 644 "$src" "$dst"
  fi
}

install_icon() {
  install -Dm 644 "$1" "$ICON_DIR/niricast.svg"
}

path_contains() {
  local target="${1%/}"
  local entry
  local IFS=':'
  for entry in $PATH; do
    if [ "${entry%/}" = "$target" ]; then
      return 0
    fi
  done
  return 1
}

configure_path() {
  local bin_dir="${BIN_DIR%/}"
  if path_contains "$bin_dir"; then
    return 0
  fi

  local portable_bin_dir="$bin_dir"
  if [ "$bin_dir" = "$HOME" ]; then
    # shellcheck disable=SC2016
    portable_bin_dir='$HOME'
  elif [ "${bin_dir#"$HOME/"}" != "$bin_dir" ]; then
    portable_bin_dir="\$HOME/${bin_dir#"$HOME/"}"
  fi

  local shell_name
  shell_name="$(basename "${SHELL:-}")"

  local rc_file path_line reload_cmd
  case "$shell_name" in
    fish)
      rc_file="${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/niricast.fish"
      path_line="fish_add_path \"$portable_bin_dir\""
      reload_cmd="source \"$rc_file\""
      ;;
    zsh)
      rc_file="${ZDOTDIR:-$HOME}/.zshrc"
      path_line="export PATH=\"$portable_bin_dir:\$PATH\""
      reload_cmd="source \"$rc_file\""
      ;;
    bash)
      rc_file="$HOME/.bashrc"
      path_line="export PATH=\"$portable_bin_dir:\$PATH\""
      reload_cmd="source \"$rc_file\""
      ;;
    *)
      rc_file="$HOME/.profile"
      path_line="export PATH=\"$portable_bin_dir:\$PATH\""
      reload_cmd=". \"$rc_file\""
      ;;
  esac

  warn "$bin_dir is not in your PATH."

  if [ "$NO_MODIFY_PATH" = true ]; then
    info "Add it to $rc_file by appending:"
    printf '  %s\n' "$path_line"
    info "Then run: $reload_cmd"
    return 0
  fi

  if [ -L "$rc_file" ]; then
    warn "$rc_file is a symlink; skipping automatic edit. Add manually: $path_line"
    return 0
  fi

  if [ -f "$rc_file" ] && (grep -Fq "$bin_dir" "$rc_file" || grep -Fq "$portable_bin_dir" "$rc_file"); then
    info "$bin_dir is already configured in $rc_file."
    info "Run '$reload_cmd' or open a new terminal to use 'niricast' directly."
    return 0
  fi

  if mkdir -p "$(dirname "$rc_file")" 2>/dev/null && {
    printf '\n# Added by niricast installer\n'
    printf '%s\n' "$path_line"
  } >> "$rc_file" 2>/dev/null; then
    ok "Added $bin_dir to $rc_file."
    info "Run '$reload_cmd' or open a new terminal to use 'niricast' directly."
  else
    warn "Could not write to $rc_file. Add this line manually:"
    printf '  %s\n' "$path_line"
    info "Then run: $reload_cmd"
  fi
}

install_binary() {
  step "Installing niricast binary"
  mkdir -p "$BIN_DIR" "$APP_DIR"
  if [ "$FROM_SOURCE" = true ] || [ -f "./cmd/niricast/main.go" ]; then
    if ! command -v go >/dev/null 2>&1; then
      error "Go is required for --from-source installation."
      exit 1
    fi
    info "Building niricast from local source..."
    go build -ldflags="-s -w" -o "$BIN_DIR/niricast" ./cmd/niricast
    if [ -f "./packaging/niricast.desktop" ]; then
      install_desktop_entry "./packaging/niricast.desktop"
    fi
    install_icon "./internal/web/niricast.svg"
    return
  fi

  local arch goarch
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64) goarch="amd64" ;;
    aarch64|arm64) goarch="arm64" ;;
    *) error "Unsupported architecture: $arch"; exit 1 ;;
  esac

  TMP_DIR="$(mktemp -d)"

  local api_url tag ver archive tar_url checksum_url expected actual
  api_url="https://api.github.com/repos/$REPO/releases/latest"
  tag="$(curl -fsSL "$api_url" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  if [ -z "$tag" ]; then
    error "No GitHub release found for $REPO. Re-run from a local clone with --from-source."
    exit 1
  fi
  ver="${tag#v}"
  archive="niricast_${ver}_linux_${goarch}.tar.gz"
  tar_url="https://github.com/$REPO/releases/download/$tag/$archive"
  checksum_url="https://github.com/$REPO/releases/download/$tag/checksums.txt"

  info "Downloading $archive ($tag)..."
  curl -fsSL "$tar_url" -o "$TMP_DIR/$archive"

  info "Verifying SHA-256 checksum..."
  if ! curl -fsSL "$checksum_url" -o "$TMP_DIR/checksums.txt"; then
    error "Failed to download checksums.txt from $checksum_url; aborting."
    exit 1
  fi
  expected="$(awk -v f="$archive" '$2 == f || $2 == ("*" f) { print $1; exit }' "$TMP_DIR/checksums.txt")"
  if [ -z "$expected" ]; then
    error "Checksum entry for $archive not found in checksums.txt; aborting."
    exit 1
  fi
  if command -v sha256sum >/dev/null 2>&1; then
    actual="$(sha256sum "$TMP_DIR/$archive" | awk '{print $1}')"
  elif command -v shasum >/dev/null 2>&1; then
    actual="$(shasum -a 256 "$TMP_DIR/$archive" | awk '{print $1}')"
  else
    error "Neither sha256sum nor shasum is available to verify $archive."
    exit 1
  fi
  if [ "$actual" != "$expected" ]; then
    error "Checksum mismatch for $archive (expected $expected, got $actual)."
    exit 1
  fi
  ok "SHA-256 verified."

  tar -xzf "$TMP_DIR/$archive" -C "$TMP_DIR"
  install -m 755 "$TMP_DIR/niricast" "$BIN_DIR/niricast"
  if [ -f "$TMP_DIR/packaging/niricast.desktop" ]; then
    install_desktop_entry "$TMP_DIR/packaging/niricast.desktop"
  fi
  # Releases up to 0.4.0 have no icon of their own.
  if [ -f "$TMP_DIR/packaging/niricast.svg" ]; then
    install_icon "$TMP_DIR/packaging/niricast.svg"
  fi
}

if [ "$SKIP_DEPS" = false ]; then
  install_deps
fi

install_binary
configure_path

if [ "$WITH_VKMS" = true ]; then
  step "Configuring vkms virtual monitor"
  sudo modprobe vkms
  echo vkms | sudo tee /etc/modules-load.d/vkms.conf >/dev/null
  ok "vkms enabled and persisted."
fi

if [ "$WITH_UFW" = true ] && command -v ufw >/dev/null 2>&1; then
  step "Opening TCP port 3131 in ufw"
  sudo ufw allow 3131/tcp
  ok "ufw rule added."
fi

step "Installation complete"
ok "Binary:        $BIN_DIR/niricast"
ok "Desktop entry: $APP_DIR/niricast.desktop"
info "Keep up to date later with: niricast upgrade"

step "Running diagnostics"
"$BIN_DIR/niricast" doctor || true
