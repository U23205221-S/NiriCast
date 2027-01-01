package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/U23205221-S/NiriCast/internal/audio"
	"github.com/U23205221-S/NiriCast/internal/doctor"
	"github.com/U23205221-S/NiriCast/internal/netinfo"
	"github.com/U23205221-S/NiriCast/internal/niri"
	"github.com/U23205221-S/NiriCast/internal/server"
	"github.com/U23205221-S/NiriCast/internal/stream"
	"github.com/U23205221-S/NiriCast/internal/upgrade"
	"github.com/U23205221-S/NiriCast/internal/web"
	"github.com/U23205221-S/NiriCast/internal/worker"
)

var version = "dev"

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version", "--version", "-v":
			fmt.Printf("niricast %s\n", version)
			return
		case "doctor":
			results := doctor.Run(context.Background(), nil)
			fmt.Print(doctor.FormatReport(results))
			if doctor.HasFailures(results) {
				os.Exit(1)
			}
			return
		case "upgrade":
			runUpgrade(os.Args[2:])
			return
		}
	}

	port := flag.Int("port", 3131, "HTTP port the TV browser connects to")
	bindFlag := flag.String("bind", "auto", "LAN IP address to bind the TV viewer to (auto detects the single active LAN IP)")
	openLAN := flag.Bool("open-lan", false, "open the LAN TV port immediately on startup (default: closed until opened in /control)")
	noPIN := flag.Bool("no-pin", false, "disable the ephemeral 4-digit session PIN for LAN TV viewers")
	profileFlag := flag.String("profile", "gaming", "initial profile: gaming (lowest latency) or cinema (higher quality + audio)")
	fpsFlag := flag.Int("fps", 60, "target framerate: 30 (for 30 Hz TVs) or 60")
	encoderFlag := flag.String("encoder", "auto", "encoder: auto, vah264enc, nvh264enc or x264enc")
	bitrate := flag.Int("bitrate", 0, "video bitrate in kbps (0 uses the profile default)")
	maxHeight := flag.Int("max-height", 0, "maximum video height: 720, 1080, or 0 for the native resolution")
	openControl := flag.Bool("open-control", false, "open the laptop control panel in the default browser on startup")
	resetPortal := flag.Bool("reset-portal", false, "clear saved ScreenCast portal token and re-open the source picker")
	flag.Parse()

	if *fpsFlag != 30 && *fpsFlag != 60 {
		log.Fatalf("invalid --fps %d (use 30 or 60)", *fpsFlag)
	}

	if *maxHeight != 0 && *maxHeight != 720 && *maxHeight != 1080 {
		log.Fatalf("invalid --max-height %d (use 0, 720 or 1080)", *maxHeight)
	}

	profile := stream.Profile(*profileFlag)
	if profile != stream.ProfileGaming && profile != stream.ProfileCinema {
		log.Fatalf("invalid --profile %q (use gaming or cinema)", *profileFlag)
	}

	encoder := stream.DetectEncoder(nil)
	if *encoderFlag != "auto" {
		switch stream.EncoderType(*encoderFlag) {
		case stream.EncoderVAAPI, stream.EncoderNVENC, stream.EncoderX264:
			encoder = stream.EncoderType(*encoderFlag)
		default:
			log.Fatalf("invalid --encoder %q", *encoderFlag)
		}
	}

	var pairingPIN string
	if !*noPIN {
		var err error
		pairingPIN, err = server.GeneratePIN()
		if err != nil {
			log.Fatalf("generate pairing PIN: %v", err)
		}
	}

	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	// Closing the terminal must restore laptop audio too, unless nohup asked to ignore the hangup.
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()

	// Claim the port before touching the portal, so a second instance exits without opening a capture.
	localAddr := fmt.Sprintf("127.0.0.1:%d", *port)
	controlURL := fmt.Sprintf("http://%s/control", localAddr)
	localListener, err := net.Listen("tcp", localAddr)
	if err != nil {
		// Launching the app again must bring back its panel instead of failing without a visible error.
		if *openControl && isNiriCast(localAddr) {
			if err := openBrowser(controlURL); err != nil {
				log.Fatalf("open control panel: %v", err)
			}
			fmt.Printf("niricast is already running: %s\n", controlURL)
			flag.Visit(func(f *flag.Flag) {
				if f.Name != "port" && f.Name != "open-control" {
					fmt.Fprintf(os.Stderr, "warning: --%s was ignored; quit the running instance first to apply it\n", f.Name)
				}
			})
			return
		}
		log.Fatalf("localhost server: %v (is niricast already running?)", err)
	}

	sup := worker.NewSupervisor(worker.Config{
		Profile:     profile,
		Encoder:     encoder,
		FPS:         *fpsFlag,
		BitrateKbps: *bitrate,
		MaxHeight:   *maxHeight,
		EnableAudio: profile == stream.ProfileCinema,
	})
	if *resetPortal {
		if err := sup.ResetPortal(); err != nil {
			log.Printf("warning: reset portal token: %v", err)
		} else {
			fmt.Println("niricast: cleared saved portal token; select 'niri Dynamic Cast Target' in the system prompt")
		}
	}
	lanIP := *bindFlag
	if lanIP == "" || lanIP == "auto" {
		lanIP = netinfo.DetectPrimaryLANIP(nil, nil)
	}
	var lanURLs []string
	if lanIP != "" {
		lanURLs = []string{fmt.Sprintf("http://%s:%d", lanIP, *port)}
	}

	var lanCtrl *server.LANListener
	if lanIP != "" && lanIP != "127.0.0.1" {
		lanCtrl = server.NewLANListener(fmt.Sprintf("%s:%d", lanIP, *port), nil)
	}

	audioCtrl := audio.NewController(nil)
	// An instance on another port may be using its sink, so clean up only when this is the only one.
	lock, alone := joinInstances(filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "niricast.lock"))
	defer lock.Close()
	if alone {
		if err := audioCtrl.RemoveStaleSink(ctx); err != nil {
			log.Printf("warning: %v", err)
		}
	}
	defer func() {
		_ = audioCtrl.DisableTVOnly(context.Background())
	}()

	niriCtrl := niri.NewController(nil)
	srv := server.New(server.Options{
		ViewerHTML:  web.ViewerHTML(),
		ControlHTML: web.ControlHTML(),
		IconSVG:     web.IconSVG(),
		LANURLs:     lanURLs,
		Encoder:     encoder,
		Profile:     profile,
		FPS:         *fpsFlag,
		BitrateKbps: *bitrate,
		MaxHeight:   *maxHeight,
		PairingPIN:  pairingPIN,
		LAN:         lanCtrl,
		Audio:       audioCtrl,
		Niri:        niriCtrl,
		Worker:      sup,
		OnQuit:      stop,
	})
	// Start the worker after the server subscribed, so a fast portal_ready event is never missed.
	if err := sup.Start(ctx); err != nil {
		log.Fatalf("start media worker: %v", err)
	}
	defer sup.Stop()
	if lanCtrl != nil {
		lanCtrl.SetHandler(srv.ViewerHandler())
		if *openLAN {
			if err := lanCtrl.Open(); err != nil {
				log.Fatalf("open LAN viewer server (%s): %v", lanCtrl.Addr(), err)
			}
		}
	}

	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !srv.PortalReady() {
					_, _ = niriCtrl.EnsureDynamicCastTarget(ctx)
				}
			}
		}
	}()

	// Localhost-only server for the laptop control panel and Niri dynamic cast APIs.
	localSrv := &http.Server{
		Addr:              localAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	fmt.Printf("niricast: encoder=%s profile=%s fps=%d\n", encoder, profile, *fpsFlag)
	fmt.Printf("Laptop Control Panel (localhost only): %s\n", controlURL)
	if lanCtrl != nil {
		if lanCtrl.IsOpen() {
			fmt.Printf("Open on the TV browser: %s\n", lanURLs[0])
		} else {
			fmt.Printf("LAN TV port (%s) is CLOSED by default — open it from /control or pass --open-lan.\n", lanURLs[0])
		}
	} else {
		fmt.Println("No active LAN interface detected; listening on localhost only.")
	}
	if pairingPIN != "" {
		fmt.Printf("Session PIN: %s (scan QR in /control to connect without typing)\n", pairingPIN)
	}

	if *openControl {
		go func() {
			time.Sleep(300 * time.Millisecond)
			if err := openBrowser(controlURL); err != nil {
				log.Printf("warning: open control panel: %v", err)
			}
		}()
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = localSrv.Shutdown(shutdownCtx)
		if lanCtrl != nil {
			_ = lanCtrl.Close()
		}
	}()

	if err := localSrv.Serve(localListener); err != nil && err != http.ErrServerClosed {
		stop()
		log.Fatalf("localhost server: %v", err)
	}
}

func openBrowser(url string) error {
	return exec.Command("xdg-open", url).Start()
}

// isNiriCast reports whether the server at addr is another running instance.
func isNiriCast(addr string) bool {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var status struct {
		Encoder     *string `json:"encoder"`
		PortalReady *bool   `json:"portal_ready"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&status) != nil {
		return false
	}
	return status.Encoder != nil && status.PortalReady != nil
}

// joinInstances registers this process as a running instance and reports whether it is the only one.
// Every instance keeps a shared lock until it ends, even if it is killed, so the exclusive lock can be
// taken only when nobody else is running. The file is nil when the lock is unavailable.
func joinInstances(path string) (lock *os.File, alone bool) {
	if !filepath.IsAbs(path) {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	alone = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH); err != nil {
		_ = f.Close()
		return nil, false
	}
	return f, alone
}

func runUpgrade(args []string) {
	fs := flag.NewFlagSet("upgrade", flag.ExitOnError)
	checkOnly := fs.Bool("check", false, "check if a newer release is available without installing")
	force := fs.Bool("force", false, "reinstall the latest release even if already up to date")
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "niricast upgrade: unexpected arguments: %v\nUsage: niricast upgrade [--check] [--force]\n", fs.Args())
		os.Exit(2)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	res, err := upgrade.Run(ctx, upgrade.Options{
		CurrentVersion: version,
		CheckOnly:      *checkOnly,
		Force:          *force,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "niricast upgrade: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(res.Message)
}
