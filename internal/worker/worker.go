package worker

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/U23205221-S/NiriCast/internal/pyenv"
	"github.com/U23205221-S/NiriCast/internal/stream"
)

//go:embed gst_worker.py
var defaultWorkerScript string

// StartupError codes.
const (
	// ErrorPythonMissing means the host has no usable Python interpreter.
	ErrorPythonMissing = "python_missing"
	// ErrorPortalRejected means the screen share request was denied or returned no stream.
	ErrorPortalRejected = "portal_rejected"
	// ErrorPortalClosed means the user or the compositor stopped the screen share.
	ErrorPortalClosed = "portal_closed"
	// ErrorWorkerCrashed means the worker keeps exiting shortly after it starts.
	ErrorWorkerCrashed = "worker_crashed"
)

const (
	defaultPythonRetry = 5 * time.Second
	// A worker that exits sooner than quickExit counts as failing and is restarted with backoff.
	quickExit         = 5 * time.Second
	minRestartDelay   = 100 * time.Millisecond
	maxRestartDelay   = 5 * time.Second
	crashedAfterExits = 3
)

// Config defines parameters for the supervised Wayland/GStreamer media worker.
type Config struct {
	Profile      stream.Profile
	Encoder      stream.EncoderType
	FPS          int
	BitrateKbps  int
	MaxHeight    int
	EnableAudio  bool
	AudioDevice  string
	TokenFile    string
	CustomScript string
	// ResolvePython selects the interpreter; nil uses pyenv.Resolve, or python3 from PATH for a CustomScript.
	ResolvePython func(ctx context.Context) (string, error)
	// PythonRetry is the wait between interpreter lookups while none is usable (default 5s).
	PythonRetry time.Duration
}

// Command is a JSON message sent from the Go supervisor to the media worker over stdin.
type Command struct {
	Type          string `json:"type"`
	PeerID        string `json:"peer_id,omitempty"`
	PipelineSpec  string `json:"pipeline_spec,omitempty"`
	FPS           int    `json:"fps,omitempty"`
	BitrateKbps   int    `json:"bitrate_kbps,omitempty"`
	SDP           string `json:"sdp,omitempty"`
	Candidate     string `json:"candidate,omitempty"`
	SDPMLineIndex int    `json:"sdpMLineIndex,omitempty"`
}

// Event is a JSON message emitted by the media worker on stdout.
type Event struct {
	Type          string `json:"type"`
	PeerID        string `json:"peer_id,omitempty"`
	NodeID        uint32 `json:"node_id,omitempty"`
	PipeWireFD    int    `json:"pw_fd,omitempty"`
	SDP           string `json:"sdp,omitempty"`
	Candidate     string `json:"candidate,omitempty"`
	SDPMLineIndex int    `json:"sdpMLineIndex,omitempty"`
	Error         string `json:"error,omitempty"`
	Code          string `json:"code,omitempty"`
}

// Supervisor manages the child Python/GStreamer process, auto-restarting it on unexpected crashes.
type Supervisor struct {
	mu       sync.Mutex
	writeMu  sync.Mutex
	cfg      Config
	stdin    io.WriteCloser
	cancel   context.CancelFunc
	nodeID   uint32
	pwFD     int
	handlers []func(Event)
	onExit   []func()

	startupError string
	resetting    bool // the next exit was requested by ResetPortal
}

// NewSupervisor creates a new media worker Supervisor.
func NewSupervisor(cfg Config) *Supervisor {
	if cfg.Profile == "" {
		cfg.Profile = stream.ProfileGaming
	}
	if cfg.Encoder == "" {
		cfg.Encoder = stream.EncoderVAAPI
	}
	if cfg.ResolvePython == nil {
		if cfg.CustomScript != "" {
			cfg.ResolvePython = func(context.Context) (string, error) { return "python3", nil }
		} else {
			cfg.ResolvePython = func(ctx context.Context) (string, error) { return pyenv.Resolve(ctx, nil, nil) }
		}
	}
	if cfg.PythonRetry <= 0 {
		cfg.PythonRetry = defaultPythonRetry
	}
	return &Supervisor{cfg: cfg}
}

// StartupError returns a stable code while the worker cannot provide a screen stream, or "" otherwise.
func (s *Supervisor) StartupError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.startupError
}

func (s *Supervisor) setStartupError(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startupError = code
}

// clearStartupError removes code unless a different problem replaced it.
func (s *Supervisor) clearStartupError(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.startupError == code {
		s.startupError = ""
	}
}

// OnEvent registers a listener for worker events.
func (s *Supervisor) OnEvent(fn func(Event)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers = append(s.handlers, fn)
}

// OnExit registers a callback invoked when the worker process ends and its portal session is gone.
func (s *Supervisor) OnExit(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onExit = append(s.onExit, fn)
}

// SetProfile updates the active streaming profile and bitrate for new or reconnected offers.
func (s *Supervisor) SetProfile(profile stream.Profile) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Profile = profile
	if s.cfg.AudioDevice == "" {
		s.cfg.EnableAudio = (profile == stream.ProfileCinema)
	}
}

// SetAudioRouting configures whether system audio is captured and from which PulseAudio/PipeWire monitor device.
func (s *Supervisor) SetAudioRouting(enableAudio bool, device string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.EnableAudio = enableAudio
	s.cfg.AudioDevice = device
}

// SetFPS updates the target framerate (30 or 60) for new or reconnected offers.
func (s *Supervisor) SetFPS(fps int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.FPS = fps
}

// SetBitrate updates the target bitrate (0 restores profile/FPS default) and applies it live when running.
func (s *Supervisor) SetBitrate(kbps int) {
	s.mu.Lock()
	s.cfg.BitrateKbps = kbps
	cfg := s.cfg
	hasStdin := s.stdin != nil
	s.mu.Unlock()

	if hasStdin {
		eff := stream.Config{
			Profile:     cfg.Profile,
			FPS:         cfg.FPS,
			BitrateKbps: cfg.BitrateKbps,
		}.EffectiveBitrateKbps()
		_ = s.Send(Command{Type: "set_bitrate", BitrateKbps: eff})
	}
}

// SetMaxHeight updates the output height cap (0 = native, 720, or 1080) for new or reconnected offers.
func (s *Supervisor) SetMaxHeight(maxHeight int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.MaxHeight = maxHeight
}

// Profile returns the currently active streaming profile.
func (s *Supervisor) Profile() stream.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.Profile
}

// Start launches the supervised worker loop in the background.
func (s *Supervisor) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.cancel != nil {
		s.mu.Unlock()
		return errors.New("supervisor already started")
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()

	readyCh := make(chan error, 1)
	go s.superviseLoop(runCtx, readyCh)
	return <-readyCh
}

// DefaultTokenPath returns the default path where the portal restore_token is persisted.
func DefaultTokenPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "niricast", "restore_token")
}

// TokenPath returns the active restore_token path for this Supervisor.
func (s *Supervisor) TokenPath() string {
	s.mu.Lock()
	tokenFile := s.cfg.TokenFile
	s.mu.Unlock()
	if tokenFile != "" {
		return tokenFile
	}
	return DefaultTokenPath()
}

// ResetPortal removes any saved portal restore_token and restarts the worker so the user can re-pick the portal source.
func (s *Supervisor) ResetPortal() error {
	if p := s.TokenPath(); p != "" {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	s.mu.Lock()
	s.nodeID = 0
	s.pwFD = 0
	s.startupError = ""
	stdin := s.stdin
	s.resetting = stdin != nil
	s.mu.Unlock()

	if stdin != nil {
		return s.Send(Command{Type: "reset_portal"})
	}
	return nil
}

// Stop terminates the supervised worker loop.
func (s *Supervisor) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	stdin := s.stdin
	s.cancel = nil
	s.stdin = nil
	s.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cancel != nil {
		cancel()
	}
}

// Send writes a command to the running media worker, automatically populating the GStreamer pipeline spec on create_offer.
func (s *Supervisor) Send(cmd Command) error {
	s.mu.Lock()
	stdin := s.stdin
	nodeID := s.nodeID
	pwFD := s.pwFD
	cfg := s.cfg
	s.mu.Unlock()

	if stdin == nil {
		return errors.New("worker stdin not ready")
	}

	if cmd.Type == "create_offer" {
		if nodeID == 0 {
			return errors.New("portal not ready (pipewire node ID is 0)")
		}
		audioDevice := cfg.AudioDevice
		if cfg.EnableAudio && audioDevice == "" {
			audioDevice = stream.DetectDefaultAudioMonitor(nil)
		}
		stCfg := stream.Config{
			NodeID:      nodeID,
			PipeWireFD:  pwFD,
			Profile:     cfg.Profile,
			Encoder:     cfg.Encoder,
			FPS:         cfg.FPS,
			BitrateKbps: cfg.BitrateKbps,
			MaxHeight:   cfg.MaxHeight,
			EnableAudio: cfg.EnableAudio,
			AudioDevice: audioDevice,
		}
		spec, err := stream.BuildPipelineSpec(stCfg)
		if err != nil {
			return err
		}
		// Always overwrite PipelineSpec and FPS server-side so callers cannot inject arbitrary pipelines.
		cmd.PipelineSpec = spec
		cmd.FPS = stCfg.EffectiveFPS()
	}

	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = stdin.Write(append(data, '\n'))
	return err
}

func (s *Supervisor) superviseLoop(ctx context.Context, firstStart chan<- error) {
	first := true
	defer func() {
		if first {
			firstStart <- ctx.Err()
		}
	}()
	python := ""
	quickExits := 0
	for {
		if ctx.Err() != nil {
			return
		}

		if python == "" {
			resolved, err := s.cfg.ResolvePython(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				if s.StartupError() != ErrorPythonMissing {
					log.Printf("media worker: %v; run 'niricast doctor' (retrying every %s)", err, s.cfg.PythonRetry)
				}
				s.setStartupError(ErrorPythonMissing)
				// Report a successful start so the control panel stays up and can show the problem.
				if first {
					first = false
					firstStart <- nil
				}
				select {
				case <-ctx.Done():
				case <-time.After(s.cfg.PythonRetry):
				}
				continue
			}
			python = resolved
			s.clearStartupError(ErrorPythonMissing)
		}

		script := s.cfg.CustomScript
		if script == "" {
			script = defaultWorkerScript
		}

		cmd := exec.CommandContext(ctx, python, "-u", "-c", script)
		cmd.Env = append(os.Environ(), "NIRICAST_ENCODER="+string(s.cfg.Encoder))
		if s.cfg.TokenFile != "" {
			cmd.Env = append(cmd.Env, "NIRICAST_TOKEN_FILE="+s.cfg.TokenFile)
		}
		cmd.Stderr = os.Stderr
		stdin, err := cmd.StdinPipe()
		if err != nil {
			if first {
				first = false
				firstStart <- err
				return
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			if first {
				first = false
				firstStart <- err
				return
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}

		if err := cmd.Start(); err != nil {
			if first {
				first = false
				firstStart <- err
				return
			}
			time.Sleep(250 * time.Millisecond)
			continue
		}

		s.mu.Lock()
		s.stdin = stdin
		s.mu.Unlock()

		if first {
			first = false
			firstStart <- nil
		}

		startedAt := time.Now()
		// A worker that outlives quickExit has recovered, even while it waits for the portal permission.
		recovered := time.AfterFunc(quickExit, func() { s.clearStartupError(ErrorWorkerCrashed) })
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			var ev Event
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				continue
			}
			s.handleEvent(ev)
		}

		_ = cmd.Wait()
		if ctx.Err() != nil {
			return
		}
		recovered.Stop()
		requested := s.handleExit()

		delay := minRestartDelay
		if requested || time.Since(startedAt) >= quickExit {
			quickExits = 0
		} else {
			quickExits++
			delay = restartDelay(quickExits)
			// The interpreter may have been removed or upgraded, so look it up again.
			python = ""
			if quickExits >= crashedAfterExits {
				s.setStartupError(ErrorWorkerCrashed)
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
}

// restartDelay doubles the wait for each consecutive quick exit, up to maxRestartDelay.
func restartDelay(quickExits int) time.Duration {
	delay := minRestartDelay
	for i := 1; i < quickExits && delay < maxRestartDelay; i++ {
		delay *= 2
	}
	return min(delay, maxRestartDelay)
}

// handleExit forgets the portal session owned by the finished process and reports whether
// ResetPortal requested the exit.
func (s *Supervisor) handleExit() bool {
	s.mu.Lock()
	requested := s.resetting
	s.resetting = false
	s.stdin = nil
	s.nodeID = 0
	s.pwFD = 0
	callbacks := append([]func(){}, s.onExit...)
	s.mu.Unlock()

	for _, fn := range callbacks {
		fn()
	}
	return requested
}

func (s *Supervisor) handleEvent(ev Event) {
	s.mu.Lock()
	if ev.Type == "portal_ready" {
		s.nodeID = ev.NodeID
		s.pwFD = ev.PipeWireFD
		if s.startupError != ErrorWorkerCrashed {
			s.startupError = ""
		}
	}
	switch ev.Code {
	case ErrorPortalRejected:
		s.startupError = ErrorPortalRejected
	case ErrorPortalClosed:
		s.startupError = ErrorPortalClosed
		s.nodeID = 0
		s.pwFD = 0
	}
	if ev.Type == "offer" && ev.SDP != "" {
		stCfg := stream.Config{
			Profile:     s.cfg.Profile,
			FPS:         s.cfg.FPS,
			BitrateKbps: s.cfg.BitrateKbps,
		}
		ev.SDP = stream.InjectSDPBitrate(ev.SDP, "video", stCfg.EffectiveBitrateKbps())
	}
	handlers := make([]func(Event), len(s.handlers))
	copy(handlers, s.handlers)
	s.mu.Unlock()

	for _, fn := range handlers {
		fn(ev)
	}
}
