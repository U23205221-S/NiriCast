package niri

import (
	"context"
	"fmt"
	"os/exec"
)

// Runner executes a niri CLI command and returns its combined output.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Controller wraps niri IPC commands for dynamic screencast target control.
type Controller struct {
	run Runner
}

// NewController constructs a Controller with the given Runner, defaulting to `niri`.
func NewController(run Runner) *Controller {
	if run == nil {
		run = DefaultRunner
	}
	return &Controller{run: run}
}

// DefaultRunner invokes the system `niri` binary.
func DefaultRunner(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "niri", args...)
	return cmd.CombinedOutput()
}

// SetDynamicCastWindow switches the active niri dynamic cast stream to the currently focused window.
func (c *Controller) SetDynamicCastWindow(ctx context.Context) error {
	out, err := c.run(ctx, "msg", "action", "set-dynamic-cast-window")
	if err != nil {
		return fmt.Errorf("niri set-dynamic-cast-window: %w (%s)", err, string(out))
	}
	return nil
}

// SetDynamicCastMonitor switches the active niri dynamic cast stream to the currently focused monitor.
func (c *Controller) SetDynamicCastMonitor(ctx context.Context) error {
	out, err := c.run(ctx, "msg", "action", "set-dynamic-cast-monitor")
	if err != nil {
		return fmt.Errorf("niri set-dynamic-cast-monitor: %w (%s)", err, string(out))
	}
	return nil
}

// ClearDynamicCastTarget clears the active niri dynamic cast target so nothing is shown.
func (c *Controller) ClearDynamicCastTarget(ctx context.Context) error {
	out, err := c.run(ctx, "msg", "action", "clear-dynamic-cast-target")
	if err != nil {
		return fmt.Errorf("niri clear-dynamic-cast-target: %w (%s)", err, string(out))
	}
	return nil
}
