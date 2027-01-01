package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/U23205221-S/NiriCast/internal/server"
	"github.com/U23205221-S/NiriCast/internal/worker"
)

// echoOfferScript mimics the media worker, which keeps a single active peer.
const echoOfferScript = `
import sys, json
print(json.dumps({"type": "portal_ready", "node_id": 21}), flush=True)
for line in sys.stdin:
    msg = json.loads(line)
    if msg.get("type") == "create_offer":
        print(json.dumps({"type": "offer", "peer_id": msg["peer_id"], "sdp": "v=0\r\n"}), flush=True)
    elif msg.get("type") == "answer":
        print(json.dumps({"type": "error", "peer_id": msg["peer_id"], "code": "portal_closed", "error": "stopped"}), flush=True)
        print(json.dumps({"type": "error", "code": "portal_closed", "error": "stopped"}), flush=True)
    elif msg.get("type") == "ice":
        sys.exit(1)
`

func startViewerServer(t *testing.T) (*server.Server, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	sup := worker.NewSupervisor(worker.Config{CustomScript: echoOfferScript})
	srv := server.New(server.Options{Worker: sup, ViewerHTML: []byte("viewer")})
	if err := sup.Start(ctx); err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	t.Cleanup(sup.Stop)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	waitFor(t, "portal ready", srv.PortalReady)
	return srv, ts.URL
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func expectMessage(t *testing.T, conn interface{ SetReadDeadline(time.Time) error }, br *bufio.Reader, want string) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, payload, err := readServerFrame(t, br)
	if err != nil {
		t.Fatalf("waiting for %q: %v", want, err)
	}
	var msg struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(payload, &msg); err != nil || msg.Type != want {
		t.Fatalf("message = %s, want type %q", payload, want)
	}
}

func TestSecondViewerTakesOverAndFirstResumesWhenItLeaves(t *testing.T) {
	_, url := startViewerServer(t)
	offer := []byte(`{"type":"create_offer"}`)

	tv, tvReader := dialRawWS(t, url)
	defer tv.Close()
	_ = writeMaskedClientFrame(tv, 0x1, offer)
	expectMessage(t, tv, tvReader, "offer")

	laptop, laptopReader := dialRawWS(t, url)
	defer laptop.Close()
	_ = writeMaskedClientFrame(laptop, 0x1, offer)
	expectMessage(t, laptop, laptopReader, "offer")
	expectMessage(t, tv, tvReader, "replaced")

	// A replaced viewer that reconnects must wait instead of evicting the one that is playing.
	idle, idleReader := dialRawWS(t, url)
	_ = writeMaskedClientFrame(idle, 0x1, []byte(`{"type":"standby"}`))
	expectMessage(t, idle, idleReader, "replaced")
	_ = idle.Close()

	// A settings change must renegotiate only the viewer that is playing.
	res, err := http.Post(url+"/api/fps", "application/json", strings.NewReader(`{"fps":30}`))
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/fps = %v, %v", res, err)
	}
	_ = res.Body.Close()
	expectMessage(t, laptop, laptopReader, "offer")

	_ = laptop.Close()
	expectMessage(t, tv, tvReader, "offer")
}

func TestWorkerCrashClearsPortalAndResumesViewer(t *testing.T) {
	_, url := startViewerServer(t)
	tv, tvReader := dialRawWS(t, url)
	defer tv.Close()
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"create_offer"}`))
	expectMessage(t, tv, tvReader, "offer")

	// The fake worker exits on "ice"; the restarted one must offer again without a page reload.
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"ice","candidate":"x"}`))
	expectMessage(t, tv, tvReader, "offer")
}

func TestStatusReportsBitrateFromOptions(t *testing.T) {
	srv := server.New(server.Options{BitrateKbps: 9000})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3131/api/status", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `"custom_bitrate_kbps":9000`) {
		t.Fatalf("status = %s", rec.Body.String())
	}
}

func TestStandbyViewerPlaysWhenNobodyElseIs(t *testing.T) {
	_, url := startViewerServer(t)
	tv, tvReader := dialRawWS(t, url)
	defer tv.Close()
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"standby"}`))
	expectMessage(t, tv, tvReader, "offer")
}

func TestPromotedViewerMayStillSendStandby(t *testing.T) {
	_, url := startViewerServer(t)
	tv, tvReader := dialRawWS(t, url)
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"create_offer"}`))
	expectMessage(t, tv, tvReader, "offer")

	// The second viewer is promoted after connecting but before its first message arrives.
	next, nextReader := dialRawWS(t, url)
	defer next.Close()
	_ = tv.Close()
	expectMessage(t, next, nextReader, "offer")
	_ = writeMaskedClientFrame(next, 0x1, []byte(`{"type":"standby"}`))
	expectMessage(t, next, nextReader, "offer")
}

func TestStoppedScreenShareWaitsForTheUser(t *testing.T) {
	srv, url := startViewerServer(t)
	tv, tvReader := dialRawWS(t, url)
	defer tv.Close()
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"create_offer"}`))
	expectMessage(t, tv, tvReader, "offer")

	// The fake worker reports a closed portal session on "answer".
	_ = writeMaskedClientFrame(tv, 0x1, []byte(`{"type":"answer","sdp":"x"}`))
	expectMessage(t, tv, tvReader, "error")
	waitFor(t, "portal to be dropped", func() bool { return !srv.PortalReady() })
	res, err := http.Get(url + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var st server.StatusResponse
	if err := json.NewDecoder(res.Body).Decode(&st); err != nil || st.WorkerError != worker.ErrorPortalClosed {
		t.Fatalf("worker_error = %q (%v), want %q", st.WorkerError, err, worker.ErrorPortalClosed)
	}
}
