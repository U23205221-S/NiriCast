package niri_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/niri"
)

func TestControllerDynamicCastActions(t *testing.T) {
	tests := []struct {
		name     string
		call     func(c *niri.Controller, ctx context.Context) error
		wantArgs []string
		runErr   error
		wantErr  bool
	}{
		{
			name: "sets dynamic cast target to focused window",
			call: func(c *niri.Controller, ctx context.Context) error {
				return c.SetDynamicCastWindow(ctx)
			},
			wantArgs: []string{"msg", "action", "set-dynamic-cast-window"},
		},
		{
			name: "sets dynamic cast target to focused monitor",
			call: func(c *niri.Controller, ctx context.Context) error {
				return c.SetDynamicCastMonitor(ctx)
			},
			wantArgs: []string{"msg", "action", "set-dynamic-cast-monitor"},
		},
		{
			name: "clears dynamic cast target",
			call: func(c *niri.Controller, ctx context.Context) error {
				return c.ClearDynamicCastTarget(ctx)
			},
			wantArgs: []string{"msg", "action", "clear-dynamic-cast-target"},
		},
		{
			name: "propagates command execution failure",
			call: func(c *niri.Controller, ctx context.Context) error {
				return c.SetDynamicCastWindow(ctx)
			},
			wantArgs: []string{"msg", "action", "set-dynamic-cast-window"},
			runErr:   errors.New("niri socket unavailable"),
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotArgs []string
			ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
				gotArgs = append([]string(nil), args...)
				return nil, tt.runErr
			})

			err := tt.call(ctrl, context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(gotArgs, tt.wantArgs) {
				t.Fatalf("args = %v, want %v", gotArgs, tt.wantArgs)
			}
		})
	}
}

func TestControllerTargetedCastAndListing(t *testing.T) {
	t.Run("sets dynamic cast window by id", func(t *testing.T) {
		var gotArgs []string
		ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
			gotArgs = append([]string(nil), args...)
			return nil, nil
		})
		if err := ctrl.SetDynamicCastWindowID(context.Background(), 42); err != nil {
			t.Fatalf("SetDynamicCastWindowID error = %v", err)
		}
		want := []string{"msg", "action", "set-dynamic-cast-window", "--id", "42"}
		if !reflect.DeepEqual(gotArgs, want) {
			t.Fatalf("args = %v, want %v", gotArgs, want)
		}
	})

	t.Run("sets dynamic cast monitor by output name", func(t *testing.T) {
		var gotArgs []string
		ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
			gotArgs = append([]string(nil), args...)
			return nil, nil
		})
		if err := ctrl.SetDynamicCastMonitorName(context.Background(), "HDMI-A-2"); err != nil {
			t.Fatalf("SetDynamicCastMonitorName error = %v", err)
		}
		want := []string{"msg", "action", "set-dynamic-cast-monitor", "HDMI-A-2"}
		if !reflect.DeepEqual(gotArgs, want) {
			t.Fatalf("args = %v, want %v", gotArgs, want)
		}
	})

	t.Run("lists windows and outputs from niri json", func(t *testing.T) {
		ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
			if reflect.DeepEqual(args, []string{"msg", "-j", "windows"}) {
				return []byte(`[
					{"id":5,"title":"Editor","app_id":"code","workspace_id":2,"is_focused":false},
					{"id":3,"title":"Browser","app_id":"zen","workspace_id":1,"is_focused":true}
				]`), nil
			}
			if reflect.DeepEqual(args, []string{"msg", "-j", "outputs"}) {
				return []byte(`{
					"eDP-1":{"name":"eDP-1","make":"BOE","model":"0x0B02","logical":{"width":1920,"height":1080}},
					"HDMI-A-2":{"name":"HDMI-A-2","make":"Samsung","model":"LS24AG32x","logical":{"width":1920,"height":1080}}
				}`), nil
			}
			return nil, errors.New("unexpected command")
		})

		windows, err := ctrl.ListWindows(context.Background())
		if err != nil {
			t.Fatalf("ListWindows error = %v", err)
		}
		if len(windows) != 2 || windows[0].ID != 3 || !windows[0].IsFocused {
			t.Fatalf("windows = %+v, want focused window ID 3 first", windows)
		}

		outputs, err := ctrl.ListOutputs(context.Background())
		if err != nil {
			t.Fatalf("ListOutputs error = %v", err)
		}
		if len(outputs) != 2 || outputs[0].Name != "HDMI-A-2" || outputs[1].Name != "eDP-1" || !outputs[0].Active {
			t.Fatalf("outputs = %+v, want sorted active outputs [HDMI-A-2, eDP-1]", outputs)
		}
	})

	t.Run("moves window to monitor and toggles virtual output mode", func(t *testing.T) {
		var calls [][]string
		ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, append([]string(nil), args...))
			return nil, nil
		})
		if err := ctrl.MoveWindowToMonitor(context.Background(), 82, "Virtual-1"); err != nil {
			t.Fatalf("MoveWindowToMonitor error = %v", err)
		}
		if err := ctrl.SetOutputEnabled(context.Background(), "Virtual-1", true); err != nil {
			t.Fatalf("SetOutputEnabled error = %v", err)
		}
		if err := ctrl.SetOutputMode(context.Background(), "Virtual-1", "1920x1080@60.000"); err != nil {
			t.Fatalf("SetOutputMode error = %v", err)
		}
		if err := ctrl.SetOutputEnabled(context.Background(), "Virtual-1", false); err != nil {
			t.Fatalf("SetOutputEnabled(false) error = %v", err)
		}
		want := [][]string{
			{"msg", "action", "move-window-to-monitor", "--id", "82", "Virtual-1"},
			{"msg", "output", "Virtual-1", "on"},
			{"msg", "output", "Virtual-1", "mode", "1920x1080@60.000"},
			{"msg", "output", "Virtual-1", "off"},
		}
		if !reflect.DeepEqual(calls, want) {
			t.Fatalf("calls = %v, want %v", calls, want)
		}
	})

	t.Run("assigns focused monitor when a dynamic cast is waiting without node id", func(t *testing.T) {
		var setCalled bool
		ctrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
			if reflect.DeepEqual(args, []string{"msg", "-j", "casts"}) {
				return []byte(`[{"stream_id":3,"session_id":3,"is_dynamic_target":true,"is_active":false,"pw_node_id":null}]`), nil
			}
			if reflect.DeepEqual(args, []string{"msg", "action", "set-dynamic-cast-monitor"}) {
				setCalled = true
				return nil, nil
			}
			return nil, errors.New("unexpected command")
		})
		assigned, err := ctrl.EnsureDynamicCastTarget(context.Background())
		if err != nil {
			t.Fatalf("EnsureDynamicCastTarget error = %v", err)
		}
		if !assigned || !setCalled {
			t.Fatalf("assigned=%v setCalled=%v, want true/true", assigned, setCalled)
		}
	})
}

func TestRejectsFlagLikeAndControlArguments(t *testing.T) {
	called := false
	ctrl := niri.NewController(func(_ context.Context, _ ...string) ([]byte, error) {
		called = true
		return nil, nil
	})

	badValues := []string{"--help", "-v", "HDMI 1", "Virtual-1\n"}
	for _, bad := range badValues {
		t.Run("output="+bad, func(t *testing.T) {
			called = false
			if err := ctrl.SetDynamicCastMonitorName(context.Background(), bad); err == nil {
				t.Fatalf("SetDynamicCastMonitorName(%q) expected error", bad)
			}
			if err := ctrl.MoveWindowToMonitor(context.Background(), 1, bad); err == nil {
				t.Fatalf("MoveWindowToMonitor(%q) expected error", bad)
			}
			if err := ctrl.SetOutputEnabled(context.Background(), bad, true); err == nil {
				t.Fatalf("SetOutputEnabled(%q) expected error", bad)
			}
			if err := ctrl.SetOutputMode(context.Background(), "Virtual-1", bad); err == nil {
				t.Fatalf("SetOutputMode(mode=%q) expected error", bad)
			}
			if called {
				t.Fatalf("runner must not be invoked for invalid argument %q", bad)
			}
		})
	}
}
