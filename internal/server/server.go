package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/renzosandovalmio/niricast/internal/niri"
	"github.com/renzosandovalmio/niricast/internal/qr"
	"github.com/renzosandovalmio/niricast/internal/stream"
	"github.com/renzosandovalmio/niricast/internal/worker"
)

// Options configures the HTTP + WebSocket signaling server.
type Options struct {
	ViewerHTML      []byte
	ControlHTML     []byte
	LANURLs         []string
	Encoder         stream.EncoderType
	Profile         stream.Profile
	FPS             int
	Niri            *niri.Controller
	Worker          *worker.Supervisor
	OnProfileChange func(stream.Profile) error
	OnFPSChange     func(int) error
}

// StatusResponse is returned by GET /api/status.
type StatusResponse struct {
	Encoder        string   `json:"encoder"`
	Profile        string   `json:"profile"`
	FPS            int      `json:"fps"`
	BitrateKbps    int      `json:"bitrate_kbps"`
	PortalReady    bool     `json:"portal_ready"`
	NodeID         uint32   `json:"node_id,omitempty"`
	ConnectedPeers int      `json:"connected_peers"`
	CastTarget     string   `json:"cast_target,omitempty"`
	LANURLs        []string `json:"lan_urls,omitempty"`
}

// NiriTargetsResponse is returned by GET /api/niri/targets.
type NiriTargetsResponse struct {
	Windows []niri.Window `json:"windows"`
	Outputs []niri.Output `json:"outputs"`
}

// Server coordinates Smart TV browser viewers, WebRTC signaling, and niri dynamic cast actions.
type Server struct {
	mu              sync.Mutex
	opts            Options
	portalReady     bool
	nodeID          uint32
	castTarget      string
	peerSeq         atomic.Uint64
	peers           map[string]*WSConn
	onProfileChange func(stream.Profile) error
	onFPSChange     func(int) error
}

// New constructs a Server and wires worker events to connected WebSocket peers.
func New(opts Options) *Server {
	if opts.Profile == "" {
		opts.Profile = stream.ProfileGaming
	}
	if opts.Encoder == "" {
		opts.Encoder = stream.EncoderVAAPI
	}
	if opts.FPS != 30 {
		opts.FPS = 60
	}
	s := &Server{
		opts:            opts,
		castTarget:      "monitor",
		peers:           make(map[string]*WSConn),
		onProfileChange: opts.OnProfileChange,
		onFPSChange:     opts.OnFPSChange,
	}
	if opts.Worker != nil {
		opts.Worker.OnEvent(s.handleWorkerEvent)
	}
	return s
}

// Handler returns the HTTP handler for the server.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/control", s.handleControl)
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/profile", s.handleProfile)
	mux.HandleFunc("/api/fps", s.handleFPS)
	mux.HandleFunc("/api/niri", s.handleNiri)
	mux.HandleFunc("/api/niri/targets", s.handleNiriTargets)
	mux.HandleFunc("/api/qr.svg", s.handleQR)
	return mux
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.opts.ViewerHTML)
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.opts.ControlHTML)
}

func (s *Server) handleStatus(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	profile := s.opts.Profile
	encoder := s.opts.Encoder
	fps := s.opts.FPS
	ready := s.portalReady
	nodeID := s.nodeID
	peerCount := len(s.peers)
	castTarget := s.castTarget
	lanURLs := append([]string(nil), s.opts.LANURLs...)
	s.mu.Unlock()

	cfg := stream.Config{Profile: profile, FPS: fps}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(StatusResponse{
		Encoder:        string(encoder),
		Profile:        string(profile),
		FPS:            cfg.EffectiveFPS(),
		BitrateKbps:    cfg.EffectiveBitrateKbps(),
		PortalReady:    ready,
		NodeID:         nodeID,
		ConnectedPeers: peerCount,
		CastTarget:     castTarget,
		LANURLs:        lanURLs,
	})
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Profile string `json:"profile"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	var next stream.Profile
	switch req.Profile {
	case string(stream.ProfileGaming):
		next = stream.ProfileGaming
	case string(stream.ProfileCinema):
		next = stream.ProfileCinema
	default:
		http.Error(w, "unsupported profile (use gaming or cinema)", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.opts.Profile = next
	if s.opts.Worker != nil {
		s.opts.Worker.SetProfile(next)
	}
	cb := s.onProfileChange
	s.mu.Unlock()

	if cb != nil {
		if err := cb(next); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	s.handleStatus(w, r)
}

func (s *Server) handleFPS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		FPS int `json:"fps"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.FPS != 30 && req.FPS != 60 {
		http.Error(w, "unsupported fps (use 30 or 60)", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.opts.FPS = req.FPS
	if s.opts.Worker != nil {
		s.opts.Worker.SetFPS(req.FPS)
	}
	cb := s.onFPSChange
	s.mu.Unlock()

	if cb != nil {
		if err := cb(req.FPS); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	s.handleStatus(w, r)
}

func (s *Server) handleNiri(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Niri == nil {
		http.Error(w, "niri controller not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Target string `json:"target"`
		ID     uint64 `json:"id"`
		Output string `json:"output"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	var err error
	var label string
	switch req.Target {
	case "window":
		err = s.opts.Niri.SetDynamicCastWindowID(r.Context(), req.ID)
		if req.ID > 0 {
			label = fmt.Sprintf("window:%d", req.ID)
		} else {
			label = "window"
		}
	case "monitor":
		err = s.opts.Niri.SetDynamicCastMonitorName(r.Context(), req.Output)
		if req.Output != "" {
			label = fmt.Sprintf("monitor:%s", req.Output)
		} else {
			label = "monitor"
		}
	case "clear":
		err = s.opts.Niri.ClearDynamicCastTarget(r.Context())
		label = "clear"
	default:
		http.Error(w, "unsupported target (use window, monitor, or clear)", http.StatusBadRequest)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.mu.Lock()
	s.castTarget = label
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"cast_target": label,
	})
}

func (s *Server) handleNiriTargets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Niri == nil {
		http.Error(w, "niri controller not configured", http.StatusServiceUnavailable)
		return
	}
	windows, err := s.opts.Niri.ListWindows(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	outputs, err := s.opts.Niri.ListOutputs(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(NiriTargetsResponse{
		Windows: windows,
		Outputs: outputs,
	})
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	targetURL := r.URL.Query().Get("url")
	if targetURL == "" {
		s.mu.Lock()
		if len(s.opts.LANURLs) > 0 {
			targetURL = s.opts.LANURLs[0]
		}
		s.mu.Unlock()
	}
	if targetURL == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		targetURL = fmt.Sprintf("%s://%s", scheme, r.Host)
	}
	svg, err := qr.EncodeSVG(targetURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(svg))
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	ws, err := UpgradeWS(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	peerID := fmt.Sprintf("tv-%d", s.peerSeq.Add(1))

	s.mu.Lock()
	s.peers[peerID] = ws
	wrk := s.opts.Worker
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.peers, peerID)
		s.mu.Unlock()
		if wrk != nil {
			_ = wrk.Send(worker.Command{Type: "stop_peer", PeerID: peerID})
		}
		_ = ws.Close()
	}()

	for {
		raw, err := ws.ReadText()
		if err != nil {
			return
		}
		var msg worker.Command
		if err := json.Unmarshal(raw, &msg); err != nil {
			continue
		}
		msg.PeerID = peerID
		if wrk != nil {
			_ = wrk.Send(msg)
		}
	}
}

func (s *Server) handleWorkerEvent(ev worker.Event) {
	s.mu.Lock()
	if ev.Type == "portal_ready" {
		s.portalReady = true
		s.nodeID = ev.NodeID
	}
	peer := s.peers[ev.PeerID]
	s.mu.Unlock()

	if peer != nil {
		data, err := json.Marshal(ev)
		if err == nil {
			_ = peer.WriteText(data)
		}
	}
}
