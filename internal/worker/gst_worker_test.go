package worker

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/U23205221-S/NiriCast/internal/pyenv"
)

// stubbedWorker replaces the portal and the GStreamer session so main() runs without a desktop.
const stubbedWorker = `
class PortalScreenCast:
    def __init__(self, token_path):
        pass
    def start(self, on_ready, on_closed):
        on_ready(1, 2)

class WebRTCSession:
    def __init__(self, peer_id, spec, fps=60):
        self.peer_id = peer_id
    def start(self):
        emit({"type": "offer", "peer_id": self.peer_id, "sdp": "v=0"})
    def stop(self):
        pass
    def handle_answer(self, sdp):
        raise RuntimeError("bad answer")
    def handle_ice(self, mline, candidate):
        raise RuntimeError("bad candidate")

if __name__ == "__main__":
    main()
`

func TestPythonWorkerSurvivesInvalidSignaling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	python, err := pyenv.Resolve(ctx, nil, nil)
	if err != nil {
		t.Skipf("PyGObject not available: %v", err)
	}
	const entry = "if __name__ == \"__main__\":\n    main()"
	if !strings.Contains(defaultWorkerScript, entry) {
		t.Fatal("worker entry point not found")
	}
	cmd := exec.CommandContext(ctx, python, "-u", "-c", strings.Replace(defaultWorkerScript, entry, stubbedWorker, 1))
	cmd.Env = append(os.Environ(), "NIRICAST_TOKEN_FILE="+t.TempDir()+"/token")
	// Keep stdin open: the worker treats a closed pipe as a shutdown request.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	commands := `{"type":"create_offer","peer_id":"tv-1","pipeline_spec":"x"}
{"type":"answer","peer_id":"tv-1","sdp":"garbage"}
{"type":"ice","peer_id":"tv-1","candidate":"garbage"}
{"type":"create_offer","peer_id":"tv-2","pipeline_spec":"x"}
{"type":"reset_portal"}
`
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := stdin.Write([]byte(commands)); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("worker stopped reading commands: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), `"peer_id": "tv-2"`) {
		t.Fatalf("commands after an invalid answer were ignored:\n%s", out.String())
	}
}

func TestRestartDelayBacksOffToMaximum(t *testing.T) {
	for exits, want := range map[int]time.Duration{1: minRestartDelay, 2: 2 * minRestartDelay, 50: maxRestartDelay} {
		if got := restartDelay(exits); got != want {
			t.Errorf("restartDelay(%d) = %s, want %s", exits, got, want)
		}
	}
}

func TestSupervisorReportsPortalRejectionAndRepeatedCrashes(t *testing.T) {
	for name, tt := range map[string]struct{ script, want string }{
		"portal rejected":   {`import json; print(json.dumps({"type": "error", "code": "portal_rejected"}), flush=True); input()`, ErrorPortalRejected},
		"crash loop":        {`raise SystemExit(1)`, ErrorWorkerCrashed},
		"crash after ready": {`import json; print(json.dumps({"type": "portal_ready", "node_id": 1}), flush=True)`, ErrorWorkerCrashed},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			sup := NewSupervisor(Config{CustomScript: tt.script})
			if err := sup.Start(ctx); err != nil {
				t.Fatal(err)
			}
			defer sup.Stop()
			for sup.StartupError() != tt.want {
				if ctx.Err() != nil {
					t.Fatalf("StartupError() = %q, want %q", sup.StartupError(), tt.want)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}

func TestSupervisorStartReportsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	sup := NewSupervisor(Config{ResolvePython: func(context.Context) (string, error) {
		cancel()
		return "", pyenv.ErrNoUsablePython
	}})
	if err := sup.Start(ctx); err == nil {
		t.Fatal("Start() error = nil, want cancellation")
	}
	if got := sup.StartupError(); got != "" {
		t.Fatalf("StartupError() = %q, want empty after cancellation", got)
	}
}

func TestPortalResetsAreNotCountedAsCrashes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sup := NewSupervisor(Config{
		TokenFile:    t.TempDir() + "/token",
		CustomScript: `import json; print(json.dumps({"type": "portal_ready", "node_id": 1}), flush=True); input()`,
	})
	ready := make(chan struct{}, 8)
	sup.OnEvent(func(Event) { ready <- struct{}{} })
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer sup.Stop()
	for i := 0; i <= crashedAfterExits; i++ {
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("worker did not restart after a portal reset")
		}
		if got := sup.StartupError(); got != "" {
			t.Fatalf("StartupError() after %d resets = %q, want empty", i, got)
		}
		if err := sup.ResetPortal(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSupervisorTellsWorkerWhichEncoderToPreload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sup := NewSupervisor(Config{
		Encoder:      "x264enc",
		CustomScript: `import json, os; print(json.dumps({"type": os.environ["NIRICAST_ENCODER"]}), flush=True); input()`,
	})
	events := make(chan Event, 1)
	sup.OnEvent(func(ev Event) { events <- ev })
	if err := sup.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer sup.Stop()
	select {
	case ev := <-events:
		if ev.Type != "x264enc" {
			t.Fatalf("encoder = %q, want x264enc", ev.Type)
		}
	case <-ctx.Done():
		t.Fatal("no event from worker")
	}
}
