package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/renzosandovalmio/niricast/internal/audio"
	"github.com/renzosandovalmio/niricast/internal/doctor"
	"github.com/renzosandovalmio/niricast/internal/netinfo"
	"github.com/renzosandovalmio/niricast/internal/niri"
	"github.com/renzosandovalmio/niricast/internal/server"
	"github.com/renzosandovalmio/niricast/internal/stream"
	"github.com/renzosandovalmio/niricast/internal/web"
	"github.com/renzosandovalmio/niricast/internal/worker"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		results := doctor.Run(context.Background(), nil)
		fmt.Print(doctor.FormatReport(results))
		if doctor.HasFailures(results) {
			os.Exit(1)
		}
		return
	}

	port := flag.Int("port", 3131, "HTTP port the TV browser connects to")
	bindFlag := flag.String("bind", "auto", "LAN IP address to bind the TV viewer to (auto detects the single active LAN IP)")
	noPIN := flag.Bool("no-pin", false, "disable the ephemeral 4-digit session PIN for LAN TV viewers")
	profileFlag := flag.String("profile", "gaming", "initial profile: gaming (lowest latency) or cinema (higher quality + audio)")
	fpsFlag := flag.Int("fps", 60, "target framerate: 30 (for 30 Hz TVs) or 60")
	encoderFlag := flag.String("encoder", "auto", "encoder: auto, vah264enc, nvh264enc or x264enc")
	bitrate := flag.Int("bitrate", 0, "video bitrate in kbps (0 uses the profile default)")
	openControl := flag.Bool("open-control", false, "open the laptop control panel in the default browser on startup")
	resetPortal := flag.Bool("reset-portal", false, "clear saved ScreenCast portal token and re-open the source picker")
	flag.Parse()

	if *fpsFlag != 30 && *fpsFlag != 60 {
		log.Fatalf("invalid --fps %d (use 30 or 60)", *fpsFlag)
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sup := worker.NewSupervisor(worker.Config{
		Profile:     profile,
		Encoder:     encoder,
		FPS:         *fpsFlag,
		BitrateKbps: *bitrate,
		EnableAudio: profile == stream.ProfileCinema,
	})
	if *resetPortal {
		if err := sup.ResetPortal(); err != nil {
			log.Printf("warning: reset portal token: %v", err)
		} else {
			fmt.Println("niricast: cleared saved portal token; select 'niri Dynamic Cast Target' in the system prompt")
		}
	}
	if err := sup.Start(ctx); err != nil {
		log.Fatalf("start media worker: %v", err)
	}
	defer sup.Stop()

	lanIP := *bindFlag
	if lanIP == "" || lanIP == "auto" {
		lanIP = netinfo.DetectPrimaryLANIP(nil, nil)
	}
	var lanURLs []string
	if lanIP != "" {
		lanURLs = []string{fmt.Sprintf("http://%s:%d", lanIP, *port)}
	}

	audioCtrl := audio.NewController(nil)
	defer func() {
		_ = audioCtrl.DisableTVOnly(context.Background())
	}()

	niriCtrl := niri.NewController(nil)
	srv := server.New(server.Options{
		ViewerHTML:  web.ViewerHTML(),
		ControlHTML: web.ControlHTML(),
		LANURLs:     lanURLs,
		Encoder:     encoder,
		Profile:     profile,
		FPS:         *fpsFlag,
		PairingPIN:  pairingPIN,
		Audio:       audioCtrl,
		Niri:        niriCtrl,
		Worker:      sup,
	})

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
		Addr:              fmt.Sprintf("127.0.0.1:%d", *port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Optional LAN listener bound strictly to the single detected LAN IP (viewer + WebRTC only).
	var lanSrv *http.Server
	if lanIP != "" && lanIP != "127.0.0.1" {
		lanSrv = &http.Server{
			Addr:              fmt.Sprintf("%s:%d", lanIP, *port),
			Handler:           srv.ViewerHandler(),
			ReadHeaderTimeout: 5 * time.Second,
		}
	}

	controlURL := fmt.Sprintf("http://127.0.0.1:%d/control", *port)
	fmt.Printf("niricast: encoder=%s profile=%s fps=%d\n", encoder, profile, *fpsFlag)
	fmt.Printf("Laptop Control Panel (localhost only): %s\n", controlURL)
	if len(lanURLs) > 0 {
		fmt.Printf("Open on the TV browser: %s\n", lanURLs[0])
	} else {
		fmt.Println("No active LAN interface detected; listening on localhost only.")
	}
	if pairingPIN != "" {
		fmt.Printf("Session PIN: %s (scan QR in /control to connect without typing)\n", pairingPIN)
	}

	if *openControl {
		go func() {
			time.Sleep(300 * time.Millisecond)
			_ = exec.Command("xdg-open", controlURL).Start()
		}()
	}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = localSrv.Shutdown(shutdownCtx)
		if lanSrv != nil {
			_ = lanSrv.Shutdown(shutdownCtx)
		}
	}()

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := localSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("localhost server: %w", err)
		}
	}()
	if lanSrv != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := lanSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				errCh <- fmt.Errorf("LAN viewer server (%s): %w", lanSrv.Addr, err)
			}
		}()
	}

	go func() {
		wg.Wait()
		close(errCh)
	}()

	for err := range errCh {
		if err != nil {
			stop()
			log.Fatalf("%v", err)
		}
	}
}
