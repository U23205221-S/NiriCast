// Package pyenv locates a Python interpreter able to run the media worker.
package pyenv

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// SystemPython is the distribution interpreter, where python-gobject packages install PyGObject.
const SystemPython = "/usr/bin/python3"

// probeScript mirrors the imports of internal/worker/gst_worker.py.
const probeScript = `import gi
for name, version in (("Gio", "2.0"), ("GLib", "2.0"), ("Gst", "1.0"), ("GstSdp", "1.0"), ("GstWebRTC", "1.0")):
    gi.require_version(name, version)
from gi.repository import Gio, GLib, Gst, GstSdp, GstWebRTC
`

const probeTimeout = 10 * time.Second

// ErrNoUsablePython means no candidate interpreter could import the required bindings.
var ErrNoUsablePython = errors.New("no python3 with PyGObject and GstWebRTC bindings found")

// LookPathFunc resolves an executable name to a path.
type LookPathFunc func(file string) (string, error)

// RunFunc runs a command and reports whether it succeeded.
type RunFunc func(ctx context.Context, name string, args ...string) ([]byte, error)

// Resolve returns the first interpreter that can import the worker bindings. The python3 from PATH
// goes first so wrapped installs (such as the Nix package) keep their own environment; SystemPython
// covers a PATH led by an interpreter without PyGObject (such as Homebrew). Nil functions use os/exec.
func Resolve(ctx context.Context, lookPath LookPathFunc, run RunFunc) (string, error) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if run == nil {
		run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		}
	}

	var candidates []string
	if p, err := lookPath("python3"); err == nil {
		candidates = append(candidates, p)
	}
	if len(candidates) == 0 || candidates[0] != SystemPython {
		candidates = append(candidates, SystemPython)
	}
	var failures []string
	for _, python := range candidates {
		probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
		out, err := run(probeCtx, python, "-c", probeScript)
		cancel()
		if err == nil {
			return python, nil
		}
		failures = append(failures, fmt.Sprintf("%s: %s", python, lastLine(out, err)))
	}
	return "", fmt.Errorf("%w (%s)", ErrNoUsablePython, strings.Join(failures, "; "))
}

// lastLine returns the final output line, where Python prints the exception, or err when there is none.
func lastLine(out []byte, err error) string {
	text := strings.TrimSpace(string(out))
	if text == "" {
		return err.Error()
	}
	return text[strings.LastIndexByte(text, '\n')+1:]
}
