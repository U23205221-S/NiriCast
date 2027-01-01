package worker_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/U23205221-S/NiriCast/internal/pyenv"
	"github.com/U23205221-S/NiriCast/internal/stream"
	"github.com/U23205221-S/NiriCast/internal/worker"
)

func TestSupervisorLifecycleAndCrashRecovery(t *testing.T) {
	t.Run("spawns worker, exchanges signaling messages, and recovers from unexpected exit", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// Mock command that echoes a ready event and transforms start_peer into an offer with SDP bitrate injected.
		mockScript := `
import sys, json
print(json.dumps({"type": "portal_ready", "node_id": 77}), flush=True)
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "create_offer":
        print(json.dumps({
            "type": "offer",
            "peer_id": msg.get("peer_id"),
            "sdp": "v=0\r\nm=video 9 UDP/TLS/RTP/SAVPF 96\r\nc=IN IP4 0.0.0.0\r\na=rtpmap:96 H264/90000\r\n"
        }), flush=True)
    elif msg.get("type") == "simulate_crash":
        sys.exit(1)
`
		sup := worker.NewSupervisor(worker.Config{
			Profile:      stream.ProfileGaming,
			Encoder:      stream.EncoderVAAPI,
			BitrateKbps:  25000,
			CustomScript: mockScript,
		})

		events := make(chan worker.Event, 8)
		sup.OnEvent(func(ev worker.Event) {
			events <- ev
		})

		if err := sup.Start(ctx); err != nil {
			t.Fatalf("Start() error = %v", err)
		}
		defer sup.Stop()

		// Expect portal_ready
		ev := <-events
		if ev.Type != "portal_ready" || ev.NodeID != 77 {
			t.Fatalf("first event = %+v, want portal_ready with node_id=77", ev)
		}

		// Request offer and verify SDP bitrate injection
		if err := sup.Send(worker.Command{Type: "create_offer", PeerID: "tv-1"}); err != nil {
			t.Fatalf("Send(create_offer) error = %v", err)
		}
		offerEv := <-events
		if offerEv.Type != "offer" || offerEv.PeerID != "tv-1" {
			t.Fatalf("expected offer event for tv-1, got %+v", offerEv)
		}
		if !strings.Contains(offerEv.SDP, "b=AS:25000") {
			t.Fatalf("expected SDP to include injected b=AS:25000, got:\n%s", offerEv.SDP)
		}

		// Simulate worker crash and verify supervisor restarts worker and emits portal_ready again
		if err := sup.Send(worker.Command{Type: "simulate_crash"}); err != nil {
			t.Fatalf("Send(simulate_crash) error = %v", err)
		}
		recoveredEv := <-events
		if recoveredEv.Type != "portal_ready" || recoveredEv.NodeID != 77 {
			t.Fatalf("expected automatic restart portal_ready event, got %+v", recoveredEv)
		}
	})
}

func TestSupervisorReportsMissingPythonAndRecovers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	release := make(chan struct{})
	sup := worker.NewSupervisor(worker.Config{
		CustomScript: `import json; print(json.dumps({"type": "portal_ready", "node_id": 9}), flush=True); input()`,
		PythonRetry:  10 * time.Millisecond,
		ResolvePython: func(context.Context) (string, error) {
			select {
			case <-release:
				return "python3", nil
			default:
				return "", pyenv.ErrNoUsablePython
			}
		},
	})
	events := make(chan worker.Event, 4)
	sup.OnEvent(func(ev worker.Event) { events <- ev })

	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v, want nil so the control panel can report the problem", err)
	}
	defer sup.Stop()
	if got := sup.StartupError(); got != worker.ErrorPythonMissing {
		t.Fatalf("StartupError() = %q, want %q", got, worker.ErrorPythonMissing)
	}

	close(release)
	select {
	case ev := <-events:
		if ev.Type != "portal_ready" {
			t.Fatalf("event = %+v, want portal_ready", ev)
		}
	case <-ctx.Done():
		t.Fatal("worker did not recover after a usable python became available")
	}
	if got := sup.StartupError(); got != "" {
		t.Fatalf("StartupError() after recovery = %q, want empty", got)
	}
}
