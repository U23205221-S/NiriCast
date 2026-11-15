package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/niri"
	"github.com/renzosandovalmio/niricast/internal/server"
	"github.com/renzosandovalmio/niricast/internal/stream"
)

func TestServerStatusAndControlEndpoints(t *testing.T) {
	var lastNiriArgs []string
	niriCtrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		lastNiriArgs = append([]string(nil), args...)
		if strings.Join(args, " ") == "msg -j windows" {
			return []byte(`[{"id":7,"title":"Terminal","app_id":"ghostty","workspace_id":1,"is_focused":true}]`), nil
		}
		if strings.Join(args, " ") == "msg -j outputs" {
			return []byte(`{"eDP-1":{"name":"eDP-1","make":"BOE","model":"0x0B02","logical":{"width":1920,"height":1080}}}`), nil
		}
		return nil, nil
	})

	var activeProfile = stream.ProfileGaming
	var activeFPS = 60
	srv := server.New(server.Options{
		ViewerHTML:  []byte("<!doctype html><html><body>NiriCast Viewer</body></html>"),
		ControlHTML: []byte("<!doctype html><html><body>NiriCast Control Panel</body></html>"),
		LANURLs:     []string{"http://192.168.1.61:3131"},
		Encoder:     stream.EncoderVAAPI,
		Profile:     activeProfile,
		FPS:         activeFPS,
		Niri:        niriCtrl,
		OnProfileChange: func(p stream.Profile) error {
			activeProfile = p
			return nil
		},
		OnFPSChange: func(fps int) error {
			activeFPS = fps
			return nil
		},
	})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	t.Run("GET / serves viewer HTML", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/")
		if err != nil {
			t.Fatalf("GET / error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("GET /api/status returns encoder and active profile", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/status")
		if err != nil {
			t.Fatalf("GET /api/status error = %v", err)
		}
		defer resp.Body.Close()

		var status server.StatusResponse
		if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
			t.Fatalf("decode error = %v", err)
		}
		if status.Encoder != string(stream.EncoderVAAPI) || status.Profile != string(stream.ProfileGaming) {
			t.Fatalf("status = %+v, want encoder=vah264enc profile=gaming", status)
		}
	})

	t.Run("POST /api/profile switches between gaming 60fps and cinema 4k", func(t *testing.T) {
		body := bytes.NewBufferString(`{"profile":"cinema"}`)
		resp, err := http.Post(ts.URL+"/api/profile", "application/json", body)
		if err != nil {
			t.Fatalf("POST /api/profile error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if activeProfile != stream.ProfileCinema {
			t.Fatalf("activeProfile = %q, want %q", activeProfile, stream.ProfileCinema)
		}
	})

	t.Run("POST /api/fps switches between 30 and 60 fps", func(t *testing.T) {
		body := bytes.NewBufferString(`{"fps":30}`)
		resp, err := http.Post(ts.URL+"/api/fps", "application/json", body)
		if err != nil {
			t.Fatalf("POST /api/fps error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if activeFPS != 30 {
			t.Fatalf("activeFPS = %d, want 30", activeFPS)
		}
	})

	t.Run("POST /api/niri triggers dynamic cast target change", func(t *testing.T) {
		body := bytes.NewBufferString(`{"target":"window"}`)
		resp, err := http.Post(ts.URL+"/api/niri", "application/json", body)
		if err != nil {
			t.Fatalf("POST /api/niri error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if strings.Join(lastNiriArgs, " ") != "msg action set-dynamic-cast-window" {
			t.Fatalf("lastNiriArgs = %v, want [msg action set-dynamic-cast-window]", lastNiriArgs)
		}
	})

	t.Run("POST /api/niri targets specific window ID and monitor name", func(t *testing.T) {
		body := bytes.NewBufferString(`{"target":"window","id":7}`)
		resp, err := http.Post(ts.URL+"/api/niri", "application/json", body)
		if err != nil {
			t.Fatalf("POST /api/niri window id error = %v", err)
		}
		resp.Body.Close()
		if strings.Join(lastNiriArgs, " ") != "msg action set-dynamic-cast-window --id 7" {
			t.Fatalf("lastNiriArgs = %v, want [msg action set-dynamic-cast-window --id 7]", lastNiriArgs)
		}

		body = bytes.NewBufferString(`{"target":"monitor","output":"eDP-1"}`)
		resp, err = http.Post(ts.URL+"/api/niri", "application/json", body)
		if err != nil {
			t.Fatalf("POST /api/niri monitor name error = %v", err)
		}
		resp.Body.Close()
		if strings.Join(lastNiriArgs, " ") != "msg action set-dynamic-cast-monitor eDP-1" {
			t.Fatalf("lastNiriArgs = %v, want [msg action set-dynamic-cast-monitor eDP-1]", lastNiriArgs)
		}
	})

	t.Run("GET /control serves laptop control panel HTML", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/control")
		if err != nil {
			t.Fatalf("GET /control error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	})

	t.Run("GET /api/niri/targets returns windows and outputs", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/niri/targets")
		if err != nil {
			t.Fatalf("GET /api/niri/targets error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var targets server.NiriTargetsResponse
		if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
			t.Fatalf("decode error = %v", err)
		}
		if len(targets.Windows) != 1 || targets.Windows[0].ID != 7 || len(targets.Outputs) != 1 || targets.Outputs[0].Name != "eDP-1" {
			t.Fatalf("targets = %+v, want 1 window (id=7) and 1 output (eDP-1)", targets)
		}
	})

	t.Run("GET /api/qr.svg returns SVG QR code for TV URL", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/api/qr.svg")
		if err != nil {
			t.Fatalf("GET /api/qr.svg error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
			t.Fatalf("Content-Type = %q, want image/svg+xml", ct)
		}
	})
}
