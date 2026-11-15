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
		return nil, nil
	})

	var activeProfile = stream.ProfileGaming
	var activeFPS = 60
	srv := server.New(server.Options{
		ViewerHTML: []byte("<!doctype html><html><body>NiriCast Viewer</body></html>"),
		Encoder:    stream.EncoderVAAPI,
		Profile:    activeProfile,
		FPS:        activeFPS,
		Niri:       niriCtrl,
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
}
