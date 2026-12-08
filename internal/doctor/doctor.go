package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Status represents the outcome of a single diagnostic check.
type Status string

const (
	StatusOK   Status = "OK"
	StatusWarn Status = "WARN"
	StatusFail Status = "FAIL"
)

// CheckResult holds the result of one environment diagnostic check.
type CheckResult struct {
	Name    string
	Status  Status
	Detail  string
	FixHint string
}

// Probe abstracts external system lookups for unit testing.
type Probe struct {
	LookPath   func(file string) (string, error)
	RunCommand func(ctx context.Context, name string, args ...string) ([]byte, error)
	FileExists func(path string) bool
}

func defaultProbe() Probe {
	return Probe{
		LookPath: exec.LookPath,
		RunCommand: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
		FileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
	}
}

// Run executes all niricast environment checks and returns the ordered results.
func Run(ctx context.Context, p *Probe) []CheckResult {
	pr := defaultProbe()
	if p != nil {
		if p.LookPath != nil {
			pr.LookPath = p.LookPath
		}
		if p.RunCommand != nil {
			pr.RunCommand = p.RunCommand
		}
		if p.FileExists != nil {
			pr.FileExists = p.FileExists
		}
	}

	var results []CheckResult
	results = append(results, checkNiri(ctx, pr))
	results = append(results, checkPythonGI(ctx, pr))
	results = append(results, checkGStreamerPlugins(ctx, pr))
	results = append(results, checkEncoder(ctx, pr))
	results = append(results, checkVKMS(pr))
	results = append(results, checkDynamicCast(ctx, pr))
	return results
}

// HasFailures reports whether any check returned StatusFail.
func HasFailures(results []CheckResult) bool {
	for _, r := range results {
		if r.Status == StatusFail {
			return true
		}
	}
	return false
}

// FormatReport renders a human-readable checklist of diagnostic results.
func FormatReport(results []CheckResult) string {
	var b strings.Builder
	for _, r := range results {
		fmt.Fprintf(&b, "[%s] %s: %s\n", r.Status, r.Name, r.Detail)
		if r.FixHint != "" && r.Status != StatusOK {
			fmt.Fprintf(&b, "       fix: %s\n", r.FixHint)
		}
	}
	return b.String()
}

func checkNiri(ctx context.Context, pr Probe) CheckResult {
	if _, err := pr.LookPath("niri"); err != nil {
		return CheckResult{
			Name:    "niri",
			Status:  StatusFail,
			Detail:  "niri binary not found in PATH",
			FixHint: "Run niricast inside a Niri Wayland session.",
		}
	}
	out, err := pr.RunCommand(ctx, "niri", "--version")
	if err != nil {
		return CheckResult{
			Name:    "niri",
			Status:  StatusFail,
			Detail:  fmt.Sprintf("niri --version failed: %v", err),
			FixHint: "Verify your Niri installation.",
		}
	}
	return CheckResult{
		Name:   "niri",
		Status: StatusOK,
		Detail: strings.TrimSpace(string(out)),
	}
}

func checkPythonGI(ctx context.Context, pr Probe) CheckResult {
	if _, err := pr.LookPath("python3"); err != nil {
		return CheckResult{
			Name:    "python3-gobject",
			Status:  StatusFail,
			Detail:  "python3 not found in PATH",
			FixHint: "Install python and python-gobject.",
		}
	}
	_, err := pr.RunCommand(
		ctx,
		"python3",
		"-c",
		"import gi; gi.require_version('Gst','1.0'); gi.require_version('GstWebRTC','1.0'); from gi.repository import Gst, GstWebRTC",
	)
	if err != nil {
		return CheckResult{
			Name:    "python3-gobject",
			Status:  StatusFail,
			Detail:  "PyGObject or GstWebRTC bindings missing",
			FixHint: "sudo pacman -S python-gobject gst-plugins-bad",
		}
	}
	return CheckResult{
		Name:   "python3-gobject",
		Status: StatusOK,
		Detail: "GI + Gst + GstWebRTC available",
	}
}

func checkGStreamerPlugins(ctx context.Context, pr Probe) CheckResult {
	required := []string{"pipewiresrc", "webrtcbin", "rtph264pay", "h264parse"}
	var missing []string
	for _, plugin := range required {
		if _, err := pr.RunCommand(ctx, "gst-inspect-1.0", plugin); err != nil {
			missing = append(missing, plugin)
		}
	}
	if len(missing) > 0 {
		return CheckResult{
			Name:    "gstreamer-plugins",
			Status:  StatusFail,
			Detail:  "missing plugins: " + strings.Join(missing, ", "),
			FixHint: "sudo pacman -S gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad gst-plugin-pipewire",
		}
	}
	return CheckResult{
		Name:   "gstreamer-plugins",
		Status: StatusOK,
		Detail: "pipewiresrc, webrtcbin, rtph264pay, h264parse available",
	}
}

func checkEncoder(ctx context.Context, pr Probe) CheckResult {
	for _, enc := range []string{"vah264enc", "nvh264enc", "x264enc"} {
		if _, err := pr.RunCommand(ctx, "gst-inspect-1.0", enc); err == nil {
			return CheckResult{
				Name:   "h264-encoder",
				Status: StatusOK,
				Detail: enc + " available",
			}
		}
	}
	return CheckResult{
		Name:    "h264-encoder",
		Status:  StatusFail,
		Detail:  "no H.264 encoder found (vah264enc, nvh264enc, or x264enc)",
		FixHint: "sudo pacman -S gst-plugin-va gst-plugins-ugly",
	}
}

func checkVKMS(pr Probe) CheckResult {
	loaded := pr.FileExists("/sys/module/vkms")
	persisted := pr.FileExists("/etc/modules-load.d/vkms.conf")
	switch {
	case loaded && persisted:
		return CheckResult{
			Name:   "extended-tv-vkms",
			Status: StatusOK,
			Detail: "vkms loaded and persisted in /etc/modules-load.d/vkms.conf",
		}
	case loaded:
		return CheckResult{
			Name:    "extended-tv-vkms",
			Status:  StatusWarn,
			Detail:  "vkms loaded for this session, but not persisted across reboots",
			FixHint: "echo vkms | sudo tee /etc/modules-load.d/vkms.conf",
		}
	default:
		return CheckResult{
			Name:    "extended-tv-vkms",
			Status:  StatusWarn,
			Detail:  "vkms not loaded (optional; needed only for Extended TV Display Virtual-1)",
			FixHint: "sudo modprobe vkms && echo vkms | sudo tee /etc/modules-load.d/vkms.conf",
		}
	}
}

func checkDynamicCast(ctx context.Context, pr Probe) CheckResult {
	out, err := pr.RunCommand(ctx, "niri", "msg", "-j", "casts")
	if err != nil {
		return CheckResult{
			Name:   "niri-dynamic-cast",
			Status: StatusOK,
			Detail: "no active Niri cast session to inspect",
		}
	}
	var casts []struct {
		IsDynamicTarget bool `json:"is_dynamic_target"`
		IsActive        bool `json:"is_active"`
	}
	if err := json.Unmarshal(out, &casts); err != nil || len(casts) == 0 {
		return CheckResult{
			Name:   "niri-dynamic-cast",
			Status: StatusOK,
			Detail: "no active Niri cast session",
		}
	}
	for _, c := range casts {
		if c.IsActive && !c.IsDynamicTarget {
			return CheckResult{
				Name:    "niri-dynamic-cast",
				Status:  StatusWarn,
				Detail:  "active cast is not using 'niri Dynamic Cast Target'; window/monitor switching will not apply",
				FixHint: "Run niricast --reset-portal (or click Re-pick Portal Source in /control) and select 'niri Dynamic Cast Target'",
			}
		}
	}
	return CheckResult{
		Name:   "niri-dynamic-cast",
		Status: StatusOK,
		Detail: "active cast supports dynamic target switching",
	}
}
