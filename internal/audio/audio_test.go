package audio_test

import (
	"context"
	"strings"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/audio"
)

func TestControllerEnableAndDisableTVOnly(t *testing.T) {
	var calls [][]string
	ctrl := audio.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		cmd := strings.Join(args, " ")
		switch {
		case cmd == "get-default-sink":
			return []byte("alsa_output.speaker\n"), nil
		case strings.HasPrefix(cmd, "load-module module-null-sink"):
			return []byte("42\n"), nil
		case cmd == "list short sink-inputs":
			return []byte("101\t55\t48\tPipeWire\tfloat32le 2ch 48000Hz\n102\t55\t49\tPipeWire\tfloat32le 2ch 48000Hz\n"), nil
		default:
			return nil, nil
		}
	})

	monitor, err := ctrl.EnableTVOnly(context.Background())
	if err != nil {
		t.Fatalf("EnableTVOnly() error = %v", err)
	}
	if monitor != audio.TVSinkMonitor {
		t.Fatalf("monitor = %q, want %q", monitor, audio.TVSinkMonitor)
	}
	if !ctrl.Enabled() {
		t.Fatal("expected ctrl.Enabled() = true after EnableTVOnly")
	}

	// Idempotent second enable must not load another module.
	beforeSecond := len(calls)
	monitor2, err := ctrl.EnableTVOnly(context.Background())
	if err != nil || monitor2 != audio.TVSinkMonitor || len(calls) != beforeSecond {
		t.Fatalf("second EnableTVOnly() should be idempotent, got monitor=%q err=%v calls delta=%d", monitor2, err, len(calls)-beforeSecond)
	}

	if err := ctrl.DisableTVOnly(context.Background()); err != nil {
		t.Fatalf("DisableTVOnly() error = %v", err)
	}
	if ctrl.Enabled() {
		t.Fatal("expected ctrl.Enabled() = false after DisableTVOnly")
	}

	joined := make([]string, 0, len(calls))
	for _, c := range calls {
		joined = append(joined, strings.Join(c, " "))
	}
	all := strings.Join(joined, "\n")

	required := []string{
		"get-default-sink",
		"load-module module-null-sink sink_name=niricast_tv sink_properties=device.description=NiriCast_TV",
		"set-default-sink niricast_tv",
		"move-sink-input 101 niricast_tv",
		"move-sink-input 102 niricast_tv",
		"set-default-sink alsa_output.speaker",
		"move-sink-input 101 alsa_output.speaker",
		"move-sink-input 102 alsa_output.speaker",
		"unload-module 42",
	}
	for _, want := range required {
		if !strings.Contains(all, want) {
			t.Errorf("pactl calls missing %q\nall calls:\n%s", want, all)
		}
	}
}

func TestControllerEnableAndDisableWithEasyEffectsSink(t *testing.T) {
	var calls [][]string
	ctrl := audio.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		cmd := strings.Join(args, " ")
		switch cmd {
		case "list short sinks":
			return []byte("34\teasyeffects_sink\tPipeWire\tfloat32le 2ch 48000Hz\tRUNNING\n90\talsa_output.speaker\tPipeWire\ts32le 2ch 48000Hz\tRUNNING\n"), nil
		case "get-default-sink":
			return []byte("alsa_output.speaker\n"), nil
		case "get-sink-mute alsa_output.speaker":
			return []byte("Mute: no\n"), nil
		default:
			return nil, nil
		}
	})

	monitor, err := ctrl.EnableTVOnly(context.Background())
	if err != nil {
		t.Fatalf("EnableTVOnly() error = %v", err)
	}
	if monitor != "easyeffects_sink.monitor" {
		t.Fatalf("monitor = %q, want easyeffects_sink.monitor", monitor)
	}
	if !ctrl.Enabled() {
		t.Fatal("expected ctrl.Enabled() = true")
	}

	if err := ctrl.DisableTVOnly(context.Background()); err != nil {
		t.Fatalf("DisableTVOnly() error = %v", err)
	}
	if ctrl.Enabled() {
		t.Fatal("expected ctrl.Enabled() = false")
	}

	joined := make([]string, 0, len(calls))
	for _, c := range calls {
		joined = append(joined, strings.Join(c, " "))
	}
	all := strings.Join(joined, "\n")

	for _, want := range []string{
		"set-sink-mute alsa_output.speaker 1",
		"set-sink-mute alsa_output.speaker 0",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("pactl calls missing %q\nall calls:\n%s", want, all)
		}
	}
	if strings.Contains(all, "module-null-sink") {
		t.Errorf("should not create module-null-sink when easyeffects_sink is active:\n%s", all)
	}
}

func TestRemoveStaleSinkUnloadsOnlyNiriCastModules(t *testing.T) {
	var unloaded []string
	ctrl := audio.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		if args[0] == "unload-module" {
			unloaded = append(unloaded, args[1])
			return nil, nil
		}
		return []byte("7\tmodule-null-sink\tsink_name=other\n" +
			"8\tmodule-null-sink\tsink_name=niricast_tv sink_properties=device.description=NiriCast_TV\n" +
			"9\tmodule-loopback\tsource=niricast_tv.monitor\n"), nil
	})
	if err := ctrl.RemoveStaleSink(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(unloaded, ",") != "8" {
		t.Fatalf("unloaded modules = %v, want [8]", unloaded)
	}
}
