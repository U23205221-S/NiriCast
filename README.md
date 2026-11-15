# niricast

Send your Niri (Wayland) desktop to a Smart TV browser over the local network. Nothing is installed on the TV and developer mode is not needed.

## Quick path

1. Install the dependencies (Arch based): `sudo pacman -S gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad gst-plugin-pipewire gst-plugin-va python-gobject xdg-desktop-portal pipewire`
2. Build and run: `go build -o niricast ./cmd/niricast && ./niricast`
3. Approve the screen share prompt on the laptop.
4. Open the printed `http://<laptop-ip>:3131` address in the TV browser.
5. Allow the port in your firewall if needed, for example `sudo ufw allow 3131/tcp`.

## Profiles

| Profile | Target | Notes |
|---------|--------|-------|
| `gaming` | 60 fps, lowest latency | H.264 constrained baseline, no B-frames, 25 Mbps default |
| `cinema` | up to 4K, higher quality | H.264 main profile, 55 Mbps default, Opus audio from PipeWire |

Switch profiles from the buttons on the TV page or start with `--profile cinema`.

## Flags

| Flag | Default | Meaning |
|------|---------|---------|
| `--port` | `3131` | HTTP port for the TV browser |
| `--profile` | `gaming` | Initial profile (`gaming` or `cinema`) |
| `--fps` | `60` | Target framerate (`30` for 30 Hz TVs or `60` for 60 Hz TVs) |
| `--encoder` | `auto` | `vah264enc`, `nvh264enc` or `x264enc` |
| `--bitrate` | `0` | Video bitrate in kbps, `0` uses the profile default |

## How it works

| Piece | Responsibility |
|-------|----------------|
| `internal/worker` | Supervised child process: ScreenCast portal, PipeWire, GStreamer `webrtcbin`. A crash restarts the child, not the server. |
| `internal/stream` | Encoder detection (VA-API, NVENC, x264), pipeline builder, SDP bandwidth line |
| `internal/server` | HTTP, WebSocket signaling, profile and niri control endpoints |
| `internal/niri` | `niri msg action` wrapper for dynamic cast window or monitor |
| `internal/web` | Single file viewer embedded in the binary |

The encoder is chosen in this order: `vah264enc` (VA-API, accepts DMA-BUF frames from PipeWire), `nvh264enc`, `x264enc`.

## Switching what is shared

With the dynamic cast target, switch the shared surface without reconnecting the TV:

```
niri msg action set-dynamic-cast-window
niri msg action set-dynamic-cast-monitor
niri msg action clear-dynamic-cast-target
```

## Known limits

- A 60 Hz TV panel caps the useful frame rate at 60 fps.
- 4K at 60 fps may exceed what a TV browser can decode in real time. Use `gaming` for latency and `cinema` for quality.
- Wi-Fi quality decides latency. A 5 GHz network close to the router is strongly recommended.
- The TV viewer page is a draft without a design direction.

## License

MIT, see [LICENSE](LICENSE).
