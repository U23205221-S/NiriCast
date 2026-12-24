# Contributing to NiriCast™

Thank you for helping improve **NiriCast** (`niricast`) — a low-latency Niri (Wayland) screen caster to Smart TV browsers over WebRTC.

---

## Table of Contents

- [Issue-First Workflow](#issue-first-workflow)
- [AI-Assisted Contributions](#ai-assisted-contributions)
- [Label System](#label-system)
- [Development Setup](#development-setup)
- [Verification & Testing](#verification--testing)
- [Commit & Branch Conventions](#commit--branch-conventions)
- [Pull Request Rules](#pull-request-rules)
- [Code of Conduct](#code-of-conduct)

---

## Issue-First Workflow

For anything beyond trivial typo or doc fixes:

1. **Open an issue** describing the bug or feature before writing code.
2. **Include environment context** for bugs: `niricast doctor` output, Linux distribution, GPU vendor, Niri version, and Smart TV model/browser.
3. **Align on scope** with maintainers so implementation effort is not wasted on rejected designs.
4. **Reference the issue** in your PR body (`Closes #N`, `Fixes #N`, or non-closing `Refs #N`).

---

## AI-Assisted Contributions

AI assistance is allowed, but **you must understand and own the complete submission**. Before opening a PR:

- [ ] Confirm the change matches the agreed issue scope.
- [ ] Inspect every changed line yourself.
- [ ] Remove invented, unverifiable, or unrelated code and comments.
- [ ] Verify the root cause instead of masking symptoms.
- [ ] Run the full verification commands below and report observed results.
- [ ] Disclose material AI assistance in the PR description.
- [ ] Do **not** add `Co-Authored-By` or AI attribution trailers to commit messages.

---

## Label System

| Family | Labels |
|---|---|
| **Type** | `type:bug`, `type:feature`, `type:docs`, `type:refactor`, `type:chore`, `type:breaking-change` |
| **Status** | `status:needs-review`, `status:approved`, `status:needs-design`, `status:needs-info` |
| **Priority** | `priority:high`, `priority:medium`, `priority:low` |
| **Size** | `size:exception` (maintainer-approved exception above the 400 changed-line budget) |

---

## Development Setup

### Prerequisites

- Go 1.23+
- Linux Wayland session with `niri`, `pipewire`, `xdg-desktop-portal`, `xdg-desktop-portal-gnome`
- GStreamer (`gstreamer`, `gst-plugins-base`, `gst-plugins-good`, `gst-plugins-bad`, `gst-plugin-pipewire`, `gst-plugin-va`) and `python-gobject`

### Build and Run Locally

```bash
git clone https://github.com/U23205221-S/NiriCast.git
cd NiriCast
go run ./cmd/niricast doctor
go run ./cmd/niricast --open-control
```

---

## Verification & Testing

Run every applicable check before opening a PR:

```bash
go vet ./...
go test -count=1 -race ./...
python3 -m py_compile internal/worker/gst_worker.py
bash -n install.sh
shellcheck install.sh
```

- Add or update unit tests alongside behavior changes.
- Keep `internal/web/viewer.html` ES5-compatible for older Smart TV browsers (Samsung Tizen / LG webOS).

---

## Commit & Branch Conventions

### Conventional Commits

Commit messages and PR titles must follow [Conventional Commits](https://www.conventionalcommits.org/):

```text
^(build|chore|ci|docs|feat|fix|perf|refactor|revert|style|test)(\([a-z0-9._-]+\))?!?: .+
```

Examples:

```text
feat(stream): add live bitrate updates and output downscaling
fix(server): add WebSocket keepalive to stop idle GStreamer peers
docs(readme): align profile table and add trademark notice
```

For breaking changes, add `!` after the type/scope and include a `BREAKING CHANGE:` footer.

### Branch Naming

```text
^(feat|fix|chore|docs|style|refactor|perf|test|build|ci|revert)/[a-z0-9._-]+$
```

Examples: `feat/live-bitrate`, `fix/cinema-decoder-lag`, `docs/release-standards`.

---

## Pull Request Rules

### 400-Line Cognitive Load Budget

Keep PRs at or below **400 changed lines** (`additions + deletions`) so a reviewer can thoroughly review the change in one focused sitting. Split larger changes into **chained or stacked PRs** unless a maintainer approves `size:exception`.

### Work-Unit Commits

Group commits by deliverable behavior (code + tests + docs together), not by file type. Reverting one commit should cleanly revert one logical change.

### Pre-PR Checklist

- [ ] Linked issue (`Closes #N`, `Fixes #N`, or `Refs #N`)
- [ ] Within 400 changed lines (or split into chained PRs)
- [ ] Commits grouped by work unit using Conventional Commits
- [ ] `go vet ./...` and `go test -count=1 -race ./...` pass
- [ ] `python3 -m py_compile internal/worker/gst_worker.py` passes (when touching the worker)
- [ ] Documentation updated alongside user-facing changes
- [ ] Material AI assistance disclosed in the PR description

---

## Code of Conduct

Be respectful and constructive:

- Critique code, not people.
- Keep review feedback direct, kind, and actionable.
- Welcome newcomers and first-time Wayland/Niri contributors.
