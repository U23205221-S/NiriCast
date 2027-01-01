package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/U23205221-S/NiriCast/internal/stream"
	"github.com/U23205221-S/NiriCast/internal/worker"
)

func TestPendingOfferQueuedUntilPortalReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Wait for stdin line "release" before emitting portal_ready so we can queue an offer first.
	mockScript := `
import sys, json
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "release":
        print(json.dumps({"type": "portal_ready", "node_id": 88}), flush=True)
    elif msg.get("type") == "create_offer":
        print(json.dumps({"type": "offer", "peer_id": msg.get("peer_id"), "sdp": "v=0\r\n"}), flush=True)
`
	sup := worker.NewSupervisor(worker.Config{
		Profile:      stream.ProfileGaming,
		Encoder:      stream.EncoderVAAPI,
		CustomScript: mockScript,
	})
	offers := make(chan worker.Event, 2)
	sup.OnEvent(func(ev worker.Event) {
		if ev.Type == "offer" {
			offers <- ev
		}
	})
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("sup.Start() error = %v", err)
	}
	defer sup.Stop()

	srv := New(Options{Worker: sup})
	if sent := srv.dispatchPeerCommand(worker.Command{Type: "create_offer", PeerID: "tv-1"}, sup); sent {
		t.Fatalf("expected create_offer to be queued while portalReady is false")
	}

	if err := sup.Send(worker.Command{Type: "release"}); err != nil {
		t.Fatalf("sup.Send(release) error = %v", err)
	}

	select {
	case ev := <-offers:
		if ev.PeerID != "tv-1" {
			t.Fatalf("offer PeerID = %q, want tv-1", ev.PeerID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for queued create_offer to flush after portal_ready")
	}
}

func TestProfileAndFPSChangeRenegotiatesConnectedPeers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	mockScript := `
import sys, json
print(json.dumps({"type": "portal_ready", "node_id": 55}), flush=True)
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "create_offer":
        print(json.dumps({"type": "offer", "peer_id": msg.get("peer_id"), "sdp": "v=0\r\n"}), flush=True)
`
	sup := worker.NewSupervisor(worker.Config{
		Profile:      stream.ProfileGaming,
		Encoder:      stream.EncoderVAAPI,
		FPS:          60,
		CustomScript: mockScript,
	})
	offers := make(chan worker.Event, 4)
	ready := make(chan struct{}, 1)
	sup.OnEvent(func(ev worker.Event) {
		if ev.Type == "portal_ready" {
			select {
			case ready <- struct{}{}:
			default:
			}
		}
		if ev.Type == "offer" {
			offers <- ev
		}
	})
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("sup.Start() error = %v", err)
	}
	defer sup.Stop()

	srv := New(Options{Worker: sup})
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for portal_ready")
	}
	// Ensure srv.handleWorkerEvent has marked portalReady=true.
	srv.mu.Lock()
	srv.portalReady = true
	srv.peers["tv-9"] = nil
	srv.mu.Unlock()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/profile", bytes.NewBufferString(`{"profile":"cinema"}`))
	req.RemoteAddr = "127.0.0.1:43210"
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/profile status = %d, want 200", rec.Code)
	}

	select {
	case ev := <-offers:
		if ev.PeerID != "tv-9" {
			t.Fatalf("profile renegotiation peer = %q, want tv-9", ev.PeerID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected POST /api/profile to renegotiate connected peer tv-9")
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:3131/api/fps", bytes.NewBufferString(`{"fps":30}`))
	req2.RemoteAddr = "127.0.0.1:43210"
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST /api/fps status = %d, want 200", rec2.Code)
	}

	select {
	case ev := <-offers:
		if ev.PeerID != "tv-9" {
			t.Fatalf("fps renegotiation peer = %q, want tv-9", ev.PeerID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected POST /api/fps to renegotiate connected peer tv-9")
	}
}

func TestWSDispatchStripsPipelineSpecAndBlocksPrivilegedCommands(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	mockScript := `
import sys, json
print(json.dumps({"type": "portal_ready", "node_id": 66}), flush=True)
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "create_offer":
        print(json.dumps({"type": "offer", "peer_id": msg.get("peer_id"), "sdp": msg.get("pipeline_spec", "")}), flush=True)
    elif msg.get("type") == "reset_portal":
        print(json.dumps({"type": "error", "error": "RESET_PORTAL_REACHED"}), flush=True)
`
	sup := worker.NewSupervisor(worker.Config{
		Profile:      stream.ProfileGaming,
		Encoder:      stream.EncoderVAAPI,
		CustomScript: mockScript,
	})
	events := make(chan worker.Event, 4)
	ready := make(chan struct{}, 1)
	sup.OnEvent(func(ev worker.Event) {
		if ev.Type == "portal_ready" {
			select {
			case ready <- struct{}{}:
			default:
			}
		} else {
			events <- ev
		}
	})
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("sup.Start() error = %v", err)
	}
	defer sup.Stop()

	srv := New(Options{Worker: sup})
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for portal_ready")
	}
	srv.mu.Lock()
	srv.portalReady = true
	srv.mu.Unlock()

	// Privileged reset_portal over WS must be rejected.
	if ok := srv.dispatchPeerCommand(worker.Command{Type: "reset_portal", PeerID: "tv-bad"}, sup); ok {
		t.Fatal("dispatchPeerCommand accepted reset_portal over WS, want false")
	}

	// Attacker-supplied pipeline_spec must be stripped and overwritten by server BuildPipelineSpec.
	if ok := srv.dispatchPeerCommand(worker.Command{
		Type:         "create_offer",
		PeerID:       "tv-bad",
		PipelineSpec: "fakesrc ! filesink location=/tmp/pwned",
	}, sup); !ok {
		t.Fatal("dispatchPeerCommand rejected valid create_offer")
	}

	select {
	case ev := <-events:
		if ev.Type == "error" && ev.Error == "RESET_PORTAL_REACHED" {
			t.Fatal("reset_portal reached worker through WS")
		}
		if strings.Contains(ev.SDP, "filesink") || !strings.Contains(ev.SDP, "pipewiresrc name=pwsrc path=66") {
			t.Fatalf("worker received injected or invalid pipeline_spec: %q", ev.SDP)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for sanitized create_offer")
	}
}

func TestLateOfferNeverEvictsTheActiveViewer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sup := worker.NewSupervisor(worker.Config{CustomScript: `
import sys, json
print(json.dumps({"type": "portal_ready", "node_id": 5}), flush=True)
for line in sys.stdin:
    msg = json.loads(line)
    print(json.dumps({"type": "offer", "peer_id": msg["peer_id"]}), flush=True)
`})
	srv := New(Options{Worker: sup})
	events := make(chan worker.Event, 4)
	sup.OnEvent(func(ev worker.Event) { events <- ev })
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer sup.Stop()
	<-events // portal_ready

	srv.activatePeer("tv-3")
	srv.offerTo("tv-2", sup) // promoted earlier, but tv-3 took over before the offer was sent
	srv.offerTo("tv-3", sup)
	select {
	case ev := <-events:
		if ev.PeerID != "tv-3" {
			t.Fatalf("offer went to %q, want only tv-3", ev.PeerID)
		}
	case <-ctx.Done():
		t.Fatal("no offer for the active viewer")
	}
}
