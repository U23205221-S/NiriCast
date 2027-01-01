package audio

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
)

const (
	// TVSinkName is the PipeWire/PulseAudio virtual null-sink created while TV Audio Only is active.
	TVSinkName = "niricast_tv"
	// TVSinkMonitor is the monitor source captured by GStreamer pulsesrc when TV Audio Only is active.
	TVSinkMonitor = TVSinkName + ".monitor"
)

var dspSinkNames = []string{
	"easyeffects_sink",
	"jamesdsp_sink",
	"PulseEffects_apps",
}

// Runner executes a pactl command and returns its combined output.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// Controller manages TV-only audio routing over PipeWire/PulseAudio without playing out of
// the laptop speakers, restoring the previous audio state on disable or process exit.
// When an upstream DSP sink (such as EasyEffects) owns application streams, it mutes the
// downstream physical output sink and captures the unmuted DSP sink monitor instead.
type Controller struct {
	mu           sync.Mutex
	run          Runner
	enabled      bool
	activeMon    string
	moduleID     string
	prevSink     string
	mutedSink    string
	wasMutedPrev bool
}

// NewController constructs a Controller using pactl by default.
func NewController(run Runner) *Controller {
	if run == nil {
		run = defaultPactlRunner
	}
	return &Controller{run: run}
}

func defaultPactlRunner(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "pactl", args...).CombinedOutput()
}

// Enabled reports whether TV Audio Only routing is currently active.
func (c *Controller) Enabled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enabled
}

// RemoveStaleSink unloads virtual TV sinks left behind by an instance that was killed before it could
// restore audio; otherwise sound keeps going to a sink nobody hears. Call it only when no other
// instance is running.
func (c *Controller) RemoveStaleSink(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.enabled {
		return nil
	}
	out, err := c.run(ctx, "list", "short", "modules")
	if err != nil {
		return fmt.Errorf("list audio modules: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "module-null-sink" || !slices.Contains(fields[2:], "sink_name="+TVSinkName) {
			continue
		}
		if out, err := c.run(ctx, "unload-module", fields[0]); err != nil {
			return fmt.Errorf("unload stale TV audio sink: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// EnableTVOnly routes system audio exclusively to the Smart TV monitor source and silences
// the laptop speakers, returning the PipeWire/PulseAudio monitor device to capture.
func (c *Controller) EnableTVOnly(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.enabled && c.activeMon != "" {
		return c.activeMon, nil
	}

	var prevDefault string
	if out, err := c.run(ctx, "get-default-sink"); err == nil {
		prev := strings.TrimSpace(string(out))
		if prev != "" && prev != TVSinkName {
			prevDefault = prev
		}
	}

	// If an upstream DSP sink (e.g. EasyEffects) is active, it intercepts playback streams and
	// routes directly to the physical output sink. Mute the downstream physical sink and capture
	// the unmuted DSP sink monitor so the laptop stays silent while the TV receives full audio.
	if dspSink, fallbackPhys := c.detectActiveDSPSinkLocked(ctx); dspSink != "" {
		physSink := prevDefault
		if physSink == "" || isDSPSink(physSink) {
			physSink = fallbackPhys
		}
		if physSink != "" {
			wasMuted := false
			if out, err := c.run(ctx, "get-sink-mute", physSink); err == nil {
				wasMuted = strings.Contains(strings.ToLower(string(out)), "yes")
			}
			if out, err := c.run(ctx, "set-sink-mute", physSink, "1"); err != nil {
				return "", fmt.Errorf("mute physical sink %s: %w (%s)", physSink, err, strings.TrimSpace(string(out)))
			}
			c.mutedSink = physSink
			c.wasMutedPrev = wasMuted
		}
		c.activeMon = dspSink + ".monitor"
		c.enabled = true
		return c.activeMon, nil
	}

	c.prevSink = prevDefault
	modOut, err := c.run(ctx,
		"load-module", "module-null-sink",
		"sink_name="+TVSinkName,
		"sink_properties=device.description=NiriCast_TV",
	)
	if err != nil {
		return "", fmt.Errorf("create virtual TV audio sink: %w (%s)", err, strings.TrimSpace(string(modOut)))
	}
	modID := strings.TrimSpace(string(modOut))
	if modID == "" {
		return "", fmt.Errorf("create virtual TV audio sink: empty module id")
	}

	if out, err := c.run(ctx, "set-default-sink", TVSinkName); err != nil {
		_, _ = c.run(ctx, "unload-module", modID)
		return "", fmt.Errorf("set default sink to %s: %w (%s)", TVSinkName, err, strings.TrimSpace(string(out)))
	}

	c.moveActiveInputsLocked(ctx, TVSinkName)
	c.moduleID = modID
	c.activeMon = TVSinkMonitor
	c.enabled = true
	return c.activeMon, nil
}

// DisableTVOnly restores the previous default output sink or physical sink mute state
// and unloads any temporary virtual sink created by EnableTVOnly.
func (c *Controller) DisableTVOnly(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.enabled && c.moduleID == "" && c.mutedSink == "" {
		return nil
	}

	var firstErr error
	if c.mutedSink != "" {
		if !c.wasMutedPrev {
			if out, err := c.run(ctx, "set-sink-mute", c.mutedSink, "0"); err != nil {
				firstErr = fmt.Errorf("unmute physical sink %s: %w (%s)", c.mutedSink, err, strings.TrimSpace(string(out)))
			}
		}
	}

	if c.prevSink != "" {
		_, _ = c.run(ctx, "set-default-sink", c.prevSink)
		c.moveActiveInputsLocked(ctx, c.prevSink)
	}
	if c.moduleID != "" {
		if out, err := c.run(ctx, "unload-module", c.moduleID); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("unload virtual TV audio sink: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}

	c.enabled = false
	c.activeMon = ""
	c.moduleID = ""
	c.prevSink = ""
	c.mutedSink = ""
	c.wasMutedPrev = false
	return firstErr
}

func (c *Controller) detectActiveDSPSinkLocked(ctx context.Context) (dspSink string, physicalSink string) {
	out, err := c.run(ctx, "list", "short", "sinks")
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[1]
		state := ""
		if len(fields) >= 5 {
			state = strings.ToUpper(fields[len(fields)-1])
		}
		if isDSPSink(name) {
			if dspSink == "" || state == "RUNNING" {
				dspSink = name
			}
			continue
		}
		if name != TVSinkName && (physicalSink == "" || state == "RUNNING") {
			physicalSink = name
		}
	}
	return dspSink, physicalSink
}

func isDSPSink(name string) bool {
	for _, candidate := range dspSinkNames {
		if strings.EqualFold(name, candidate) {
			return true
		}
	}
	return false
}

func (c *Controller) moveActiveInputsLocked(ctx context.Context, targetSink string) {
	out, err := c.run(ctx, "list", "short", "sink-inputs")
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		_, _ = c.run(ctx, "move-sink-input", fields[0], targetSink)
	}
}
