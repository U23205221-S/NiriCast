<div align="center">

<h1>NiriCast</h1>

<p><strong>Low-latency Niri (Wayland) screen casting to any Smart TV browser over WebRTC.</strong></p>

<p>No TV apps. No developer mode. DMA-BUF zero-copy H.264, TV-only audio routing, and an extended virtual monitor over your local network.</p>

<p>
  <a href="https://github.com/U23205221-S/NiriCast/releases/latest"><img src="https://img.shields.io/github/v/release/U23205221-S/NiriCast?style=for-the-badge" alt="Release"></a>
  <a href="https://github.com/U23205221-S/NiriCast/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/U23205221-S/NiriCast/ci.yml?style=for-the-badge&label=CI" alt="CI"></a>
  <img src="https://img.shields.io/badge/Linux%20%C2%B7%20Wayland%20%C2%B7%20Niri-1f2937?style=for-the-badge" alt="Linux Wayland Niri">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue?style=for-the-badge" alt="License: MIT"></a>
</p>

</div>

---

## Get started

```bash
# Linux (recommended — downloads latest release, verifies SHA-256, installs deps & .desktop entry)
curl -fsSL https://raw.githubusercontent.com/U23205221-S/NiriCast/main/install.sh | bash

# Or install with Go 1.23+ (requires GStreamer/PipeWire runtime packages installed)
go install github.com/U23205221-S/NiriCast/cmd/niricast@latest
```

> **If `niricast` is not found in your terminal:**
> - `install.sh` installs to `~/.local/bin` — add `export PATH="$HOME/.local/bin:$PATH"` to your `~/.bashrc` or `~/.zshrc`.
> - `go install` installs to `$(go env GOPATH)/bin` — add `export PATH="$(go env GOPATH)/bin:$PATH"` to your shell profile.

From a local clone, you can also run `./install.sh --from-source` (add `--with-vkms` for Extended TV Display and `--with-ufw` to open TCP port `3131`). Prebuilt `linux/amd64` and `linux/arm64` archives with `checksums.txt` are available in [GitHub Releases](https://github.com/U23205221-S/NiriCast/releases), and an Arch Linux `PKGBUILD` template is in [packaging/aur/PKGBUILD](packaging/aur/PKGBUILD).

### First run

```bash
niricast doctor          # verify PipeWire, GStreamer, VA-API/NVENC, and portal setup
niricast --open-control  # start the daemon and open http://127.0.0.1:3131/control
```

1. In the system screen-share prompt, select **`niri Dynamic Cast Target`** (saved automatically to `~/.config/niricast/restore_token` for future runs).
2. Scan the QR code in `http://127.0.0.1:3131/control` for zero-typing pairing, or open the printed `http://<laptop-ip>:3131` URL in your Smart TV browser and enter the 4-digit session PIN.

---

## Features

| Capability | What it does |
|------------|--------------|
| **Hardware DMA-BUF Video** | Auto-selects `vah264enc` (Intel/AMD VA-API zero-copy), falling back to `nvh264enc` (NVIDIA) or `x264enc`. Injects SDP `b=AS:` so TV browsers do not throttle bitrate. |
| **Laptop Control Panel (`/control`)** | Pick any Niri window or monitor dynamically (`niri msg -j`), toggle Extended TV Display, switch Gaming/Cinema and 30/60 fps live, and scan the pairing QR code. |
| **Extended TV Display (`Virtual-1`)** | Uses Linux `vkms` to turn your Smart TV into a real second monitor with one-click **Extended TV On/Off** and per-window **To TV / To Laptop** controls. |
| **TV Audio Only** | Sends system audio exclusively to the TV while muting laptop speakers (supports PipeWire null-sinks and upstream DSP sinks like EasyEffects, restoring your previous audio state on exit). |
| **Zero-Config LAN Security** | Auto-detects a single primary LAN IPv4 (ignoring Docker bridges and VPN/Tailscale), restricts `/control` and Niri APIs to `127.0.0.1`, and protects the TV viewer with an ephemeral 4-digit PIN (rate-limited, `HttpOnly; SameSite=Strict` cookie). |
| **Supervised Media Worker** | Runs the Wayland Portal + GStreamer WebRTC pipeline in an isolated child process; a driver or GStreamer fault restarts the worker without crashing the server. |

---

## Profiles

| Profile | Best for | Encoding & buffering |
|---------|----------|----------------------|
| `gaming` | Lowest latency (60 fps or 30 fps) | H.264 constrained-baseline, `b-frames=0`, `ref-frames=1`, 12 Mbps @ 60 fps (8 Mbps @ 30 fps), `0 ms` jitter buffer |
| `cinema` | Movies, series & system audio | H.264 main profile, `ref-frames=1`, 16 Mbps @ 60 fps (10 Mbps @ 30 fps), `40–60 ms` jitter smoothing, 48 kHz stereo Opus audio synced to `GstSystemClock` |

Switch profiles or frame rate anytime from `/control`, the Smart TV viewer bar, or CLI flags; active TVs renegotiate automatically.

---

## CLI flags

| Flag | Default | Description |
|------|---------|-------------|
| `--port` | `3131` | HTTP port for the TV viewer and laptop control panel |
| `--bind` | `auto` | LAN IPv4 to bind the TV viewer to (`auto` detects the single active LAN IP) |
| `--no-pin` | `false` | Disable the ephemeral 4-digit session PIN on trusted home networks |
| `--profile` | `gaming` | Initial streaming profile (`gaming` or `cinema`) |
| `--fps` | `60` | Target framerate (`30` for 30 Hz TVs or `60` for 60 Hz TVs) |
| `--encoder` | `auto` | Force `vah264enc`, `nvh264enc`, or `x264enc` |
| `--bitrate` | `0` | Override video bitrate in kbps (`0` uses the profile/FPS default) |
| `--open-control` | `false` | Open `http://127.0.0.1:3131/control` in the default browser on startup |
| `--reset-portal` | `false` | Clear `~/.config/niricast/restore_token` and re-open the portal source picker |

Subcommand: `niricast doctor` runs read-only diagnostics for PipeWire, GStreamer plugins, hardware encoders, portals, and `vkms`.

---

## Troubleshooting

| Symptom | Fix |
|---------|-----|
| **TV cannot reach `http://<ip>:3131`** | Allow TCP port `3131` in your firewall (e.g. `sudo ufw allow 3131/tcp`) and verify both devices are on the same LAN/Wi-Fi. |
| **Extended TV (`Virtual-1`) unavailable** | Load `vkms`: `sudo modprobe vkms` (persist with `echo vkms \| sudo tee /etc/modules-load.d/vkms.conf`). |
| **Dynamic window/monitor switching does not change stream** | Run `niricast --reset-portal` (or click **Re-pick Portal Source** in `/control`) and select **`niri Dynamic Cast Target`**. |
| **High latency or frame drops on TV** | Use 5 GHz Wi-Fi close to the router; for 30 Hz TV panels or 4K streams, switch to `30 fps` in `/control`. |
| **Missing GStreamer/portal dependencies** | Run `niricast doctor` to see exact missing packages for Arch, Fedora, or Debian/Ubuntu. |

---

## Architecture

| Package | Responsibility |
|---------|----------------|
| `cmd/niricast` | CLI entrypoint, `doctor` subcommand, split loopback (`127.0.0.1`) + LAN HTTP listeners |
| `internal/worker` | Supervised Python/GStreamer child process: ScreenCast portal, PipeWire DMA-BUF capture, `webrtcbin` |
| `internal/stream` | Encoder auto-detection, GStreamer pipeline builder (`GstSystemClock` sync), SDP `b=AS:` bitrate injection |
| `internal/audio` | PipeWire/PulseAudio TV Audio Only controller (null-sink + EasyEffects/DSP sink detection and restore) |
| `internal/niri` | `niri msg` IPC wrapper for listing windows/outputs, dynamic cast switching, and `Virtual-1` management |
| `internal/netinfo` | Single primary LAN IPv4 detection (kernel route + virtual/Docker/VPN interface filtering) |
| `internal/server` | HTTP/WebSocket signaling, localhost-only guards, same-origin checks, rate-limited ephemeral PIN auth |
| `internal/qr` | Pure-Go ISO/IEC 18004 SVG QR code generator |
| `internal/doctor` | Read-only environment and dependency diagnostics |
| `internal/web` | Embedded single-file Smart TV viewer (`viewer.html`) and Laptop Control Panel (`control.html`) |

## License

MIT — see [LICENSE](LICENSE).
