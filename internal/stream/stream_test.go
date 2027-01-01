package stream_test

import (
	"strings"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/stream"
)

func TestDetectEncoder(t *testing.T) {
	tests := []struct {
		name      string
		available map[string]bool
		want      stream.EncoderType
	}{
		{
			name:      "prefers Intel/AMD VA-API vah264enc for DMA-BUF zero-copy",
			available: map[string]bool{"vah264enc": true, "nvh264enc": true, "x264enc": true},
			want:      stream.EncoderVAAPI,
		},
		{
			name:      "falls back to NVIDIA nvh264enc when VA-API is absent",
			available: map[string]bool{"nvh264enc": true, "x264enc": true},
			want:      stream.EncoderNVENC,
		},
		{
			name:      "falls back to software x264enc when hardware encoders are absent",
			available: map[string]bool{"x264enc": true},
			want:      stream.EncoderX264,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stream.DetectEncoder(func(plugin string) bool {
				return tt.available[plugin]
			})
			if got != tt.want {
				t.Fatalf("DetectEncoder() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildPipelineSpec(t *testing.T) {
	tests := []struct {
		name         string
		cfg          stream.Config
		wantContains []string
		wantAbsent   []string
		wantErr      bool
	}{
		{
			name: "gaming profile with VA-API uses DMABuf zero-copy and constrained-baseline 60fps",
			cfg: stream.Config{
				NodeID:  42,
				Profile: stream.ProfileGaming,
				Encoder: stream.EncoderVAAPI,
			},
			wantContains: []string{
				"pipewiresrc name=pwsrc path=42 do-timestamp=true provide-clock=false min-buffers=8",
				"video/x-raw(memory:DMABuf),format=DMA_DRM",
				"XR24:0x0100000000000002",
				"glupload ! glcolorconvert ! video/x-raw(memory:GLMemory),format=NV12 ! gldownload ! queue leaky=downstream max-size-buffers=1",
				"vapostproc ! video/x-raw(memory:VAMemory),format=NV12",
				"vah264enc name=venc",
				"cpb-size=3000",
				"key-int-max=180",
				"ref-frames=1",
				`capssetter caps="video/x-raw(memory:VAMemory),framerate=60/1" ! vah264enc name=venc rate-control=vbr target-percentage=90`,
				"b-frames=0",
				"profile=constrained-baseline",
				"webrtcbin name=sendrecv bundle-policy=balanced latency=0",
				"aggregate-mode=zero-latency",
				"mtu=1200",
				"queue max-size-buffers=0 max-size-bytes=0 max-size-time=100000000 ! sendrecv.",
			},
			wantAbsent: []string{
				"XR24:0x0100000000000006",
				"XR24:0x0100000000000008",
				"vapostproc ! video/x-raw(memory:VAMemory),format=NV12,framerate=",
				"max-qp=",
				"rate-control=cbr",
				"resend-last=true",
				"keepalive-time=",
				"leaky=downstream max-size-buffers=2",
			},
		},
		{
			name: "cinema profile with VA-API uses constrained-baseline for low TV decoder lag, higher bitrate, and system monitor audio",
			cfg: stream.Config{
				NodeID:      99,
				PipeWireFD:  7,
				Profile:     stream.ProfileCinema,
				Encoder:     stream.EncoderVAAPI,
				EnableAudio: true,
				AudioDevice: "alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink.monitor",
			},
			wantContains: []string{
				"pipewiresrc name=pwsrc fd=7 path=99 do-timestamp=true provide-clock=false min-buffers=8",
				"vah264enc",
				"bitrate=16000",
				"cpb-size=4000",
				"key-int-max=180",
				"ref-frames=1",
				"target-usage=6",
				"rate-control=vbr",
				"profile=constrained-baseline",
				"webrtcbin name=sendrecv bundle-policy=balanced latency=0",
				"queue max-size-buffers=0 max-size-bytes=0 max-size-time=100000000 ! sendrecv.",
				`pulsesrc device="alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink.monitor" provide-clock=false buffer-time=80000 latency-time=20000`,
				"audio/x-raw,format=S16LE,rate=48000,channels=2",
				"opusenc audio-type=generic bitrate=128000 frame-size=20 inband-fec=true packet-loss-percentage=5",
				"rtpopuspay pt=97",
				"application/x-rtp,media=audio,encoding-name=OPUS,payload=97,clock-rate=48000,encoding-params=(string)2",
			},
			wantAbsent: []string{
				"profile=main",
				"latency=40",
				"pulsesrc device=\"alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink.monitor\" do-timestamp=true",
				"restricted-lowdelay",
				"frame-size=10",
			},
		},
		{
			name: "VA-API with 1080p max height scales via vapostproc with add-borders",
			cfg: stream.Config{
				NodeID:    42,
				Profile:   stream.ProfileGaming,
				Encoder:   stream.EncoderVAAPI,
				MaxHeight: 1080,
			},
			wantContains: []string{
				"vapostproc add-borders=true ! video/x-raw(memory:VAMemory),format=NV12,width=1920,height=1080",
				"vah264enc name=venc",
			},
		},
		{
			name: "x264 with 720p max height scales via videoscale with add-borders",
			cfg: stream.Config{
				NodeID:    42,
				Profile:   stream.ProfileGaming,
				Encoder:   stream.EncoderX264,
				MaxHeight: 720,
			},
			wantContains: []string{
				"videoscale add-borders=true ! video/x-raw,width=1280,height=720 ! videoconvert ! x264enc name=venc",
				"key-int-max=180",
			},
		},
		{
			name: "rejects zero node ID",
			cfg: stream.Config{
				NodeID:  0,
				Profile: stream.ProfileGaming,
				Encoder: stream.EncoderVAAPI,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			spec, err := stream.BuildPipelineSpec(tt.cfg)
			if (err != nil) != tt.wantErr {
				t.Fatalf("BuildPipelineSpec() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			for _, sub := range tt.wantContains {
				if !strings.Contains(spec, sub) {
					t.Errorf("BuildPipelineSpec() = %q, missing %q", spec, sub)
				}
			}
			for _, sub := range tt.wantAbsent {
				if strings.Contains(spec, sub) {
					t.Errorf("BuildPipelineSpec() = %q, must not contain %q (rigid caps break PipeWire negotiation)", spec, sub)
				}
			}
		})
	}
}

func TestEffectiveFPSAndBitrate(t *testing.T) {
	t.Run("defaults to 60 fps and 12000 kbps for gaming", func(t *testing.T) {
		cfg := stream.Config{Profile: stream.ProfileGaming}
		if cfg.EffectiveFPS() != 60 {
			t.Fatalf("EffectiveFPS() = %d, want 60", cfg.EffectiveFPS())
		}
		if cfg.EffectiveBitrateKbps() != 12000 {
			t.Fatalf("EffectiveBitrateKbps() = %d, want 12000", cfg.EffectiveBitrateKbps())
		}
	})

	t.Run("30 fps gaming lowers default bitrate to 8000 kbps for 30 Hz TVs", func(t *testing.T) {
		cfg := stream.Config{Profile: stream.ProfileGaming, FPS: 30}
		if cfg.EffectiveFPS() != 30 {
			t.Fatalf("EffectiveFPS() = %d, want 30", cfg.EffectiveFPS())
		}
		if cfg.EffectiveBitrateKbps() != 8000 {
			t.Fatalf("EffectiveBitrateKbps() = %d, want 8000", cfg.EffectiveBitrateKbps())
		}
	})

	t.Run("cinema profile uses TV-friendly bitrates at 60 and 30 fps", func(t *testing.T) {
		c60 := stream.Config{Profile: stream.ProfileCinema, FPS: 60}
		if c60.EffectiveBitrateKbps() != 16000 {
			t.Fatalf("cinema 60fps bitrate = %d, want 16000", c60.EffectiveBitrateKbps())
		}
		c30 := stream.Config{Profile: stream.ProfileCinema, FPS: 30}
		if c30.EffectiveBitrateKbps() != 10000 {
			t.Fatalf("cinema 30fps bitrate = %d, want 10000", c30.EffectiveBitrateKbps())
		}
	})
}

func TestDetectDefaultAudioMonitor(t *testing.T) {
	t.Run("appends .monitor to default sink name", func(t *testing.T) {
		got := stream.DetectDefaultAudioMonitor(func() (string, error) {
			return "alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink\n", nil
		})
		want := "alsa_output.pci-0000_00_1f.3.HiFi__Speaker__sink.monitor"
		if got != want {
			t.Fatalf("DetectDefaultAudioMonitor() = %q, want %q", got, want)
		}
	})

	t.Run("preserves existing .monitor suffix and rejects unsafe characters", func(t *testing.T) {
		got := stream.DetectDefaultAudioMonitor(func() (string, error) {
			return "easyeffects_sink.monitor\n", nil
		})
		if got != "easyeffects_sink.monitor" {
			t.Fatalf("DetectDefaultAudioMonitor() = %q, want easyeffects_sink.monitor", got)
		}

		bad := stream.DetectDefaultAudioMonitor(func() (string, error) {
			return "sink\" ! fakesink", nil
		})
		if bad != "" {
			t.Fatalf("DetectDefaultAudioMonitor(unsafe) = %q, want empty", bad)
		}
	})
}

func TestInjectSDPBitrate(t *testing.T) {
	rawSDP := strings.Join([]string{
		"v=0",
		"o=- 12345 2 IN IP4 127.0.0.1",
		"s=-",
		"m=video 9 UDP/TLS/RTP/SAVPF 96",
		"c=IN IP4 0.0.0.0",
		"a=rtpmap:96 H264/90000",
		"a=fmtp:96 packetization-mode=1;profile-level-id=42e01f",
	}, "\r\n")

	t.Run("inserts b=AS line after c= in video section", func(t *testing.T) {
		got := stream.InjectSDPBitrate(rawSDP, "video", 25000)
		wantFragment := "m=video 9 UDP/TLS/RTP/SAVPF 96\r\nc=IN IP4 0.0.0.0\r\nb=AS:25000\r\na=rtpmap:96 H264/90000"
		if !strings.Contains(got, wantFragment) {
			t.Fatalf("InjectSDPBitrate() result:\n%s\nmissing fragment:\n%s", got, wantFragment)
		}
	})

	t.Run("replaces existing b=AS line in video section", func(t *testing.T) {
		first := stream.InjectSDPBitrate(rawSDP, "video", 25000)
		second := stream.InjectSDPBitrate(first, "video", 55000)
		if strings.Contains(second, "b=AS:25000") {
			t.Fatalf("expected old bitrate to be replaced, got:\n%s", second)
		}
		if !strings.Contains(second, "b=AS:55000") {
			t.Fatalf("expected new bitrate b=AS:55000, got:\n%s", second)
		}
	})
}

func TestHardwareEncodersAreToldTheTargetFramerate(t *testing.T) {
	for _, tt := range []struct {
		encoder stream.EncoderType
		fps     int
		want    string
	}{
		{stream.EncoderVAAPI, 30, `capssetter caps="video/x-raw(memory:VAMemory),framerate=30/1" ! vah264enc`},
		{stream.EncoderNVENC, 60, `capssetter caps="video/x-raw,framerate=60/1" ! nvh264enc`},
		{stream.EncoderNVENC, 30, `capssetter caps="video/x-raw,framerate=30/1" ! nvh264enc`},
	} {
		spec, err := stream.BuildPipelineSpec(stream.Config{NodeID: 1, Encoder: tt.encoder, FPS: tt.fps})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(spec, tt.want) {
			t.Errorf("%s at %d fps: missing %q in\n%s", tt.encoder, tt.fps, tt.want, spec)
		}
	}
}
