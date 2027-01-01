<a id="top"></a>

<div align="center">

<img width="100%" src="docs/assets/banner.png" alt="NiriCast — Wayland · WebRTC · Smart TV" />

<h1>NiriCast™</h1>

<p><strong>Low-latency Niri (Wayland) screen casting to any Smart TV browser over WebRTC.</strong></p>

<p>No TV apps. No developer mode. Hardware H.264, live bitrate and resolution tuning, TV-only audio routing, and an extended virtual monitor over your local network.</p>

<p>
  <a href="https://github.com/U23205221-S/NiriCast/releases/latest"><img src="https://img.shields.io/github/v/release/U23205221-S/NiriCast?style=for-the-badge&labelColor=1A1218&color=F095C8" alt="Release"></a>
  <a href="https://github.com/U23205221-S/NiriCast/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/U23205221-S/NiriCast/ci.yml?style=for-the-badge&label=CI&labelColor=1A1218&color=B4E7C7" alt="CI"></a>
  <img src="https://img.shields.io/badge/Linux%20%C2%B7%20Wayland%20%C2%B7%20Niri-D7A0B8?style=for-the-badge&labelColor=1A1218" alt="Linux Wayland Niri">
  <a href="LICENSE"><img src="https://img.shields.io/badge/MIT-E0C27A?style=for-the-badge&label=License&labelColor=1A1218" alt="License: MIT"></a>
</p>

<p>
  <a href="#get-started"><strong>Quickstart</strong></a> &bull;
  <a href="#features"><strong>Features</strong></a> &bull;
  <a href="#profiles"><strong>Profiles</strong></a> &bull;
  <a href="CONTRIBUTING.md"><strong>Contributing</strong></a> &bull;
  <a href="https://github.com/U23205221-S/NiriCast/releases"><strong>Releases</strong></a>
</p>

<br/>

<sub><strong>WORKS WITH</strong></sub><br/>
<strong>GPUs:</strong> Intel VA-API · AMD VA-API · NVIDIA NVENC · Software x264<br/>
<strong>Smart TVs:</strong> Samsung Tizen · LG webOS · Android TV · Any modern browser<br/>
<strong>Audio:</strong> PipeWire · EasyEffects · PulseAudio &nbsp;|&nbsp; <strong>Distros:</strong> Arch / CachyOS · NixOS · Fedora · Debian / Ubuntu · openSUSE · Void

<br/><br/>

<img width="100%" src="docs/assets/demo.gif" alt="NiriCast demo: terminal launch, Studio Control Panel switching Cinema 4K / TV Audio Only / Extended TV, and Smart TV browser receiving the Niri desktop over WebRTC" />

</div>

---

## Get started

| Distro / preference | Command |
|---------------------|---------|
| **Quick installer** (Arch/CachyOS, Fedora, Debian/Ubuntu, openSUSE, Void) | `curl -fsSL https://raw.githubusercontent.com/U23205221-S/NiriCast/main/install.sh \| bash` |
| **NixOS (Flake)** — bundles GStreamer & PyGObject automatically | `nix run github:U23205221-S/NiriCast` |
| **Debian / Ubuntu (`.deb`)** — download from [Releases](https://github.com/U23205221-S/NiriCast/releases) | `sudo apt install ./niricast_*_linux_amd64.deb` |
| **Fedora / RHEL (`.rpm`)** — download from [Releases](https://github.com/U23205221-S/NiriCast/releases) | `sudo dnf install ./niricast_*_linux_amd64.rpm` |
| **Arch / CachyOS local package** | `makepkg -si` using [packaging/aur/PKGBUILD](packaging/aur/PKGBUILD) |
| **Go 1.23+** (requires GStreamer/PipeWire runtime packages) | `go install github.com/U23205221-S/NiriCast/cmd/niricast@latest` |

> **Upgrading later:** run `niricast upgrade` (downloads the latest GitHub release, verifies SHA-256, and replaces the binary atomically; use `niricast upgrade --check` to check without installing).
>
> **Arch / CachyOS note:** AUR account registration is currently paused upstream; use `install.sh` or `makepkg -si` with [packaging/aur/PKGBUILD](packaging/aur/PKGBUILD).
>
> **If `niricast` is not found in your terminal:** `install.sh` adds `~/.local/bin` to your shell config automatically (open a new terminal to pick it up). For `go install`, add `export PATH="$(go env GOPATH)/bin:$PATH"` to your `~/.bashrc` or `~/.zshrc`.

From a local clone, run `./install.sh --from-source` (add `--with-vkms` for Extended TV Display and `--with-ufw` to open TCP port `3131`). All `.tar.gz`, `.deb`, `.rpm` builds (`linux/amd64` and `linux/arm64`) and `checksums.txt` are published in [GitHub Releases](https://github.com/U23205221-S/NiriCast/releases).

### First run

```bash
niricast doctor          # verify PipeWire, GStreamer, VA-API/NVENC, and portal setup
niricast --open-control  # start the daemon and open http://127.0.0.1:3131/control
```

1. In the system screen-share prompt, select **`niri Dynamic Cast Target`** (saved automatically to `~/.config/niricast/restore_token` for future runs).
2. Scan the QR code in `http://127.0.0.1:3131/control` for zero-typing pairing, or open the printed `http://<laptop-ip>:3131` URL in your Smart TV browser and enter the 4-digit session PIN.

You can also start **NiriCast** from your app launcher. It runs without a terminal: open it again to get the control panel back, and click **Quit** in the panel to stop it.

---

## Features

| Capability | What it does |
|------------|--------------|
| **Hardware DMA-BUF Video** | Auto-selects `vah264enc` (Intel/AMD VA-API), falling back to `nvh264enc` (NVIDIA) or `x264enc`. Supports live bitrate tuning (`POST /api/bitrate`) without reconnecting WebRTC, optional aspect-preserving `1080p`/`720p` scaling (`POST /api/resolution`), and SDP `b=AS:` injection so TV browsers do not throttle bitrate. |
| **Laptop Control Panel (`/control`)** | Single-screen 1080p control panel with bilingual (`EN`/`ES`) UI, quick-start guide, `?` contextual tooltips, dynamic Niri window/monitor switching, Extended TV toggle, live bitrate/resolution controls, and pairing QR code. |
| **Smart TV Viewer (`/`)** | Fullscreen-safe WebRTC player with `playoutDelayHint` + `jitterBufferTarget`, live HUD telemetry (`rx-fps`, `Mbps`, `jitter`, `buf ms`, `dec ms`, `drop`), and numeric TV keypad PIN pairing. |
| **Extended TV Display (`Virtual-1`)** | Uses Linux `vkms` to turn your Smart TV into a real second monitor with one-click **Extended TV On/Off** and per-window **To TV / To Laptop** controls. |
| **TV Audio Only** | Sends system audio exclusively to the TV while muting laptop speakers (supports PipeWire null-sinks and upstream DSP sinks like EasyEffects, restoring your previous audio state on exit). |
| **Zero-Config LAN Security** | Keeps the LAN port **closed by default** until opened from `/control` (or `--open-lan`), pins the session to the paired Smart TV's IP (`403` for other LAN devices), protects `/control` and Niri APIs with loopback + anti-DNS-rebinding `Host` checks, rotates the 4-digit PIN (`HttpOnly; SameSite=Strict`) and disconnects peers after 5 failed attempts, caps concurrent WebSockets, enforces Ping/Pong keepalive to reclaim idle pipelines, and streams media over DTLS-SRTP. |
| **Supervised Media Worker** | Runs the Wayland Portal + GStreamer WebRTC pipeline in an isolated child process; a driver or GStreamer fault restarts the worker without crashing the server. |

---

## Profiles

| Profile | Best for | Encoding & buffering |
|---------|----------|----------------------|
| `gaming` | Lowest latency (60 fps or 30 fps) | H.264 `constrained-baseline`, `b-frames=0`, `ref-frames=1`, `key-int-max=180`, tight `cpb-size` (`bitrate/4`), 12 Mbps @ 60 fps (8 Mbps @ 30 fps), `0 ms` receiver jitter target |
| `cinema` | Higher detail & system audio | H.264 `constrained-baseline` (avoids Smart TV hardware DPB lag), `b-frames=0`, `ref-frames=1`, `key-int-max=180`, 16 Mbps @ 60 fps (10 Mbps @ 30 fps), `20 ms` receiver jitter target, 48 kHz stereo Opus audio synced to `GstSystemClock` |

Switch profiles or frame rate anytime from `/control` or CLI flags (`--profile`, `--fps`, `--bitrate`), cap resolution (`Auto`, `1080p`, `720p`) from `/control`, and adjust **Bitrate (Live)** (`Auto`, `6M`, `10M`, `16M`) without interrupting playback.

---

## CLI flags

| Flag | Default | Description |
|------|---------|-------------|
| `--port` | `3131` | HTTP port for the TV viewer and laptop control panel |
| `--bind` | `auto` | LAN IPv4 to bind the TV viewer to (`auto` detects the single active LAN IP) |
| `--open-lan` | `false` | Open the LAN TV port immediately on startup (default stays closed until opened in `/control`) |
| `--no-pin` | `false` | Disable the ephemeral 4-digit session PIN on trusted home networks |
| `--profile` | `gaming` | Initial streaming profile (`gaming` or `cinema`) |
| `--fps` | `60` | Target framerate (`30` for 30 Hz TVs or `60` for 60 Hz TVs) |
| `--encoder` | `auto` | Force `vah264enc`, `nvh264enc`, or `x264enc` |
| `--bitrate` | `0` | Override video bitrate in kbps (`0` uses the profile/FPS default) |
| `--max-height` | `0` | Cap the video height at `720` or `1080` (`0` keeps the native resolution) |
| `--open-control` | `false` | Open `http://127.0.0.1:3131/control` in the default browser on startup. If NiriCast is already running on that port, open its panel and exit |
| `--reset-portal` | `false` | Clear `~/.config/niricast/restore_token` and re-open the portal source picker |

Subcommands:
- `niricast doctor` — runs read-only diagnostics for PipeWire, GStreamer plugins, hardware encoders, portals, and `vkms`.
- `niricast upgrade [--check] [--force]` — checks for the latest GitHub release, verifies SHA-256, and updates the binary in place.
- `niricast version` — prints the installed version.

---

## Troubleshooting

| Symptom | Fix |
|---------|-----|
| **TV cannot reach `http://<ip>:3131`** | Allow TCP port `3131` in your firewall (e.g. `sudo ufw allow 3131/tcp`) and verify both devices are on the same LAN/Wi-Fi. |
| **Extended TV (`Virtual-1`) unavailable** | Load `vkms`: `sudo modprobe vkms` (persist with `echo vkms \| sudo tee /etc/modules-load.d/vkms.conf`). |
| **Dynamic window/monitor switching does not change stream** | Run `niricast --reset-portal` (or click **Re-pick Portal Source** in `/control`) and select **`niri Dynamic Cast Target`**. |
| **High latency or frame drops on TV** | Switch to `gaming` or lower **Bitrate (Live)** to `10M`/`6M` in `/control`, enable **Game Mode** on the TV, use 5 GHz Wi-Fi, or cap **Max Resolution** to `1080p`/`720p` (inspect `buf ms`, `dec ms`, and `drop` in the TV HUD). |
| **Missing GStreamer/portal dependencies** | Run `niricast doctor` to see the install command for Arch, Fedora, Debian/Ubuntu, openSUSE, or Void. |

---

## Measured — Why the pipeline is built this way

Real measurements captured on a live Niri + PipeWire + Intel VA-API session streaming to a Samsung Smart TV over 5 GHz Wi-Fi:

| Area | Before | After |
|------|--------|-------|
| **Audio clock sync (TV Audio Only)** | `pipewiresrc` exported Niri's `1024/48000` video clock (`~1.28x` at 60 fps) → `8` `+100 ms` PTS jumps and `9` Opus `DISCONT`s in 2.5 s (choppy audio + chirps) | `provide-clock=false` on both `pipewiresrc` and `pulsesrc` (`GstSystemClock`) → **`248/248` RTP audio packets at exact `20.0 ms`, `0` mid-stream `DISCONT`s** |
| **DMA-BUF capture** | Rigid framerate caps & compressed CCS modifiers caused PipeWire negotiation/GL upload failures | Explicit non-compressed `XR24` DMA-BUF modifiers + pre-queue `glupload → glcolorconvert → gldownload` → zero-copy VA-API encoding without pool exhaustion |
| **VA-API rate control** | CBR with an undeclared frame rate and `max-qp` sent 23.4 Mbps on a still desktop and 21.5 Mbps while scrolling text for a 12 Mbps target (1080p60, offline encode) | VBR with the frame rate declared to the encoder and no `max-qp` → **2.5 Mbps still, 9.0 Mbps scrolling, luma PSNR above 50 dB** |
| **Cinema & Gaming tuning** | H.264 `main` profile + 25 Mbps CBR + `ref-frames=3` + `key-int-max=30` caused Smart TV DPB reordering (~1 s lag) and twice-per-second IDR Wi-Fi bursts | `constrained-baseline` for both profiles, `ref-frames=1`, `cpb-size=bitrate/4`, `key-int-max=180` (RTCP PLI handles recovery), `playoutDelayHint` + `jitterBufferTarget`, and live bitrate scaling |

---

## Architecture

<p align="center">
  <img width="100%" src="docs/assets/architecture.svg" alt="NiriCast architecture: Niri compositor and PipeWire audio feed a supervised GStreamer WebRTC worker synced to GstSystemClock, while the Go server isolates localhost control from PIN-protected LAN Smart TV browsers." />
</p>

| Package | Responsibility |
|---------|----------------|
| `cmd/niricast` | CLI entrypoint, `doctor` / `upgrade` / `version` subcommands, split loopback (`127.0.0.1`) + LAN HTTP listeners |
| `internal/worker` | Supervised Python/GStreamer child process: ScreenCast portal, PipeWire DMA-BUF capture, `webrtcbin` |
| `internal/stream` | Encoder auto-detection, GStreamer pipeline builder (`GstSystemClock` sync), SDP `b=AS:` bitrate injection |
| `internal/audio` | PipeWire/PulseAudio TV Audio Only controller (null-sink + EasyEffects/DSP sink detection and restore) |
| `internal/niri` | `niri msg` IPC wrapper for listing windows/outputs, dynamic cast switching, and `Virtual-1` management |
| `internal/netinfo` | Single primary LAN IPv4 detection (kernel route + virtual/Docker/VPN interface filtering) |
| `internal/server` | HTTP/WebSocket signaling, loopback + DNS-rebinding guards, same-origin checks, QR URL allowlist, peer caps, and rate-limited rotating PIN auth |
| `internal/upgrade` | GitHub release checker, fail-closed SHA-256 verification, managed-install detection, and atomic binary self-upgrade |
| `internal/qr` | Pure-Go ISO/IEC 18004 SVG QR code generator |
| `internal/doctor` | Read-only environment and dependency diagnostics |
| `internal/pyenv` | Selects a Python interpreter with PyGObject/GstWebRTC (`PATH` first, then `/usr/bin/python3`) for the worker and `doctor` |
| `internal/web` | Embedded single-file Smart TV viewer (`viewer.html`) and Laptop Control Panel (`control.html`) |

## Contributing & Community

Contributions are welcome. Read **[CONTRIBUTING.md](CONTRIBUTING.md)** for the issue-first workflow, development setup, Conventional Commits rules, 400-line PR review budget, and AI-assisted contribution guidelines.

## License

<a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-F095C8?style=for-the-badge&labelColor=1A1218" alt="License: MIT"></a>

Source code is licensed under the [MIT License](LICENSE).

> **Trademark notice:** The NiriCast™ name and logo are trademarks of Renzo Sandoval. The symbol appears on the first prominent mention in this document, and this notice covers the rest. The MIT License applies to the code; it does not permit implying endorsement or official affiliation. See [TRADEMARKS.md](TRADEMARKS.md).

<div align="right"><a href="#top">Back to top</a></div>
