package stream_test

import (
	"strings"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/stream"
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
				"pipewiresrc name=pwsrc path=42",
				"min-buffers=8",
				"video/x-raw(memory:DMABuf),format=DMA_DRM",
				"XR24:0x0100000000000002",
				"glupload ! glcolorconvert ! video/x-raw(memory:GLMemory),format=NV12 ! gldownload ! queue leaky=downstream max-size-buffers=1",
				"vapostproc ! video/x-raw(memory:VAMemory),format=NV12",
				"vah264enc",
				"b-frames=0",
				"profile=constrained-baseline",
				"aggregate-mode=zero-latency",
				"mtu=1200",
			},
			wantAbsent: []string{
				"XR24:0x0100000000000006",
				"XR24:0x0100000000000008",
				"framerate=",
				"resend-last=true",
				"keepalive-time=",
			},
		},
		{
			name: "cinema 4k profile with VA-API enables high bitrate main profile and audio",
			cfg: stream.Config{
				NodeID:      99,
				Profile:     stream.ProfileCinema,
				Encoder:     stream.EncoderVAAPI,
				EnableAudio: true,
			},
			wantContains: []string{
				"pipewiresrc name=pwsrc path=99",
				"vah264enc",
				"profile=main",
				"opusenc",
				"rtpopuspay",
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
