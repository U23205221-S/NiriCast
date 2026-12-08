# niricast

Send your Niri (Wayland) desktop to a Smart TV browser over the local network. Nothing is installed on the TV and developer mode is not needed.

## Quick path

1. Install using the installer script (downloads release or builds from source, installs dependencies, `.desktop` entry, and runs `niricast doctor`):
   ```bash
   curl -fsSL https://raw.githubusercontent.com/U23205221-S/NiriCast/main/install.sh | bash
   ```
   Or from a local clone: `./install.sh --from-source` (add `--with-vkms` for Extended TV Display and `--with-ufw` for firewall port 3131).
2. Or install dependencies manually (Arch / CachyOS): `sudo pacman -S go gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad gst-plugin-pipewire gst-plugin-va python-gobject xdg-desktop-portal xdg-desktop-portal-gnome pipewire`, then `go build -o niricast ./cmd/niricast && ./niricast --open-control`.
3. Approve the screen share prompt on the laptop by selecting **`niri Dynamic Cast Target`** (remembered automatically on future runs via `~/.config/niricast/restore_token`; use `--reset-portal` or **Re-pick Portal Source** in `/control` to change it later).
4. Scan the QR code shown in `http://localhost:3131/control` or open the printed `http://<laptop-ip>:3131` address in the TV browser.
5. Verify your environment anytime with `./niricast doctor`. An Arch AUR template is also provided in [packaging/aur/PKGBUILD](packaging/aur/PKGBUILD).

## Laptop Control Panel (`/control`)

Open `http://localhost:3131/control` on your laptop (or pass `--open-control` on startup) to manage the stream without touching the terminal:

- **Niri Dynamic Cast Source**: Click any open Niri window (`niri msg -j windows`) or monitor (`niri msg -j outputs`), or use the quick buttons (`Focused Monitor`, `Focused Window`, `Pause Stream`) to switch what the TV sees on the fly.
- **Extended TV Display (`Virtual-1`)**: Enable `vkms` for the current session (`sudo modprobe vkms`) and persist it across reboots (`echo vkms | sudo tee /etc/modules-load.d/vkms.conf`), then use **Extended TV On/Off** and per-window **To TV / To Laptop** buttons in `/control` without touching the terminal.
- **Smart TV Pairing**: View the scannable SVG QR code (`/api/qr.svg`) and copy the LAN URL (`http://<laptop-ip>:3131`).
- **Profile & Frame Rate**: Switch between `Gaming` and `Cinema 4K` and toggle `30 fps` vs `60 fps` in real time.

## Profiles

| Profile | Target | Notes |
|---------|--------|-------|
| `gaming` | 60 fps (or 30 fps), lowest latency | H.264 constrained baseline, zero B-frames, `ref-frames=1`, 12 Mbps at 60 fps (8 Mbps at 30 fps), 0 ms jitter buffer |
| `cinema` | smooth video + system audio | H.264 main profile, `ref-frames=1`, 16 Mbps at 60 fps (10 Mbps at 30 fps), 40-60 ms jitter smoothing, low-latency PipeWire system audio monitor |

Switch profiles and frame rate from `http://127.0.0.1:3131/control`, from the buttons on the TV page, or via CLI flags. Changes apply immediately to connected TVs.

## Security & LAN binding

- **Single auto-detected LAN IP**: `niricast` detects your active LAN IP automatically and excludes Tailscale/VPN and Docker bridge interfaces.
- **Localhost-only control panel**: `/control`, `/api/niri/*`, `/api/portal/reset`, and `/api/qr.svg` are only served on `127.0.0.1` and reject non-loopback requests with `403`.
- **Ephemeral 4-digit session PIN**: generated automatically on each run. Scanning the QR code in `/control` connects without typing; typing the URL manually on the TV prompts for the 4-digit PIN (rate-limited against brute force). Pass `--no-pin` to disable pairing on trusted home networks.

## Flags

| Flag | Default | Meaning |
|------|---------|---------|
| `--port` | `3131` | HTTP port for the TV browser and control panel |
| `--bind` | `auto` | LAN IP address to bind the TV viewer to (`auto` detects the single active LAN IP) |
| `--no-pin` | `false` | Disable the ephemeral 4-digit session PIN for LAN TV viewers |
| `--profile` | `gaming` | Initial profile (`gaming` or `cinema`) |
| `--fps` | `60` | Target framerate (`30` for 30 Hz TVs or `60` for 60 Hz TVs) |
| `--encoder` | `auto` | `vah264enc`, `nvh264enc` or `x264enc` |
| `--bitrate` | `0` | Video bitrate in kbps, `0` uses the profile default |
| `--open-control` | `false` | Open `http://127.0.0.1:3131/control` in the default browser on startup |
| `--reset-portal` | `false` | Clear saved ScreenCast portal token and re-open the source picker (choose `niri Dynamic Cast Target` for dynamic window/monitor switching) |

## How it works

| Piece | Responsibility |
|-------|----------------|
| `internal/worker` | Supervised child process: ScreenCast portal, PipeWire DMA-BUF zero-copy, GStreamer `webrtcbin`. A crash restarts the child, not the server. |
| `internal/stream` | Encoder detection (VA-API, NVENC, x264), pipeline builder, SDP bandwidth line |
| `internal/server` | HTTP, WebSocket signaling, `/control` UI, `/api/qr.svg`, `/api/niri/targets`, profile and FPS endpoints |
| `internal/niri` | `niri msg` wrapper for listing windows/outputs and switching dynamic cast targets |
| `internal/qr` | Pure-Go ISO/IEC 18004 SVG QR code generator |
| `internal/web` | Single-file Smart TV viewer (`viewer.html`) and Laptop Control Panel (`control.html`) embedded in the binary |

The encoder is chosen in this order: `vah264enc` (VA-API, accepts DMA-BUF frames from PipeWire), `nvh264enc`, `x264enc`.

## Switching what is shared

Use the Laptop Control Panel at `http://localhost:3131/control`, or run `niri msg action` directly:

```
niri msg action set-dynamic-cast-window
niri msg action set-dynamic-cast-monitor
niri msg action clear-dynamic-cast-target
```

## Known limits

- A 60 Hz TV panel caps the useful frame rate at 60 fps.
- 4K at 60 fps may exceed what a TV browser can decode in real time. Use `gaming` for latency and `cinema` for quality.
- Wi-Fi quality decides latency. A 5 GHz network close to the router is strongly recommended.
- Both the TV viewer page and the laptop control panel are drafts without a design direction.

## License

MIT, see [LICENSE](LICENSE).
