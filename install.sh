#!/usr/bin/env bash
set -euo pipefail

REPO="${NIRICAST_REPO:-U23205221-S/NiriCast}"
BIN_DIR="${NIRICAST_BIN_DIR:-$HOME/.local/bin}"
APP_DIR="${XDG_DATA_HOME:-$HOME/.local/share}/applications"
SKIP_DEPS=false
FROM_SOURCE=false
WITH_VKMS=false
WITH_UFW=false
NO_MODIFY_PATH=false

usage() {
  cat <<'EOF'
Usage: install.sh [options]

Options:
  --skip-deps       Skip installing system GStreamer/PipeWire dependencies
  --from-source     Build from the local checkout or clone instead of downloading a release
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
    portable_bin_dir='$HOME'
  elif [ "${bin_dir#"$HOME/"}" != "$bin_dir" ]; then
    portable_bin_dir="\$HOME/${bin_dir#"$HOME/"}"
  fi

  local shell_name
  shell_name="$(basename "${SHELL:-}")"

  local rc_file path_line reload_cmd
  case "$shell_name" in
    fish)
      rc_file="${XDG_CONFIG_HOME:-$HOME/.config}/fish/config.fish"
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

  echo ""
  echo "Warning: $bin_dir is not in your PATH."

  if [ "$NO_MODIFY_PATH" = true ]; then
    echo "Add it to $rc_file by appending:"
    echo "  $path_line"
    echo "Then run: $reload_cmd"
    return 0
  fi

  if [ -f "$rc_file" ] && (grep -Fq "$bin_dir" "$rc_file" || grep -Fq "$portable_bin_dir" "$rc_file"); then
    echo "$bin_dir is already configured in $rc_file."
    echo "Run '$reload_cmd' or open a new terminal to use 'niricast' directly."
    return 0
  fi

  mkdir -p "$(dirname "$rc_file")"
  {
    echo ""
    echo "# Added by niricast installer"
    echo "$path_line"
  } >> "$rc_file"

  echo "Added $bin_dir to $rc_file."
  echo "Run '$reload_cmd' or open a new terminal to use 'niricast' directly."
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
      install_desktop_entry "./packaging/niricast.desktop"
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
    install_desktop_entry "$tmp_dir/packaging/niricast.desktop"
  fi
}

ensure_path() {
  case ":$PATH:" in
    *":$BIN_DIR:"*) return 0 ;;
  esac

  shell_name="$(basename "${SHELL:-}")"
  rc_file=""
  export_line="export PATH=\"$BIN_DIR:\$PATH\""
  marker="# niricast installer"

  case "$shell_name" in
    zsh) rc_file="$HOME/.zshrc" ;;
    bash) rc_file="$HOME/.bashrc" ;;
    fish)
      fish_conf_dir="${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d"
      fish_conf="$fish_conf_dir/niricast.fish"
      if [ ! -L "$fish_conf" ] && mkdir -p "$fish_conf_dir" 2>/dev/null; then
        printf '%s\nfish_add_path "%s"\n' "$marker" "$BIN_DIR" > "$fish_conf"
        echo "Added $BIN_DIR to $fish_conf"
        echo "Current terminal: fish_add_path \"$BIN_DIR\""
        return 0
      fi
      ;;
    *) rc_file="$HOME/.profile" ;;
  esac

  if [ -n "$rc_file" ] && [ ! -L "$rc_file" ]; then
    if [ -f "$rc_file" ] && grep -Fq "$BIN_DIR" "$rc_file"; then
      return 0
    fi
    if { printf '\n%s\n%s\n' "$marker" "$export_line" >> "$rc_file"; } 2>/dev/null; then
      echo "Added $BIN_DIR to $rc_file (open a new terminal to use 'niricast')."
      echo "Current terminal: $export_line"
      return 0
    fi
  fi

  echo "Note: $BIN_DIR is not in your PATH. Add this line to your shell config:"
  echo "  $export_line"
}

if [ "$SKIP_DEPS" = false ]; then
  install_deps
fi

install_binary
ensure_path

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
configure_path
echo ""
echo "Running diagnostics:"
"$BIN_DIR/niricast" doctor || true
