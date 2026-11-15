package niri

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
)

// Runner executes a niri CLI command and returns its combined output.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Window describes an open window reported by `niri msg -j windows`.
type Window struct {
	ID          uint64 `json:"id"`
	Title       string `json:"title"`
	AppID       string `json:"app_id"`
	WorkspaceID uint64 `json:"workspace_id"`
	IsFocused   bool   `json:"is_focused"`
}

// Output describes a connected display reported by `niri msg -j outputs`.
type Output struct {
	Name   string `json:"name"`
	Make   string `json:"make"`
	Model  string `json:"model"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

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
	return c.SetDynamicCastWindowID(ctx, 0)
}

// SetDynamicCastWindowID switches the active niri dynamic cast stream to a specific window ID (or focused window when id == 0).
func (c *Controller) SetDynamicCastWindowID(ctx context.Context, id uint64) error {
	args := []string{"msg", "action", "set-dynamic-cast-window"}
	if id > 0 {
		args = append(args, "--id", strconv.FormatUint(id, 10))
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return fmt.Errorf("niri set-dynamic-cast-window: %w (%s)", err, string(out))
	}
	return nil
}

// SetDynamicCastMonitor switches the active niri dynamic cast stream to the currently focused monitor.
func (c *Controller) SetDynamicCastMonitor(ctx context.Context) error {
	return c.SetDynamicCastMonitorName(ctx, "")
}

// SetDynamicCastMonitorName switches the active niri dynamic cast stream to the named output (or focused output when empty).
func (c *Controller) SetDynamicCastMonitorName(ctx context.Context, output string) error {
	args := []string{"msg", "action", "set-dynamic-cast-monitor"}
	if output != "" {
		args = append(args, output)
	}
	out, err := c.run(ctx, args...)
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

// ListWindows returns the open niri windows sorted with the focused window first.
func (c *Controller) ListWindows(ctx context.Context) ([]Window, error) {
	out, err := c.run(ctx, "msg", "-j", "windows")
	if err != nil {
		return nil, fmt.Errorf("niri list windows: %w (%s)", err, string(out))
	}
	var windows []Window
	if err := json.Unmarshal(out, &windows); err != nil {
		return nil, fmt.Errorf("niri parse windows json: %w", err)
	}
	sort.Slice(windows, func(i, j int) bool {
		if windows[i].IsFocused != windows[j].IsFocused {
			return windows[i].IsFocused
		}
		return windows[i].ID < windows[j].ID
	})
	return windows, nil
}

// ListOutputs returns the connected niri outputs sorted by output name.
func (c *Controller) ListOutputs(ctx context.Context) ([]Output, error) {
	out, err := c.run(ctx, "msg", "-j", "outputs")
	if err != nil {
		return nil, fmt.Errorf("niri list outputs: %w (%s)", err, string(out))
	}
	var raw map[string]struct {
		Name    string `json:"name"`
		Make    string `json:"make"`
		Model   string `json:"model"`
		Logical *struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"logical"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("niri parse outputs json: %w", err)
	}
	outputs := make([]Output, 0, len(raw))
	for k, v := range raw {
		name := v.Name
		if name == "" {
			name = k
		}
		item := Output{
			Name:  name,
			Make:  v.Make,
			Model: v.Model,
		}
		if v.Logical != nil {
			item.Width = v.Logical.Width
			item.Height = v.Logical.Height
		}
		outputs = append(outputs, item)
	}
	sort.Slice(outputs, func(i, j int) bool {
		return outputs[i].Name < outputs[j].Name
	})
	return outputs, nil
}
