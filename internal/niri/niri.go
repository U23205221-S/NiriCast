package niri

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

func validateNiriArg(field, val string) error {
	if strings.HasPrefix(val, "-") {
		return fmt.Errorf("invalid %s %q: must not start with '-'", field, val)
	}
	for _, r := range val {
		if r < 0x20 || r == 0x7f || r == ' ' || r == '\t' {
			return fmt.Errorf("invalid %s %q: contains whitespace or control characters", field, val)
		}
	}
	return nil
}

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
	Active bool   `json:"active"`
}

// Cast describes an active or pending PipeWire screencast reported by `niri msg -j casts`.
type Cast struct {
	StreamID        uint64  `json:"stream_id"`
	SessionID       uint64  `json:"session_id"`
	IsDynamicTarget bool    `json:"is_dynamic_target"`
	IsActive        bool    `json:"is_active"`
	PWNodeID        *uint32 `json:"pw_node_id"`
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
		if err := validateNiriArg("output", output); err != nil {
			return fmt.Errorf("niri set-dynamic-cast-monitor: %w", err)
		}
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
			item.Active = true
		}
		outputs = append(outputs, item)
	}
	sort.Slice(outputs, func(i, j int) bool {
		return outputs[i].Name < outputs[j].Name
	})
	return outputs, nil
}

// MoveWindowToMonitor moves a window (or the focused window when id == 0) to the target output.
func (c *Controller) MoveWindowToMonitor(ctx context.Context, id uint64, output string) error {
	if output == "" {
		return fmt.Errorf("niri move-window-to-monitor: output name is required")
	}
	if err := validateNiriArg("output", output); err != nil {
		return fmt.Errorf("niri move-window-to-monitor: %w", err)
	}
	args := []string{"msg", "action", "move-window-to-monitor"}
	if id > 0 {
		args = append(args, "--id", strconv.FormatUint(id, 10))
	}
	args = append(args, output)
	out, err := c.run(ctx, args...)
	if err != nil {
		return fmt.Errorf("niri move-window-to-monitor: %w (%s)", err, string(out))
	}
	return nil
}

// SetOutputEnabled turns a niri output on or off without modifying config.kdl.
func (c *Controller) SetOutputEnabled(ctx context.Context, output string, enabled bool) error {
	if output == "" {
		return fmt.Errorf("niri output: output name is required")
	}
	if err := validateNiriArg("output", output); err != nil {
		return fmt.Errorf("niri output: %w", err)
	}
	state := "off"
	if enabled {
		state = "on"
	}
	out, err := c.run(ctx, "msg", "output", output, state)
	if err != nil {
		return fmt.Errorf("niri output %s %s: %w (%s)", output, state, err, string(out))
	}
	return nil
}

// SetOutputMode temporarily sets the resolution/refresh mode for a niri output (e.g. "1920x1080@60.000").
func (c *Controller) SetOutputMode(ctx context.Context, output string, mode string) error {
	if output == "" || mode == "" {
		return fmt.Errorf("niri output mode: output and mode are required")
	}
	if err := validateNiriArg("output", output); err != nil {
		return fmt.Errorf("niri output mode: %w", err)
	}
	if err := validateNiriArg("mode", mode); err != nil {
		return fmt.Errorf("niri output mode: %w", err)
	}
	out, err := c.run(ctx, "msg", "output", output, "mode", mode)
	if err != nil {
		return fmt.Errorf("niri output %s mode %s: %w (%s)", output, mode, err, string(out))
	}
	return nil
}

// ListCasts returns the screencast sessions reported by `niri msg -j casts`.
func (c *Controller) ListCasts(ctx context.Context) ([]Cast, error) {
	out, err := c.run(ctx, "msg", "-j", "casts")
	if err != nil {
		return nil, fmt.Errorf("niri list casts: %w (%s)", err, string(out))
	}
	var casts []Cast
	if err := json.Unmarshal(out, &casts); err != nil {
		return nil, fmt.Errorf("niri parse casts json: %w", err)
	}
	return casts, nil
}

// EnsureDynamicCastTarget assigns the focused monitor when Niri has a pending dynamic cast
// waiting with no PipeWire node ("delaying dynamic cast until target is set").
func (c *Controller) EnsureDynamicCastTarget(ctx context.Context) (bool, error) {
	casts, err := c.ListCasts(ctx)
	if err != nil {
		return false, err
	}
	for _, cast := range casts {
		if cast.IsDynamicTarget && !cast.IsActive && cast.PWNodeID == nil {
			if err := c.SetDynamicCastMonitor(ctx); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}
