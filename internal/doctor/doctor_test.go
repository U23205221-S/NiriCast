package doctor_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/doctor"
)

func TestDoctorRunHealthyAndWarn(t *testing.T) {
	probe := &doctor.Probe{
		LookPath: func(file string) (string, error) {
			return "/usr/bin/" + file, nil
		},
		RunCommand: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "niri" && len(args) == 1 && args[0] == "--version" {
				return []byte("niri 26.04\n"), nil
			}
			if name == "niri" && len(args) == 3 && args[2] == "casts" {
				return []byte(`[{"is_dynamic_target":false,"is_active":true}]`), nil
			}
			return []byte("ok"), nil
		},
		FileExists: func(path string) bool {
			return path == "/sys/module/vkms"
		},
	}

	results := doctor.Run(context.Background(), probe)
	if doctor.HasFailures(results) {
		t.Fatalf("expected no failures, got:\n%s", doctor.FormatReport(results))
	}
	report := doctor.FormatReport(results)
	if !strings.Contains(report, "[WARN] extended-tv-vkms") {
		t.Fatalf("expected vkms persistence warning in report:\n%s", report)
	}
	if !strings.Contains(report, "[WARN] niri-dynamic-cast") {
		t.Fatalf("expected dynamic cast warning in report:\n%s", report)
	}
}

func TestDoctorRunFailureWhenMissingDependencies(t *testing.T) {
	probe := &doctor.Probe{
		LookPath: func(string) (string, error) {
			return "", errors.New("not found")
		},
		RunCommand: func(context.Context, string, ...string) ([]byte, error) {
			return nil, errors.New("missing")
		},
		FileExists: func(string) bool { return false },
	}

	results := doctor.Run(context.Background(), probe)
	if !doctor.HasFailures(results) {
		t.Fatalf("expected failures when binaries and plugins are missing")
	}
}

func TestDoctorPythonFallsBackToSystemInterpreter(t *testing.T) {
	const brew = "/home/linuxbrew/.linuxbrew/bin/python3"
	for _, systemUsable := range []bool{true, false} {
		probe := &doctor.Probe{
			LookPath: func(string) (string, error) { return brew, nil },
			RunCommand: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name == "python3" || name == brew || (name == "/usr/bin/python3" && !systemUsable) {
					return nil, errors.New("No module named 'gi'")
				}
				return []byte("ok"), nil
			},
			FileExists: func(string) bool { return true },
		}
		report := doctor.FormatReport(doctor.Run(context.Background(), probe))
		want := "[FAIL] python3-gobject"
		if systemUsable {
			want = "[OK] python3-gobject: GI + Gst + GstWebRTC available (/usr/bin/python3)"
		}
		if !strings.Contains(report, want) {
			t.Fatalf("systemUsable=%v: expected %q in report:\n%s", systemUsable, want, report)
		}
	}
}

func TestDoctorHintsMatchThePackageManager(t *testing.T) {
	for manager, want := range map[string]string{
		"pacman":  "sudo pacman -S python-gobject",
		"dnf":     "sudo dnf install python3-gobject",
		"apt-get": "sudo apt-get install python3-gi",
		"":        "with your package manager",
	} {
		report := doctor.FormatReport(doctor.Run(context.Background(), &doctor.Probe{
			LookPath: func(file string) (string, error) {
				if file == manager {
					return "/usr/bin/" + file, nil
				}
				return "", errors.New("not found")
			},
			RunCommand: func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("missing") },
			FileExists: func(string) bool { return false },
		}))
		if !strings.Contains(report, want) {
			t.Errorf("manager %q: missing %q in\n%s", manager, want, report)
		}
		if manager != "pacman" && strings.Contains(report, "pacman") {
			t.Errorf("manager %q: report suggests pacman\n%s", manager, report)
		}
	}
}
