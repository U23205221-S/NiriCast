package doctor_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/doctor"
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
