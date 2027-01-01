package pyenv_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/pyenv"
)

func TestResolve(t *testing.T) {
	const brew = "/home/linuxbrew/.linuxbrew/bin/python3"
	const nix = "/nix/store/abc-python3-env/bin/python3"

	tests := []struct {
		name      string
		pathEntry string
		usable    map[string]bool
		want      string
		wantTried []string
	}{
		{"keeps a usable PATH interpreter such as the Nix env", nix, map[string]bool{nix: true, pyenv.SystemPython: true}, nix, []string{nix}},
		{"falls back to the system interpreter when PATH lacks PyGObject", brew, map[string]bool{pyenv.SystemPython: true}, pyenv.SystemPython, []string{brew, pyenv.SystemPython}},
		{"falls back to the system interpreter when PATH has no python3", "", map[string]bool{pyenv.SystemPython: true}, pyenv.SystemPython, []string{pyenv.SystemPython}},
		{"fails when no interpreter is usable", brew, nil, "", []string{brew, pyenv.SystemPython}},
		{"does not probe the same interpreter twice", pyenv.SystemPython, nil, "", []string{pyenv.SystemPython}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tried []string
			got, err := pyenv.Resolve(context.Background(),
				func(string) (string, error) {
					if tt.pathEntry == "" {
						return "", errors.New("not found")
					}
					return tt.pathEntry, nil
				},
				func(_ context.Context, name string, _ ...string) ([]byte, error) {
					tried = append(tried, name)
					if tt.usable[name] {
						return nil, nil
					}
					return nil, errors.New("No module named 'gi'")
				})
			if got != tt.want {
				t.Fatalf("Resolve() = %q, want %q", got, tt.want)
			}
			if (tt.want == "") != errors.Is(err, pyenv.ErrNoUsablePython) {
				t.Fatalf("Resolve() error = %v", err)
			}
			if !reflect.DeepEqual(tried, tt.wantTried) {
				t.Fatalf("probed %v, want %v", tried, tt.wantTried)
			}
		})
	}
}
