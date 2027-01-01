package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/audio"
	"github.com/U23205221-S/NiriCast/internal/niri"
	"github.com/U23205221-S/NiriCast/internal/pyenv"
	"github.com/U23205221-S/NiriCast/internal/server"
	"github.com/U23205221-S/NiriCast/internal/stream"
	"github.com/U23205221-S/NiriCast/internal/worker"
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

	t.Run("POST /api/bitrate updates bitrate live and validates bounds", func(t *testing.T) {
		resp, err := http.Post(ts.URL+"/api/bitrate", "application/json", bytes.NewBufferString(`{"bitrate_kbps":6000}`))
		if err != nil {
			t.Fatalf("POST /api/bitrate error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var st server.StatusResponse
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			t.Fatalf("decode error = %v", err)
		}
		if st.BitrateKbps != 6000 {
			t.Fatalf("BitrateKbps = %d, want 6000", st.BitrateKbps)
		}

		badResp, err := http.Post(ts.URL+"/api/bitrate", "application/json", bytes.NewBufferString(`{"bitrate_kbps":500}`))
		if err != nil {
			t.Fatalf("POST /api/bitrate invalid error = %v", err)
		}
		defer badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid bitrate status = %d, want 400", badResp.StatusCode)
		}
	})

	t.Run("POST /api/resolution updates max height and validates values", func(t *testing.T) {
		resp, err := http.Post(ts.URL+"/api/resolution", "application/json", bytes.NewBufferString(`{"max_height":720}`))
		if err != nil {
			t.Fatalf("POST /api/resolution error = %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
		var st server.StatusResponse
		if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
			t.Fatalf("decode error = %v", err)
		}
		if st.MaxHeight != 720 {
			t.Fatalf("MaxHeight = %d, want 720", st.MaxHeight)
		}

		badResp, err := http.Post(ts.URL+"/api/resolution", "application/json", bytes.NewBufferString(`{"max_height":480}`))
		if err != nil {
			t.Fatalf("POST /api/resolution invalid error = %v", err)
		}
		defer badResp.Body.Close()
		if badResp.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid resolution status = %d, want 400", badResp.StatusCode)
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

func TestPortalResetEndpoint(t *testing.T) {
	tokenPath := filepath.Join(t.TempDir(), "restore_token")
	if err := os.WriteFile(tokenPath, []byte("saved-token"), 0o600); err != nil {
		t.Fatalf("write token error = %v", err)
	}
	sup := worker.NewSupervisor(worker.Config{TokenFile: tokenPath})
	srv := server.New(server.Options{Worker: sup})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/portal/reset", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/portal/reset error = %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatalf("expected token file %q to be deleted, stat err = %v", tokenPath, err)
	}
}

func TestNiriMoveAndExtendedEndpoints(t *testing.T) {
	var calls [][]string
	niriCtrl := niri.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, append([]string(nil), args...))
		return nil, nil
	})
	srv := server.New(server.Options{Niri: niriCtrl})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/niri/extended", "application/json", bytes.NewBufferString(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("POST /api/niri/extended error = %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("extended status = %d, want 200", resp.StatusCode)
	}

	resp2, err := http.Post(ts.URL+"/api/niri/move", "application/json", bytes.NewBufferString(`{"id":82,"output":"Virtual-1"}`))
	if err != nil {
		t.Fatalf("POST /api/niri/move error = %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("move status = %d, want 200", resp2.StatusCode)
	}

	if len(calls) != 4 {
		t.Fatalf("expected 4 niri calls, got %d: %v", len(calls), calls)
	}
}

func TestLoopbackIsolationAndSessionPIN(t *testing.T) {
	niriCtrl := niri.NewController(func(_ context.Context, _ ...string) ([]byte, error) {
		return []byte(`[]`), nil
	})
	srv := server.New(server.Options{
		ViewerHTML:  []byte("<!doctype html><html><body>Viewer</body></html>"),
		ControlHTML: []byte("<!doctype html><html><body>Control</body></html>"),
		LANURLs:     []string{"http://192.168.1.61:3131"},
		Niri:        niriCtrl,
		PairingPIN:  "4829",
	})

	t.Run("blocks non-loopback access to control and Niri endpoints with 403", func(t *testing.T) {
		blocked := []struct {
			method string
			path   string
		}{
			{http.MethodGet, "/control"},
			{http.MethodGet, "/api/niri/targets"},
			{http.MethodPost, "/api/niri"},
			{http.MethodPost, "/api/niri/move"},
			{http.MethodPost, "/api/niri/extended"},
			{http.MethodPost, "/api/portal/reset"},
			{http.MethodGet, "/api/qr.svg"},
		}
		for _, tc := range blocked {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.RemoteAddr = "192.168.1.99:55123"
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s %s from LAN returned %d, want 403", tc.method, tc.path, rec.Code)
			}
		}
	})

	t.Run("ViewerHandler does not mount control endpoints", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/control", nil)
		req.RemoteAddr = "192.168.1.99:55123"
		rec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET /control on ViewerHandler returned %d, want 404", rec.Code)
		}
	})

	t.Run("requires PIN pairing on LAN viewer APIs and grants access via cookie", func(t *testing.T) {
		// Unpaired LAN request to /api/status -> 401
		req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		req.RemoteAddr = "192.168.1.50:44444"
		rec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("unpaired LAN GET /api/status = %d, want 401", rec.Code)
		}

		// Wrong PIN -> 401
		badReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"0000"}`))
		badReq.RemoteAddr = "192.168.1.50:44445"
		badRec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusUnauthorized {
			t.Fatalf("wrong PIN POST /api/pair = %d, want 401", badRec.Code)
		}

		// Correct PIN -> 200 + HttpOnly cookie
		okReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"4829"}`))
		okReq.RemoteAddr = "192.168.1.50:44446"
		okRec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(okRec, okReq)
		if okRec.Code != http.StatusOK {
			t.Fatalf("valid PIN POST /api/pair = %d, want 200", okRec.Code)
		}
		cookies := okRec.Result().Cookies()
		if len(cookies) == 0 || !cookies[0].HttpOnly {
			t.Fatalf("expected HttpOnly session cookie after pairing, got %+v", cookies)
		}

		// Paired LAN request to /api/status -> 200 and MUST NOT expose pairing_pin
		authReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		authReq.RemoteAddr = "192.168.1.50:44447"
		authReq.AddCookie(cookies[0])
		authRec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(authRec, authReq)
		if authRec.Code != http.StatusOK {
			t.Fatalf("paired LAN GET /api/status = %d, want 200", authRec.Code)
		}
		var lanStatus server.StatusResponse
		if err := json.NewDecoder(authRec.Body).Decode(&lanStatus); err != nil {
			t.Fatalf("decode LAN status error = %v", err)
		}
		if lanStatus.PairingPIN != "" {
			t.Fatalf("LAN /api/status leaked pairing_pin = %q, want empty", lanStatus.PairingPIN)
		}

		// Loopback /api/status -> 200 and exposes pairing_pin for laptop control panel
		localReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/status", nil)
		localReq.RemoteAddr = "127.0.0.1:44448"
		localRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(localRec, localReq)
		var localStatus server.StatusResponse
		if err := json.NewDecoder(localRec.Body).Decode(&localStatus); err != nil {
			t.Fatalf("decode local status error = %v", err)
		}
		if localStatus.PairingPIN != "4829" {
			t.Fatalf("loopback /api/status pairing_pin = %q, want 4829", localStatus.PairingPIN)
		}
	})

	t.Run("rate limits repeated failed PIN attempts per IP", func(t *testing.T) {
		fresh := server.New(server.Options{
			ViewerHTML: []byte("<html>viewer</html>"),
			PairingPIN: "4829",
		})
		for i := 0; i < 5; i++ {
			r := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"9999"}`))
			r.RemoteAddr = "192.168.1.77:50000"
			w := httptest.NewRecorder()
			fresh.ViewerHandler().ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("attempt %d status = %d, want 401", i+1, w.Code)
			}
		}
		r := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"4829"}`))
		r.RemoteAddr = "192.168.1.77:50001"
		w := httptest.NewRecorder()
		fresh.ViewerHandler().ServeHTTP(w, r)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("6th attempt after 5 failures = %d, want 429", w.Code)
		}
	})

	t.Run("enforces atomic rate limit under concurrent PIN bursts", func(t *testing.T) {
		fresh := server.New(server.Options{
			ViewerHTML: []byte("<html>viewer</html>"),
			PairingPIN: "4829",
		})
		const burst = 20
		var unauthorized atomic.Int32
		var rateLimited atomic.Int32
		var wg sync.WaitGroup
		wg.Add(burst)
		for i := 0; i < burst; i++ {
			go func() {
				defer wg.Done()
				r := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"1111"}`))
				r.RemoteAddr = "192.168.1.88:50000"
				w := httptest.NewRecorder()
				fresh.ViewerHandler().ServeHTTP(w, r)
				switch w.Code {
				case http.StatusUnauthorized:
					unauthorized.Add(1)
				case http.StatusTooManyRequests:
					rateLimited.Add(1)
				}
			}()
		}
		wg.Wait()
		if unauthorized.Load() != 5 || rateLimited.Load() != burst-5 {
			t.Fatalf("concurrent burst got %d 401s and %d 429s, want exactly 5 401s and %d 429s",
				unauthorized.Load(), rateLimited.Load(), burst-5)
		}
	})

	t.Run("rejects cross-origin WebSocket upgrades and state-changing POSTs even on loopback", func(t *testing.T) {
		wsReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/ws", nil)
		wsReq.RemoteAddr = "127.0.0.1:51000"
		wsReq.Header.Set("Origin", "https://evil.example")
		wsReq.Header.Set("Upgrade", "websocket")
		wsReq.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
		wsRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(wsRec, wsReq)
		if wsRec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin /ws returned %d, want 403", wsRec.Code)
		}

		postReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/niri", bytes.NewBufferString(`{"target":"clear"}`))
		postReq.RemoteAddr = "127.0.0.1:51001"
		postReq.Header.Set("Origin", "https://evil.example")
		postRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(postRec, postReq)
		if postRec.Code != http.StatusForbidden {
			t.Fatalf("cross-origin POST /api/niri returned %d, want 403", postRec.Code)
		}
	})
}

func TestTVAudioOnlyEndpoint(t *testing.T) {
	audioCtrl := audio.NewController(func(_ context.Context, args ...string) ([]byte, error) {
		cmd := strings.Join(args, " ")
		switch {
		case cmd == "get-default-sink":
			return []byte("alsa_output.speaker\n"), nil
		case strings.HasPrefix(cmd, "load-module"):
			return []byte("77\n"), nil
		default:
			return nil, nil
		}
	})
	srv := server.New(server.Options{
		Audio:      audioCtrl,
		PairingPIN: "1234",
	})

	// Non-loopback must be blocked with 403.
	lanReq := httptest.NewRequest(http.MethodPost, "/api/audio/tv-only", bytes.NewBufferString(`{"enabled":true}`))
	lanReq.RemoteAddr = "192.168.1.50:52000"
	lanRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(lanRec, lanReq)
	if lanRec.Code != http.StatusForbidden {
		t.Fatalf("LAN POST /api/audio/tv-only = %d, want 403", lanRec.Code)
	}

	// Loopback enables TV Audio Only.
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/audio/tv-only", bytes.NewBufferString(`{"enabled":true}`))
	req.RemoteAddr = "127.0.0.1:52001"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("loopback POST /api/audio/tv-only = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var st server.StatusResponse
	if err := json.NewDecoder(rec.Body).Decode(&st); err != nil {
		t.Fatalf("decode status error = %v", err)
	}
	if !st.TVAudioOnly {
		t.Fatal("expected tv_audio_only = true after enabling")
	}

	// Loopback disables TV Audio Only.
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/audio/tv-only", bytes.NewBufferString(`{"enabled":false}`))
	req2.RemoteAddr = "127.0.0.1:52002"
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("disable POST /api/audio/tv-only = %d, want 200", rec2.Code)
	}
	var st2 server.StatusResponse
	if err := json.NewDecoder(rec2.Body).Decode(&st2); err != nil {
		t.Fatalf("decode status2 error = %v", err)
	}
	if st2.TVAudioOnly {
		t.Fatal("expected tv_audio_only = false after disabling")
	}
}

func TestOriginIPPinningAndUnpair(t *testing.T) {
	srv := server.New(server.Options{
		ViewerHTML:  []byte("<html>viewer</html>"),
		ControlHTML: []byte("<html>control</html>"),
		PairingPIN:  "7391",
	})

	// TV 1 pairs successfully from 192.168.1.50
	pairReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"7391"}`))
	pairReq.RemoteAddr = "192.168.1.50:41000"
	pairRec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(pairRec, pairReq)
	if pairRec.Code != http.StatusOK {
		t.Fatalf("TV1 pair = %d, want 200", pairRec.Code)
	}
	tv1Cookie := pairRec.Result().Cookies()[0]

	// TV 2 (different LAN IP) is rejected with 403 on /, /api/pair, and /api/status even with TV1's cookie!
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/", ""},
		{http.MethodPost, "/api/pair", `{"pin":"7391"}`},
		{http.MethodGet, "/api/status", ""},
	} {
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		r.RemoteAddr = "192.168.1.99:42000"
		r.AddCookie(tv1Cookie)
		w := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("other LAN IP %s %s = %d, want 403", tc.method, tc.path, w.Code)
		}
	}

	// Loopback /api/status exposes paired_ip, while paired TV /api/status does not leak it
	localReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/status", nil)
	localReq.RemoteAddr = "127.0.0.1:43000"
	localRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(localRec, localReq)
	var localSt server.StatusResponse
	if err := json.NewDecoder(localRec.Body).Decode(&localSt); err != nil {
		t.Fatalf("decode local status: %v", err)
	}
	if localSt.PairedIP != "192.168.1.50" {
		t.Fatalf("loopback paired_ip = %q, want 192.168.1.50", localSt.PairedIP)
	}

	tv1StReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	tv1StReq.RemoteAddr = "192.168.1.50:43001"
	tv1StReq.AddCookie(tv1Cookie)
	tv1StRec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(tv1StRec, tv1StReq)
	if tv1StRec.Code != http.StatusOK {
		t.Fatalf("TV1 /api/status = %d, want 200", tv1StRec.Code)
	}
	var tv1St server.StatusResponse
	if err := json.NewDecoder(tv1StRec.Body).Decode(&tv1St); err != nil {
		t.Fatalf("decode TV1 status: %v", err)
	}
	if tv1St.PairedIP != "" {
		t.Fatalf("LAN /api/status leaked paired_ip = %q, want empty", tv1St.PairedIP)
	}

	// Unpair from LAN must be rejected (403)
	lanUnpair := httptest.NewRequest(http.MethodPost, "/api/unpair", nil)
	lanUnpair.RemoteAddr = "192.168.1.50:43002"
	lanUnpairRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(lanUnpairRec, lanUnpair)
	if lanUnpairRec.Code != http.StatusForbidden {
		t.Fatalf("LAN POST /api/unpair = %d, want 403", lanUnpairRec.Code)
	}

	// Loopback unpair clears paired_ip, rotates session token AND rotates pairing PIN
	unpairReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/unpair", nil)
	unpairReq.RemoteAddr = "127.0.0.1:43003"
	unpairRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(unpairRec, unpairReq)
	if unpairRec.Code != http.StatusOK {
		t.Fatalf("loopback POST /api/unpair = %d, want 200", unpairRec.Code)
	}
	var unpairSt server.StatusResponse
	if err := json.NewDecoder(unpairRec.Body).Decode(&unpairSt); err != nil {
		t.Fatalf("decode unpair status: %v", err)
	}
	if unpairSt.PairedIP != "" {
		t.Fatalf("paired_ip after unpair = %q, want empty", unpairSt.PairedIP)
	}
	if len(unpairSt.PairingPIN) != 4 || unpairSt.PairingPIN == "7391" {
		t.Fatalf("expected rotated 4-digit pairing_pin != 7391 after unpair, got %q", unpairSt.PairingPIN)
	}

	staleReq := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	staleReq.RemoteAddr = "192.168.1.50:43004"
	staleReq.AddCookie(tv1Cookie)
	staleRec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusUnauthorized {
		t.Fatalf("stale TV1 cookie after unpair = %d, want 401", staleRec.Code)
	}

	// Old PIN must fail for TV 2, while rotated PIN succeeds
	oldPINReq := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"7391"}`))
	oldPINReq.RemoteAddr = "192.168.1.99:43005"
	oldPINRec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(oldPINRec, oldPINReq)
	if oldPINRec.Code != http.StatusUnauthorized {
		t.Fatalf("TV2 pair with old PIN after unpair = %d, want 401", oldPINRec.Code)
	}

	pair2 := httptest.NewRequest(http.MethodPost, "/api/pair", bytes.NewBufferString(`{"pin":"`+unpairSt.PairingPIN+`"}`))
	pair2.RemoteAddr = "192.168.1.99:43006"
	pair2Rec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(pair2Rec, pair2)
	if pair2Rec.Code != http.StatusOK {
		t.Fatalf("TV2 pair with rotated PIN = %d, want 200", pair2Rec.Code)
	}
}

func TestSecurityHeadersAndBodyLimits(t *testing.T) {
	srv := server.New(server.Options{
		ViewerHTML:  []byte("<html>viewer</html>"),
		ControlHTML: []byte("<html>control</html>"),
		PairingPIN:  "1234",
	})

	for _, tc := range []struct {
		name    string
		handler http.Handler
		path    string
	}{
		{"loopback control", srv.Handler(), "/control"},
		{"LAN viewer", srv.ViewerHandler(), "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131"+tc.path, nil)
			req.RemoteAddr = "127.0.0.1:45000"
			rec := httptest.NewRecorder()
			tc.handler.ServeHTTP(rec, req)
			if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
				t.Errorf("X-Frame-Options = %q, want DENY", got)
			}
			if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
				t.Errorf("Referrer-Policy = %q, want no-referrer", got)
			}
			if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'none'") {
				t.Errorf("Content-Security-Policy = %q, missing frame-ancestors 'none'", got)
			}
		})
	}

	// Oversized JSON body (> 1 KiB) on /api/profile must be rejected
	oversized := `{"profile":"` + strings.Repeat("a", 2048) + `"}`
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/profile", bytes.NewBufferString(oversized))
	req.RemoteAddr = "127.0.0.1:45001"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("oversized /api/profile = %d, want 400", rec.Code)
	}
}

func TestOnDemandLANListenerToggle(t *testing.T) {
	lan := server.NewLANListener("127.0.0.1:0", nil)
	defer func() { _ = lan.Close() }()

	srv := server.New(server.Options{
		ViewerHTML:  []byte("<html>viewer</html>"),
		ControlHTML: []byte("<html>control</html>"),
		PairingPIN:  "2468",
		LAN:         lan,
	})
	lan.SetHandler(srv.ViewerHandler())

	// Starts closed by default
	if lan.IsOpen() {
		t.Fatal("expected LAN listener closed by default")
	}

	// Non-loopback cannot toggle /api/lan
	badReq := httptest.NewRequest(http.MethodPost, "/api/lan", bytes.NewBufferString(`{"enabled":true}`))
	badReq.RemoteAddr = "192.168.1.50:44000"
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusForbidden {
		t.Fatalf("LAN POST /api/lan = %d, want 403", badRec.Code)
	}

	// Loopback opens LAN port
	openReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/lan", bytes.NewBufferString(`{"enabled":true}`))
	openReq.RemoteAddr = "127.0.0.1:44001"
	openRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusOK {
		t.Fatalf("open POST /api/lan = %d, want 200 (body=%s)", openRec.Code, openRec.Body.String())
	}
	var st server.StatusResponse
	if err := json.NewDecoder(openRec.Body).Decode(&st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.LANAvailable || !st.LANOpen || !lan.IsOpen() {
		t.Fatalf("expected lan_available=true and lan_open=true, got %+v", st)
	}

	// Verify the TCP socket is actually listening and serving the viewer
	resp, err := http.Get("http://" + lan.Addr() + "/")
	if err != nil {
		t.Fatalf("GET opened LAN listener failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET opened LAN listener = %d, want 200", resp.StatusCode)
	}

	// Loopback closes LAN port -> TCP port actually closes
	closeReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/lan", bytes.NewBufferString(`{"enabled":false}`))
	closeReq.RemoteAddr = "127.0.0.1:44002"
	closeRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(closeRec, closeReq)
	if closeRec.Code != http.StatusOK {
		t.Fatalf("close POST /api/lan = %d, want 200", closeRec.Code)
	}
	if lan.IsOpen() {
		t.Fatal("expected LAN listener closed after disable")
	}
	if _, err := http.Get("http://" + lan.Addr() + "/"); err == nil {
		t.Fatal("expected GET to closed LAN listener to fail")
	}
}

func TestStatusReportsWorkerStartupErrorOnLoopbackOnly(t *testing.T) {
	sup := worker.NewSupervisor(worker.Config{
		ResolvePython: func(context.Context) (string, error) { return "", pyenv.ErrNoUsablePython },
	})
	if err := sup.Start(context.Background()); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer sup.Stop()
	h := server.New(server.Options{Worker: sup}).Handler()

	for addr, want := range map[string]string{"127.0.0.1:5000": worker.ErrorPythonMissing, "192.168.1.50:5000": ""} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/status", nil)
		req.RemoteAddr = addr
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), worker.ErrorPythonMissing) != (want != "") {
			t.Fatalf("status from %s (HTTP %d) = %s, want worker_error %q", addr, rec.Code, rec.Body.String(), want)
		}
	}
}
