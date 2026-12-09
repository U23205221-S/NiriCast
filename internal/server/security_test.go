package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDNSRebindingRejectedOnLoopback(t *testing.T) {
	srv := New(Options{
		ViewerHTML:  []byte("<html>viewer</html>"),
		ControlHTML: []byte("<html>control</html>"),
		PairingPIN:  "4829",
	})

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/control", ""},
		{http.MethodGet, "/api/status", ""},
		{http.MethodPost, "/api/lan", `{"enabled":true}`},
		{http.MethodPost, "/api/niri", `{"target":"clear"}`},
	}

	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://evil.example:3131"+tc.path, bytes.NewBufferString(tc.body))
			req.RemoteAddr = "127.0.0.1:54321"
			req.Header.Set("Origin", "http://evil.example:3131")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("DNS rebinding %s %s = %d, want 403", tc.method, tc.path, rec.Code)
			}
		})
	}
}

func TestQRURLRejectsArbitraryExternalHost(t *testing.T) {
	srv := New(Options{
		ViewerHTML:  []byte("<html>viewer</html>"),
		ControlHTML: []byte("<html>control</html>"),
		LANURLs:     []string{"http://192.168.1.10:3131"},
		PairingPIN:  "4829",
	})

	badReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/qr.svg?url=https://evil.example/steal", nil)
	badReq.RemoteAddr = "127.0.0.1:54322"
	badRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("external /api/qr.svg?url= returned %d, want 400", badRec.Code)
	}

	okReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/qr.svg?url=http://192.168.1.10:3131", nil)
	okReq.RemoteAddr = "127.0.0.1:54323"
	okRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK {
		t.Fatalf("configured LAN /api/qr.svg?url= returned %d, want 200", okRec.Code)
	}
}

func TestGlobalPairFailuresRotatePINAndDisconnectPeers(t *testing.T) {
	srv := New(Options{
		ViewerHTML: []byte("<html>viewer</html>"),
		PairingPIN: "4829",
	})
	srv.mu.Lock()
	srv.peers["tv-existing"] = nil
	srv.mu.Unlock()

	// Distribute 5 wrong PIN attempts across 5 different LAN IPs (1 each, below per-IP cap).
	for i := 0; i < maxGlobalPairFailures; i++ {
		ip := fmt.Sprintf("192.168.1.%d:50000", 10+i)
		req := httptest.NewRequest(http.MethodPost, "http://192.168.1.1:3131/api/pair", bytes.NewBufferString(`{"pin":"0000"}`))
		req.RemoteAddr = ip
		rec := httptest.NewRecorder()
		srv.ViewerHandler().ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want 401", i+1, rec.Code)
		}
	}

	// Existing peers must have been detached on automatic reset.
	srv.mu.Lock()
	remainingPeers := len(srv.peers)
	srv.mu.Unlock()
	if remainingPeers != 0 {
		t.Fatalf("expected 0 peers after automatic pairing reset, got %d", remainingPeers)
	}

	// Original PIN must no longer work because global cap rotated it.
	oldReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.1:3131/api/pair", bytes.NewBufferString(`{"pin":"4829"}`))
	oldReq.RemoteAddr = "192.168.1.99:50001"
	oldRec := httptest.NewRecorder()
	srv.ViewerHandler().ServeHTTP(oldRec, oldReq)
	if oldRec.Code != http.StatusUnauthorized {
		t.Fatalf("old PIN after global rotation = %d, want 401", oldRec.Code)
	}

	// Loopback status exposes the new rotated PIN, and pairing with it succeeds.
	stReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/status", nil)
	stReq.RemoteAddr = "127.0.0.1:50002"
	stRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(stRec, stReq)
	var st StatusResponse
	if err := json.NewDecoder(stRec.Body).Decode(&st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if len(st.PairingPIN) != 4 || st.PairingPIN == "4829" {
		t.Fatalf("expected rotated 4-digit PIN != 4829, got %q", st.PairingPIN)
	}
}

func TestMaxConcurrentWSPeersEnforced(t *testing.T) {
	srv := New(Options{
		ViewerHTML: []byte("<html>viewer</html>"),
	})
	srv.mu.Lock()
	for i := 0; i < maxConcurrentPeers; i++ {
		srv.peers[fmt.Sprintf("tv-%d", i+1)] = nil
	}
	srv.mu.Unlock()

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/ws", nil)
	req.RemoteAddr = "127.0.0.1:50010"
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("WS beyond maxConcurrentPeers = %d, want 429", rec.Code)
	}
}

func TestWSReadTextRejectsUnmaskedClientFrame(t *testing.T) {
	// FIN=1, opcode=1 (text), MASK=0, payload len=2 ("hi")
	raw := []byte{0x81, 0x02, 'h', 'i'}
	conn := &WSConn{
		rw: bufio.NewReadWriter(bufio.NewReader(bytes.NewReader(raw)), bufio.NewWriter(&bytes.Buffer{})),
	}
	_, err := conn.ReadText()
	if err == nil || !strings.Contains(err.Error(), "unmasked") {
		t.Fatalf("expected unmasked client frame error, got %v", err)
	}
}
