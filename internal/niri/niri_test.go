package niri_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/niri"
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
