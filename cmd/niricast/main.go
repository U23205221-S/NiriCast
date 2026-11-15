package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/renzosandovalmio/niricast/internal/niri"
	"github.com/renzosandovalmio/niricast/internal/server"
	"github.com/renzosandovalmio/niricast/internal/stream"
	"github.com/renzosandovalmio/niricast/internal/web"
	"github.com/renzosandovalmio/niricast/internal/worker"
)

func main() {
	port := flag.Int("port", 3131, "HTTP port the TV browser connects to")
	profileFlag := flag.String("profile", "gaming", "initial profile: gaming (lowest latency) or cinema (4K, higher bitrate, audio)")
	fpsFlag := flag.Int("fps", 60, "target framerate: 30 (for 30 Hz TVs) or 60")
	encoderFlag := flag.String("encoder", "auto", "encoder: auto, vah264enc, nvh264enc or x264enc")
	bitrate := flag.Int("bitrate", 0, "video bitrate in kbps (0 uses the profile default)")
	openControl := flag.Bool("open-control", false, "open the laptop control panel in the default browser on startup")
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sup := worker.NewSupervisor(worker.Config{
		Profile:     profile,
		Encoder:     encoder,
		FPS:         *fpsFlag,
		BitrateKbps: *bitrate,
		EnableAudio: profile == stream.ProfileCinema,
	})
	if err := sup.Start(ctx); err != nil {
		log.Fatalf("start media worker: %v", err)
	}
	defer sup.Stop()

	ips := lanAddrs()
	lanURLs := make([]string, 0, len(ips))
	for _, ip := range ips {
		lanURLs = append(lanURLs, fmt.Sprintf("http://%s:%d", ip, *port))
	}

	srv := server.New(server.Options{
		ViewerHTML:  web.ViewerHTML(),
		ControlHTML: web.ControlHTML(),
		LANURLs:     lanURLs,
		Encoder:     encoder,
		Profile:     profile,
		FPS:         *fpsFlag,
		Niri:        niri.NewController(nil),
		Worker:      sup,
	})

	httpSrv := &http.Server{
		Addr:              fmt.Sprintf(":%d", *port),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	controlURL := fmt.Sprintf("http://localhost:%d/control", *port)
	fmt.Printf("niricast: encoder=%s profile=%s fps=%d\n", encoder, profile, *fpsFlag)
	fmt.Printf("Laptop Control Panel: %s\n", controlURL)
	for _, u := range lanURLs {
		fmt.Printf("Open on the TV browser: %s\n", u)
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
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server: %v", err)
	}
}

func lanAddrs() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() || ipnet.IP.To4() == nil {
			continue
		}
		out = append(out, ipnet.IP.String())
	}
	sort.SliceStable(out, func(i, j int) bool {
		return ipPriority(out[i]) < ipPriority(out[j])
	})
	return out
}

func ipPriority(ip string) int {
	if strings.HasPrefix(ip, "192.168.") || strings.HasPrefix(ip, "10.") {
		return 0
	}
	if strings.HasPrefix(ip, "172.") {
		return 2
	}
	return 1
}
