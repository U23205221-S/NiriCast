package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/U23205221-S/NiriCast/internal/audio"
	"github.com/U23205221-S/NiriCast/internal/niri"
	"github.com/U23205221-S/NiriCast/internal/qr"
	"github.com/U23205221-S/NiriCast/internal/stream"
	"github.com/U23205221-S/NiriCast/internal/worker"
)

const (
	sessionCookieName     = "niricast_session"
	maxPairFailures       = 5
	maxGlobalPairFailures = 5
	pairFailWindow        = 30 * time.Second
	maxConcurrentPeers    = 4
	peerIDPrefix          = "tv-"
	defaultWSPingInterval = 15 * time.Second
	defaultWSPongTimeout  = 35 * time.Second
)

// GeneratePIN returns a cryptographically random 4-digit pairing PIN.
func GeneratePIN() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(10000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%04d", n.Int64()), nil
}

func generateSessionToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// Options configures the HTTP + WebSocket signaling server.
type Options struct {
	ViewerHTML      []byte
	ControlHTML     []byte
	IconSVG         []byte
	LANURLs         []string
	Encoder         stream.EncoderType
	Profile         stream.Profile
	FPS             int
	BitrateKbps     int
	MaxHeight       int
	PairingPIN      string
	LAN             LANController
	Audio           *audio.Controller
	Niri            *niri.Controller
	Worker          *worker.Supervisor
	OnProfileChange func(stream.Profile) error
	OnFPSChange     func(int) error
	OnQuit          func() // stops the daemon; it must return without waiting for the shutdown
	WSPingInterval  time.Duration
	WSPongTimeout   time.Duration
}

// StatusResponse is returned by GET /api/status.
type StatusResponse struct {
	Encoder        string   `json:"encoder"`
	Profile        string   `json:"profile"`
	FPS            int      `json:"fps"`
	BitrateKbps    int      `json:"bitrate_kbps"`
	CustomBitrate  int      `json:"custom_bitrate_kbps"`
	MaxHeight      int      `json:"max_height"`
	PortalReady    bool     `json:"portal_ready"`
	NodeID         uint32   `json:"node_id,omitempty"`
	ConnectedPeers int      `json:"connected_peers"`
	CastTarget     string   `json:"cast_target,omitempty"`
	LANURLs        []string `json:"lan_urls,omitempty"`
	LANAvailable   bool     `json:"lan_available"`
	LANOpen        bool     `json:"lan_open"`
	PairedIP       string   `json:"paired_ip,omitempty"`
	PairingPIN     string   `json:"pairing_pin,omitempty"`
	TVAudioOnly    bool     `json:"tv_audio_only"`
	WorkerError    string   `json:"worker_error,omitempty"`
}

// NiriTargetsResponse is returned by GET /api/niri/targets.
type NiriTargetsResponse struct {
	Windows []niri.Window `json:"windows"`
	Outputs []niri.Output `json:"outputs"`
}

type failBucket struct {
	count int
	until time.Time
}

// Server coordinates Smart TV browser viewers, WebRTC signaling, and niri dynamic cast actions.
type Server struct {
	offerMu            sync.Mutex // serializes worker sessions; take it before mu
	mu                 sync.Mutex
	opts               Options
	pairingPIN         string
	sessionToken       string
	pairedIP           string
	pairFailures       map[string]*failBucket
	globalPairFailures int
	portalReady        bool
	nodeID             uint32
	castTarget         string
	peerSeq            atomic.Uint64
	peers              map[string]*WSConn
	pendingOffers      map[string]bool
	activePeer         string
	onProfileChange    func(stream.Profile) error
	onFPSChange        func(int) error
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
	tok, err := generateSessionToken()
	if err != nil {
		panic("niricast: " + err.Error())
	}
	s := &Server{
		opts:            opts,
		pairingPIN:      strings.TrimSpace(opts.PairingPIN),
		sessionToken:    tok,
		pairFailures:    make(map[string]*failBucket),
		castTarget:      "monitor",
		peers:           make(map[string]*WSConn),
		pendingOffers:   make(map[string]bool),
		onProfileChange: opts.OnProfileChange,
		onFPSChange:     opts.OnFPSChange,
	}
	if opts.Worker != nil {
		opts.Worker.OnEvent(s.handleWorkerEvent)
		opts.Worker.OnExit(s.handleWorkerExit)
	}
	return s
}

// PortalReady reports whether the ScreenCast portal has emitted a ready PipeWire node.
func (s *Server) PortalReady() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.portalReady
}

// Handler returns the full HTTP handler for the loopback listener (laptop control panel + viewer).
// Control and Niri endpoints enforce loopback-only checks as defense in depth.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerViewerRoutes(mux)
	mux.HandleFunc("/control", s.requireLoopback(s.handleControl))
	mux.HandleFunc("/api/niri", s.requireLoopback(s.requireSameOrigin(s.handleNiri)))
	mux.HandleFunc("/api/niri/targets", s.requireLoopback(s.handleNiriTargets))
	mux.HandleFunc("/api/niri/move", s.requireLoopback(s.requireSameOrigin(s.handleNiriMove)))
	mux.HandleFunc("/api/niri/extended", s.requireLoopback(s.requireSameOrigin(s.handleNiriExtended)))
	mux.HandleFunc("/api/portal/reset", s.requireLoopback(s.requireSameOrigin(s.handlePortalReset)))
	mux.HandleFunc("/api/audio/tv-only", s.requireLoopback(s.requireSameOrigin(s.handleTVAudioOnly)))
	mux.HandleFunc("/api/lan", s.requireLoopback(s.requireSameOrigin(s.handleLAN)))
	mux.HandleFunc("/api/unpair", s.requireLoopback(s.requireSameOrigin(s.handleUnpair)))
	mux.HandleFunc("/api/qr.svg", s.requireLoopback(s.handleQR))
	mux.HandleFunc("/api/quit", s.requireLoopback(s.requireSameOrigin(s.handleQuit)))
	return withSecurityHeaders(s.requireSafeLoopbackHost(mux))
}

// ViewerHandler returns the restricted HTTP handler for the LAN listener (Smart TV viewer only).
// Control panel and Niri window-management endpoints are never mounted on this handler.
func (s *Server) ViewerHandler() http.Handler {
	mux := http.NewServeMux()
	s.registerViewerRoutes(mux)
	return withSecurityHeaders(s.requireSafeLoopbackHost(mux))
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src 'self' data:; connect-src 'self' ws: wss:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) registerViewerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/", s.requireAllowedOriginIP(s.handleIndex))
	mux.HandleFunc("/niricast.svg", s.requireAllowedOriginIP(s.handleIcon))
	mux.HandleFunc("/api/pair", s.requireAllowedOriginIP(s.requireSameOrigin(s.handlePair)))
	mux.HandleFunc("/ws", s.requireAllowedOriginIP(s.requireSameOrigin(s.requirePaired(s.handleWS))))
	mux.HandleFunc("/api/status", s.requireAllowedOriginIP(s.requirePaired(s.handleStatus)))
	mux.HandleFunc("/api/profile", s.requireAllowedOriginIP(s.requireSameOrigin(s.requirePaired(s.handleProfile))))
	mux.HandleFunc("/api/fps", s.requireAllowedOriginIP(s.requireSameOrigin(s.requirePaired(s.handleFPS))))
	mux.HandleFunc("/api/bitrate", s.requireAllowedOriginIP(s.requireSameOrigin(s.requirePaired(s.handleBitrate))))
	mux.HandleFunc("/api/resolution", s.requireAllowedOriginIP(s.requireSameOrigin(s.requirePaired(s.handleResolution))))
}

func (s *Server) requireAllowedOriginIP(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) {
			s.mu.Lock()
			paired := s.pairedIP
			s.mu.Unlock()
			if paired != "" && clientIP(r) != paired {
				http.Error(w, "forbidden: another TV is already paired", http.StatusForbidden)
				return
			}
		}
		next(w, r)
	}
}

func isLoopbackRequest(r *http.Request) bool {
	host := clientIP(r)
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		return strings.Trim(strings.TrimSpace(r.RemoteAddr), "[]")
	}
	return strings.Trim(host, "[]")
}

func isSameOriginRequest(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || r.Host == "" {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func (s *Server) requireSameOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isSameOriginRequest(r) {
			http.Error(w, "forbidden: cross-origin request rejected", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func isAllowedLoopbackHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	h := host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		h = parsedHost
	}
	h = strings.Trim(h, "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) requireSafeLoopbackHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoopbackRequest(r) && !isAllowedLoopbackHost(r.Host) {
			http.Error(w, "forbidden: invalid Host header for loopback listener", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireLoopback(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackRequest(r) || !isAllowedLoopbackHost(r.Host) {
			http.Error(w, "forbidden: control endpoints are localhost-only", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *Server) isPairedRequest(r *http.Request) bool {
	if isLoopbackRequest(r) {
		return true
	}
	s.mu.Lock()
	pin := s.pairingPIN
	tok := s.sessionToken
	paired := s.pairedIP
	s.mu.Unlock()
	if pin == "" {
		return true
	}
	if paired != "" && clientIP(r) != paired {
		return false
	}
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(tok)) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) requirePaired(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.isPairedRequest(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "pairing_required"})
			return
		}
		next(w, r)
	}
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	activePIN := s.pairingPIN
	s.mu.Unlock()
	if activePIN == "" {
		if !isLoopbackRequest(r) {
			ip := clientIP(r)
			s.mu.Lock()
			if s.pairedIP != "" && s.pairedIP != ip {
				s.mu.Unlock()
				http.Error(w, "forbidden: another TV is already paired", http.StatusForbidden)
				return
			}
			s.pairedIP = ip
			s.mu.Unlock()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
		return
	}

	var req struct {
		PIN string `json:"pin"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	pin := strings.TrimSpace(req.PIN)

	ip := clientIP(r)
	isLocal := isLoopbackRequest(r)
	now := time.Now()

	// Perform origin-IP check, rate-limit check, constant-time PIN comparison, and IP pinning
	// atomically under a single lock acquisition to prevent concurrent TOCTOU races.
	s.mu.Lock()
	if !isLocal && s.pairedIP != "" && s.pairedIP != ip {
		s.mu.Unlock()
		http.Error(w, "forbidden: another TV is already paired", http.StatusForbidden)
		return
	}
	if len(s.pairFailures) > 32 {
		for k, b := range s.pairFailures {
			if now.After(b.until) {
				delete(s.pairFailures, k)
			}
		}
	}
	bucket := s.pairFailures[ip]
	if bucket != nil {
		if now.After(bucket.until) {
			delete(s.pairFailures, ip)
			bucket = nil
		} else if bucket.count >= maxPairFailures {
			s.mu.Unlock()
			w.Header().Set("Retry-After", "30")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "too_many_attempts"})
			return
		}
	}
	if subtle.ConstantTimeCompare([]byte(pin), []byte(s.pairingPIN)) != 1 {
		if bucket == nil {
			s.pairFailures[ip] = &failBucket{count: 1, until: now.Add(pairFailWindow)}
		} else {
			bucket.count++
		}
		s.globalPairFailures++
		var detached map[string]*WSConn
		var wrk *worker.Supervisor
		if s.globalPairFailures >= maxGlobalPairFailures {
			if err := s.resetPairingLocked(false); err == nil {
				detached, wrk = s.detachAllPeersLocked()
			}
		}
		s.mu.Unlock()
		closeDetachedPeers(detached, wrk)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_pin"})
		return
	}
	delete(s.pairFailures, ip)
	s.globalPairFailures = 0
	if !isLocal {
		s.pairedIP = ip
	}
	tok := s.sessionToken
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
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

func (s *Server) handleIcon(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "image/svg+xml")
	_, _ = w.Write(s.opts.IconSVG)
}

// handleQuit stops the daemon from the panel, which is the only way when it has no terminal.
func (s *Server) handleQuit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.OnQuit == nil {
		http.Error(w, "quit is not available", http.StatusNotImplemented)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte("{}\n"))
	s.opts.OnQuit()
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

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	profile := s.opts.Profile
	encoder := s.opts.Encoder
	fps := s.opts.FPS
	bitrateKbps := s.opts.BitrateKbps
	maxHeight := s.opts.MaxHeight
	ready := s.portalReady
	nodeID := s.nodeID
	peerCount := len(s.peers)
	castTarget := s.castTarget
	lanURLs := append([]string(nil), s.opts.LANURLs...)
	pairedIP := s.pairedIP
	pairingPIN := s.pairingPIN
	lanCtrl := s.opts.LAN
	wrk := s.opts.Worker
	s.mu.Unlock()

	lanAvailable := lanCtrl != nil
	lanOpen := lanAvailable && lanCtrl.IsOpen()
	tvAudioOnly := s.opts.Audio != nil && s.opts.Audio.Enabled()
	cfg := stream.Config{Profile: profile, FPS: fps, BitrateKbps: bitrateKbps, MaxHeight: maxHeight}
	resp := StatusResponse{
		Encoder:        string(encoder),
		Profile:        string(profile),
		FPS:            cfg.EffectiveFPS(),
		BitrateKbps:    cfg.EffectiveBitrateKbps(),
		CustomBitrate:  bitrateKbps,
		MaxHeight:      cfg.EffectiveMaxHeight(),
		PortalReady:    ready,
		NodeID:         nodeID,
		ConnectedPeers: peerCount,
		CastTarget:     castTarget,
		LANURLs:        lanURLs,
		LANAvailable:   lanAvailable,
		LANOpen:        lanOpen,
		TVAudioOnly:    tvAudioOnly,
	}
	if isLoopbackRequest(r) {
		resp.PairingPIN = pairingPIN
		resp.PairedIP = pairedIP
		if wrk != nil {
			resp.WorkerError = wrk.StartupError()
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Profile string `json:"profile"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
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
	s.opts.BitrateKbps = 0
	wrk := s.opts.Worker
	cb := s.onProfileChange
	s.mu.Unlock()

	if wrk != nil {
		wrk.SetProfile(next)
		wrk.SetBitrate(0)
	}

	if cb != nil {
		if err := cb(next); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	s.renegotiateActivePeer()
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
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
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

	s.renegotiateActivePeer()
	s.handleStatus(w, r)
}

func (s *Server) handleBitrate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		BitrateKbps int `json:"bitrate_kbps"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.BitrateKbps != 0 && (req.BitrateKbps < 2000 || req.BitrateKbps > 30000) {
		http.Error(w, "unsupported bitrate_kbps (use 0 for auto, or 2000..30000)", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.opts.BitrateKbps = req.BitrateKbps
	wrk := s.opts.Worker
	s.mu.Unlock()

	if wrk != nil {
		wrk.SetBitrate(req.BitrateKbps)
	}
	s.handleStatus(w, r)
}

func (s *Server) handleResolution(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		MaxHeight int `json:"max_height"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.MaxHeight != 0 && req.MaxHeight != 720 && req.MaxHeight != 1080 {
		http.Error(w, "unsupported max_height (use 0, 720, or 1080)", http.StatusBadRequest)
		return
	}

	s.mu.Lock()
	s.opts.MaxHeight = req.MaxHeight
	wrk := s.opts.Worker
	s.mu.Unlock()

	if wrk != nil {
		wrk.SetMaxHeight(req.MaxHeight)
	}
	s.renegotiateActivePeer()
	s.handleStatus(w, r)
}

// renegotiateActivePeer re-offers the stream so the playing viewer picks up new settings.
func (s *Server) renegotiateActivePeer() {
	s.mu.Lock()
	wrk := s.opts.Worker
	peerID := s.activePeer
	if peerID == "" {
		peerID = s.newestPeerLocked()
		s.activePeer = peerID
	}
	ready := s.portalReady
	s.mu.Unlock()

	if ready && peerID != "" {
		s.offerTo(peerID, wrk)
	}
}

// offerTo starts a session for peerID if it is still the playing viewer. Checking and sending under
// offerMu keeps the worker in step with activePeer: a late offer can never evict a newer viewer, and
// a viewer that left is always stopped last.
func (s *Server) offerTo(peerID string, wrk *worker.Supervisor) {
	if wrk == nil {
		return
	}
	s.offerMu.Lock()
	defer s.offerMu.Unlock()
	s.mu.Lock()
	active := s.activePeer == peerID
	s.mu.Unlock()
	if active {
		_ = wrk.Send(worker.Command{Type: "create_offer", PeerID: peerID})
	}
}

// newestPeerLocked returns the most recently connected viewer, or "".
func (s *Server) newestPeerLocked() string {
	newest, newestSeq := "", uint64(0)
	for pid := range s.peers {
		seq, err := strconv.ParseUint(strings.TrimPrefix(pid, peerIDPrefix), 10, 64)
		if err == nil && seq > newestSeq {
			newest, newestSeq = pid, seq
		}
	}
	return newest
}

var replacedMessage = []byte(`{"type":"replaced"}`)

// canPlay reports whether peerID may stream without taking over from another viewer.
func (s *Server) canPlay(peerID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activePeer == "" || s.activePeer == peerID
}

// activatePeer makes peerID the playing viewer. The worker streams to one peer at a time, so the
// previous one is told it was replaced; otherwise both would keep reconnecting and evicting each other.
// It reports whether the portal is ready; when it is not, the offer is queued until it is.
func (s *Server) activatePeer(peerID string) bool {
	s.mu.Lock()
	var replaced *WSConn
	if s.activePeer != peerID {
		replaced = s.peers[s.activePeer]
	}
	s.activePeer = peerID
	ready := s.portalReady
	if !ready {
		s.pendingOffers = map[string]bool{peerID: true}
	}
	s.mu.Unlock()

	if replaced != nil {
		_ = replaced.WriteText(replacedMessage)
	}
	return ready
}

// removePeer forgets a disconnected viewer and hands the stream to the newest one still connected.
func (s *Server) removePeer(peerID string, wrk *worker.Supervisor) {
	s.mu.Lock()
	delete(s.peers, peerID)
	delete(s.pendingOffers, peerID)
	next := ""
	if s.activePeer == peerID {
		next = s.newestPeerLocked()
		s.activePeer = next
		if next != "" && !s.portalReady {
			s.pendingOffers[next] = true
			next = ""
		}
	}
	s.mu.Unlock()

	if wrk != nil {
		s.offerMu.Lock()
		_ = wrk.Send(worker.Command{Type: "stop_peer", PeerID: peerID})
		s.offerMu.Unlock()
	}
	if next != "" {
		s.offerTo(next, wrk)
	}
}

// handleWorkerExit drops the finished portal session and queues the playing viewer for the next one.
func (s *Server) handleWorkerExit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropPortalLocked()
}

func (s *Server) dropPortalLocked() {
	s.portalReady = false
	s.nodeID = 0
	if s.activePeer != "" {
		s.pendingOffers[s.activePeer] = true
	}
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
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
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

func (s *Server) handleNiriMove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Niri == nil {
		http.Error(w, "niri controller not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		ID     uint64 `json:"id"`
		Output string `json:"output"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.Output == "" {
		http.Error(w, "output is required", http.StatusBadRequest)
		return
	}
	if err := s.opts.Niri.MoveWindowToMonitor(r.Context(), req.ID, req.Output); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *Server) handleNiriExtended(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Niri == nil {
		http.Error(w, "niri controller not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Enabled bool   `json:"enabled"`
		Output  string `json:"output"`
		Mode    string `json:"mode"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.Output == "" {
		req.Output = "Virtual-1"
	}
	if req.Mode == "" {
		req.Mode = "1920x1080@60.000"
	}

	var label string
	if req.Enabled {
		if err := s.opts.Niri.SetOutputEnabled(r.Context(), req.Output, true); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := s.opts.Niri.SetOutputMode(r.Context(), req.Output, req.Mode); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := s.opts.Niri.SetDynamicCastMonitorName(r.Context(), req.Output); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		label = fmt.Sprintf("monitor:%s", req.Output)
	} else {
		_ = s.opts.Niri.SetDynamicCastMonitor(r.Context())
		if err := s.opts.Niri.SetOutputEnabled(r.Context(), req.Output, false); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		label = "monitor"
	}

	s.mu.Lock()
	s.castTarget = label
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"enabled":     req.Enabled,
		"output":      req.Output,
		"cast_target": label,
	})
}

func (s *Server) handlePortalReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Worker == nil {
		http.Error(w, "worker not configured", http.StatusServiceUnavailable)
		return
	}
	s.mu.Lock()
	s.portalReady = false
	s.nodeID = 0
	s.mu.Unlock()

	if err := s.opts.Worker.ResetPortal(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true})
}

func (s *Server) handleTVAudioOnly(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.Audio == nil {
		http.Error(w, "audio controller not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	if req.Enabled {
		monitor, err := s.opts.Audio.EnableTVOnly(r.Context())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if s.opts.Worker != nil {
			s.opts.Worker.SetAudioRouting(true, monitor)
		}
	} else {
		if err := s.opts.Audio.DisableTVOnly(r.Context()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		isCinema := s.opts.Profile == stream.ProfileCinema
		wrk := s.opts.Worker
		s.mu.Unlock()
		if wrk != nil {
			wrk.SetAudioRouting(isCinema, "")
		}
	}

	s.renegotiateActivePeer()
	s.handleStatus(w, r)
}

func (s *Server) detachAllPeersLocked() (map[string]*WSConn, *worker.Supervisor) {
	peers := make(map[string]*WSConn, len(s.peers))
	for pid, conn := range s.peers {
		peers[pid] = conn
	}
	s.peers = make(map[string]*WSConn)
	s.activePeer = ""
	s.pendingOffers = make(map[string]bool)
	return peers, s.opts.Worker
}

func closeDetachedPeers(peers map[string]*WSConn, wrk *worker.Supervisor) {
	for pid, conn := range peers {
		if wrk != nil {
			_ = wrk.Send(worker.Command{Type: "stop_peer", PeerID: pid})
		}
		if conn != nil {
			_ = conn.Close()
		}
	}
}

func (s *Server) resetPairingLocked(clearRateLimits bool) error {
	tok, err := generateSessionToken()
	if err != nil {
		return err
	}
	nextPIN := s.pairingPIN
	if s.pairingPIN != "" {
		prev := s.pairingPIN
		for i := 0; i < 4; i++ {
			if candidate, err := GeneratePIN(); err == nil && candidate != prev {
				nextPIN = candidate
				break
			}
		}
	}
	s.pairedIP = ""
	s.sessionToken = tok
	s.pairingPIN = nextPIN
	s.globalPairFailures = 0
	if clearRateLimits {
		s.pairFailures = make(map[string]*failBucket)
	}
	return nil
}

func (s *Server) handleLAN(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.opts.LAN == nil {
		http.Error(w, "LAN listener not configured", http.StatusServiceUnavailable)
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1024)).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	if req.Enabled {
		if err := s.opts.LAN.Open(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		if err := s.opts.LAN.Close(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		s.mu.Lock()
		resetErr := s.resetPairingLocked(true)
		detached, wrk := s.detachAllPeersLocked()
		s.mu.Unlock()
		closeDetachedPeers(detached, wrk)
		if resetErr != nil {
			http.Error(w, resetErr.Error(), http.StatusInternalServerError)
			return
		}
	}
	s.handleStatus(w, r)
}

func (s *Server) handleUnpair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.mu.Lock()
	resetErr := s.resetPairingLocked(true)
	detached, wrk := s.detachAllPeersLocked()
	s.mu.Unlock()
	closeDetachedPeers(detached, wrk)
	if resetErr != nil {
		http.Error(w, resetErr.Error(), http.StatusInternalServerError)
		return
	}
	s.handleStatus(w, r)
}

func (s *Server) isAllowedQRURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return false
	}
	if isAllowedLoopbackHost(parsed.Host) {
		return true
	}
	s.mu.Lock()
	lanURLs := append([]string(nil), s.opts.LANURLs...)
	s.mu.Unlock()
	for _, allowed := range lanURLs {
		ap, err := url.Parse(allowed)
		if err == nil && strings.EqualFold(ap.Scheme, parsed.Scheme) && strings.EqualFold(ap.Host, parsed.Host) {
			return true
		}
	}
	return false
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	targetURL := strings.TrimSpace(r.URL.Query().Get("url"))
	if targetURL != "" && !s.isAllowedQRURL(targetURL) {
		http.Error(w, "invalid qr target url", http.StatusBadRequest)
		return
	}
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
	s.mu.Lock()
	qrPIN := s.pairingPIN
	s.mu.Unlock()
	if qrPIN != "" {
		if parsed, err := url.Parse(targetURL); err == nil {
			q := parsed.Query()
			if q.Get("pin") == "" {
				q.Set("pin", qrPIN)
				parsed.RawQuery = q.Encode()
				targetURL = parsed.String()
			}
		}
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
	s.mu.Lock()
	if len(s.peers) >= maxConcurrentPeers {
		s.mu.Unlock()
		http.Error(w, "too many concurrent viewer connections", http.StatusTooManyRequests)
		return
	}
	if !isLoopbackRequest(r) {
		ip := clientIP(r)
		if s.pairedIP != "" && s.pairedIP != ip {
			s.mu.Unlock()
			http.Error(w, "forbidden: another TV is already paired", http.StatusForbidden)
			return
		}
		if s.pairedIP == "" {
			s.pairedIP = ip
		}
	}
	s.mu.Unlock()
	ws, err := UpgradeWS(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	peerID := fmt.Sprintf("%s%d", peerIDPrefix, s.peerSeq.Add(1))

	s.mu.Lock()
	if len(s.peers) >= maxConcurrentPeers {
		s.mu.Unlock()
		_ = ws.Close()
		return
	}
	if !isLoopbackRequest(r) {
		ip := clientIP(r)
		if s.pairedIP != "" && s.pairedIP != ip {
			s.mu.Unlock()
			_ = ws.Close()
			return
		}
		if s.pairingPIN != "" {
			cookie, err := r.Cookie(sessionCookieName)
			if err != nil || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(s.sessionToken)) != 1 {
				s.mu.Unlock()
				_ = ws.Close()
				return
			}
		}
	}
	s.peers[peerID] = ws
	wrk := s.opts.Worker
	pingInterval := s.opts.WSPingInterval
	pongTimeout := s.opts.WSPongTimeout
	s.mu.Unlock()

	if pingInterval <= 0 {
		pingInterval = defaultWSPingInterval
	}
	if pongTimeout <= 0 {
		pongTimeout = defaultWSPongTimeout
	}

	done := make(chan struct{})
	defer func() {
		close(done)
		s.removePeer(peerID, wrk)
		_ = ws.Close()
	}()

	_ = ws.SetReadDeadline(time.Now().Add(pongTimeout))
	ws.SetPongHandler(func() {
		_ = ws.SetReadDeadline(time.Now().Add(pongTimeout))
	})

	go func() {
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := ws.WritePing(nil); err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()

	for {
		raw, err := ws.ReadText()
		if err != nil {
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(pongTimeout))
		var incoming struct {
			Type          string `json:"type"`
			SDP           string `json:"sdp"`
			Candidate     string `json:"candidate"`
			SDPMLineIndex int    `json:"sdpMLineIndex"`
		}
		if err := json.Unmarshal(raw, &incoming); err != nil {
			continue
		}
		// Allowlist signaling message types and strip privileged fields (such as pipeline_spec or reset_portal).
		var safeCmd worker.Command
		switch incoming.Type {
		case "create_offer":
			safeCmd = worker.Command{Type: "create_offer", PeerID: peerID}
		case "standby":
			// A replaced viewer that reconnects waits for its turn instead of taking the stream back.
			if !s.canPlay(peerID) {
				_ = ws.WriteText(replacedMessage)
				continue
			}
			safeCmd = worker.Command{Type: "create_offer", PeerID: peerID}
		case "answer":
			safeCmd = worker.Command{Type: "answer", PeerID: peerID, SDP: incoming.SDP}
		case "ice":
			safeCmd = worker.Command{Type: "ice", PeerID: peerID, Candidate: incoming.Candidate, SDPMLineIndex: incoming.SDPMLineIndex}
		default:
			continue
		}
		if !s.dispatchPeerCommand(safeCmd, wrk) {
			continue
		}
	}
}

func (s *Server) dispatchPeerCommand(msg worker.Command, wrk *worker.Supervisor) bool {
	var safe worker.Command
	switch msg.Type {
	case "create_offer":
		safe = worker.Command{Type: "create_offer", PeerID: msg.PeerID}
	case "answer":
		safe = worker.Command{Type: "answer", PeerID: msg.PeerID, SDP: msg.SDP}
	case "ice":
		safe = worker.Command{Type: "ice", PeerID: msg.PeerID, Candidate: msg.Candidate, SDPMLineIndex: msg.SDPMLineIndex}
	default:
		return false
	}

	if safe.Type == "create_offer" {
		if !s.activatePeer(safe.PeerID) {
			return false
		}
		s.offerTo(safe.PeerID, wrk)
		return true
	}
	if wrk != nil {
		_ = wrk.Send(safe)
	}
	return true
}

func (s *Server) handleWorkerEvent(ev worker.Event) {
	var pending []string
	s.mu.Lock()
	if ev.Type == "portal_ready" {
		s.portalReady = true
		s.nodeID = ev.NodeID
		for pid := range s.pendingOffers {
			pending = append(pending, pid)
		}
		s.pendingOffers = make(map[string]bool)
	}
	if ev.Code == worker.ErrorPortalClosed {
		s.dropPortalLocked()
	}
	peer := s.peers[ev.PeerID]
	wrk := s.opts.Worker
	s.mu.Unlock()

	for _, pid := range pending {
		s.offerTo(pid, wrk)
	}

	if peer != nil {
		data, err := json.Marshal(ev)
		if err == nil {
			_ = peer.WriteText(data)
		}
	}
}
