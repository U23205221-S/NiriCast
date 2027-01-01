package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/U23205221-S/NiriCast/internal/pyenv"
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

// packages names what each check needs under one package manager.
// Keep the names in step with install_deps in install.sh.
type packages struct {
	binary, install          string
	python, plugins, encoder string
}

var packageManagers = []packages{
	{
		binary: "pacman", install: "sudo pacman -S",
		python:  "python-gobject gst-plugins-bad",
		plugins: "gstreamer gst-plugins-base gst-plugins-good gst-plugins-bad gst-plugin-pipewire libnice",
		encoder: "gst-plugin-va gst-plugins-ugly",
	},
	{
		binary: "dnf", install: "sudo dnf install",
		python:  "python3-gobject gstreamer1-plugins-bad-free",
		plugins: "gstreamer1 gstreamer1-plugins-base gstreamer1-plugins-good gstreamer1-plugins-bad-free pipewire-gstreamer libnice-gstreamer1",
		encoder: "gstreamer1-plugins-bad-free gstreamer1-plugins-ugly (the second one needs RPM Fusion)",
	},
	{
		binary: "apt-get", install: "sudo apt-get install",
		python:  "python3-gi gir1.2-gst-plugins-bad-1.0",
		plugins: "gstreamer1.0-tools gstreamer1.0-plugins-base gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-gl gstreamer1.0-nice gstreamer1.0-pipewire",
		encoder: "gstreamer1.0-plugins-bad gstreamer1.0-plugins-ugly",
	},
	{
		binary: "zypper", install: "sudo zypper install",
		python:  "python3-gobject typelib-1_0-GstWebRTC-1_0",
		plugins: "gstreamer-utils gstreamer-plugins-base gstreamer-plugins-good gstreamer-plugins-bad gstreamer-plugin-pipewire gstreamer-libnice",
		encoder: "gstreamer-plugins-bad gstreamer-plugins-ugly",
	},
	{
		binary: "xbps-install", install: "sudo xbps-install -S",
		python:  "python3-gobject gst-plugins-bad1",
		plugins: "gstreamer1 gst-plugins-base1 gst-plugins-good1 gst-plugins-bad1 gstreamer1-pipewire libnice",
		encoder: "gst-plugins-bad1 gst-plugins-ugly1",
	},
}

// installHint returns the install command for the first package manager found on this system.
func installHint(pr Probe, pick func(packages) string) string {
	for _, pm := range packageManagers {
		if _, err := pr.LookPath(pm.binary); err == nil {
			return pm.install + " " + pick(pm)
		}
	}
	return "Install PyGObject, the GStreamer base/good/bad/PipeWire plugins, and an H.264 encoder with your package manager."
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
	python, err := pyenv.Resolve(ctx, pr.LookPath, pr.RunCommand)
	if err != nil {
		return CheckResult{
			Name:    "python3-gobject",
			Status:  StatusFail,
			Detail:  err.Error(),
			FixHint: installHint(pr, func(p packages) string { return p.python }),
		}
	}
	return CheckResult{
		Name:   "python3-gobject",
		Status: StatusOK,
		Detail: fmt.Sprintf("GI + Gst + GstWebRTC available (%s)", python),
	}
}

func checkGStreamerPlugins(ctx context.Context, pr Probe) CheckResult {
	// webrtcbin registers without its ICE, DTLS and SRTP elements but cannot connect, so check them too.
	required := []string{"pipewiresrc", "glupload", "webrtcbin", "nicesink", "dtlsenc", "srtpenc", "rtph264pay", "h264parse", "opusenc", "capssetter"}
	var missing []string
	for _, plugin := range required {
		if _, err := pr.RunCommand(ctx, "gst-inspect-1.0", "--exists", plugin); err != nil {
			missing = append(missing, plugin)
		}
	}
	if len(missing) > 0 {
		return CheckResult{
			Name:    "gstreamer-plugins",
			Status:  StatusFail,
			Detail:  "missing plugins: " + strings.Join(missing, ", "),
			FixHint: installHint(pr, func(p packages) string { return p.plugins }),
		}
	}
	return CheckResult{
		Name:   "gstreamer-plugins",
		Status: StatusOK,
		Detail: strings.Join(required, ", ") + " available",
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
		FixHint: installHint(pr, func(p packages) string { return p.encoder }),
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
