# Contributing to NiriCast

Thanks for helping improve **NiriCast**!

## Development setup

1. Install Go 1.23+ and the Linux runtime dependencies (`gstreamer`, `gst-plugin-pipewire`, `gst-plugin-va`, `python-gobject`, `xdg-desktop-portal`, `xdg-desktop-portal-gnome`, `pipewire`).
2. Verify your environment:
   ```bash
   go run ./cmd/niricast doctor
   ```
3. Run the test suite:
   ```bash
   go vet ./...
   go test -count=1 -race ./...
   bash -n install.sh
   shellcheck install.sh
   python3 -m py_compile internal/worker/gst_worker.py
   ```

## Pull request guidelines

- Keep pull requests focused on a single behavior, bug fix, or improvement.
- Add or update unit tests alongside behavior changes.
- Use [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, `chore:`, `refactor:`).
- Ensure `go vet ./...` and `go test -count=1 -race ./...` pass before opening a PR.

## Reporting issues

Include the output of `niricast doctor`, your Linux distribution, GPU vendor, Niri version, and Smart TV model/browser so we can reproduce the issue quickly.
