package stream

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// EncoderType identifies the GStreamer H.264 encoder plugin.
type EncoderType string

const (
	EncoderVAAPI EncoderType = "vah264enc"
	EncoderNVENC EncoderType = "nvh264enc"
	EncoderX264  EncoderType = "x264enc"
)

// Profile defines the latency vs quality target for Smart TV streaming.
type Profile string

const (
	// ProfileGaming targets 60fps with zero B-frames, constrained-baseline H.264, and immediate RTP playout.
	ProfileGaming Profile = "gaming"
	// ProfileCinema targets up to 4K resolution, high bitrate Main profile H.264, and optional PipeWire audio.
	ProfileCinema Profile = "cinema"
)

const (
	DefaultGamingBitrateKbps   = 12000
	DefaultGaming30BitrateKbps = 8000
	DefaultCinemaBitrateKbps   = 25000
	DefaultCinema30BitrateKbps = 18000
)

// Config holds parameters used to construct the GStreamer WebRTC pipeline.
type Config struct {
	NodeID      uint32
	PipeWireFD  int
	Profile     Profile
	Encoder     EncoderType
	FPS         int
	BitrateKbps int
	EnableAudio bool
}

// DetectEncoder returns the highest-priority H.264 encoder supported by the host.
// Priority: vah264enc (DMA-BUF zero-copy on Intel/AMD iGPU) -> nvh264enc (NVIDIA NVENC) -> x264enc (CPU).
func DetectEncoder(probe func(plugin string) bool) EncoderType {
	if probe == nil {
		probe = DefaultPluginProbe
	}
	for _, candidate := range []EncoderType{EncoderVAAPI, EncoderNVENC, EncoderX264} {
		if probe(string(candidate)) {
			return candidate
		}
	}
	return EncoderX264
}

// DefaultPluginProbe checks whether gst-inspect-1.0 finds the given GStreamer element.
func DefaultPluginProbe(plugin string) bool {
	cmd := exec.Command("gst-inspect-1.0", plugin)
	return cmd.Run() == nil
}

// EffectiveFPS returns 30 when 30 fps is requested, or 60 by default.
func (c Config) EffectiveFPS() int {
	if c.FPS == 30 {
		return 30
	}
	return 60
}

// EffectiveBitrateKbps returns the configured bitrate or the profile/FPS default.
func (c Config) EffectiveBitrateKbps() int {
	if c.BitrateKbps > 0 {
		return c.BitrateKbps
	}
	if c.Profile == ProfileCinema {
		if c.EffectiveFPS() == 30 {
			return DefaultCinema30BitrateKbps
		}
		return DefaultCinemaBitrateKbps
	}
	if c.EffectiveFPS() == 30 {
		return DefaultGaming30BitrateKbps
	}
	return DefaultGamingBitrateKbps
}

// BuildPipelineSpec generates the GStreamer pipeline description feeding webrtcbin.
func BuildPipelineSpec(cfg Config) (string, error) {
	if cfg.NodeID == 0 {
		return "", errors.New("pipewire node ID must be greater than zero")
	}

	profile := cfg.Profile
	if profile == "" {
		profile = ProfileGaming
	}
	encoder := cfg.Encoder
	if encoder == "" {
		encoder = EncoderVAAPI
	}
	bitrate := cfg.EffectiveBitrateKbps()

	src := fmt.Sprintf("pipewiresrc name=pwsrc path=%d do-timestamp=true min-buffers=8", cfg.NodeID)
	if cfg.PipeWireFD > 0 {
		src = fmt.Sprintf("pipewiresrc name=pwsrc fd=%d path=%d do-timestamp=true min-buffers=8", cfg.PipeWireFD, cfg.NodeID)
	}

	h264Profile := "constrained-baseline"
	if profile == ProfileCinema {
		h264Profile = "main"
	}

	// Niri only offers BGRx as DMA-BUF. Chain verified against a live Niri session on Intel:
	//  - Request format=DMA_DRM with an explicit modifier list. Compressed Intel modifiers
	//    (0x...6 and 0x...8, CCS) are left out on purpose: they negotiate but fail to import
	//    in glupload ("Failed to upload buffer").
	//  - glupload + glcolorconvert + gldownload run immediately after pipewiresrc so the
	//    PipeWire DMA-BUF is released back to Niri's pool before the leaky queue.
	const dmabufCaps = `video/x-raw(memory:DMABuf),format=DMA_DRM,drm-format={ "XR24:0x0", "XR24:0x0100000000000001", "XR24:0x0100000000000002" }`
	const postDownloadQueue = "queue leaky=downstream max-size-buffers=1 max-size-bytes=0 max-size-time=0"

	var videoChain string
	switch encoder {
	case EncoderVAAPI:
		targetUsage := 7
		keyInt := 30
		if profile == ProfileCinema {
			targetUsage = 4
			keyInt = 60
		}
		videoChain = fmt.Sprintf(
			"%s ! %s ! glupload ! glcolorconvert ! video/x-raw(memory:GLMemory),format=NV12 ! gldownload ! %s ! vapostproc ! video/x-raw(memory:VAMemory),format=NV12 ! vah264enc rate-control=cbr bitrate=%d key-int-max=%d b-frames=0 num-slices=4 target-usage=%d",
			src, dmabufCaps, postDownloadQueue, bitrate, keyInt, targetUsage,
		)
	case EncoderNVENC:
		videoChain = fmt.Sprintf(
			"%s ! %s ! glupload ! glcolorconvert ! gldownload ! %s ! videoconvert ! nvh264enc rc-mode=cbr bitrate=%d zerolatency=true gop-size=30 bframes=0 preset=low-latency-hq",
			src, dmabufCaps, postDownloadQueue, bitrate,
		)
	default:
		videoChain = fmt.Sprintf(
			"%s ! %s ! glupload ! glcolorconvert ! gldownload ! %s ! videoconvert ! x264enc tune=zerolatency speed-preset=ultrafast bitrate=%d key-int-max=30 bframes=0 sliced-threads=true",
			src, dmabufCaps, postDownloadQueue, bitrate,
		)
	}

	spec := fmt.Sprintf(
		"webrtcbin name=sendrecv bundle-policy=max-bundle latency=0 %s ! video/x-h264,stream-format=byte-stream,alignment=au,profile=%s ! h264parse config-interval=-1 ! rtph264pay config-interval=-1 aggregate-mode=zero-latency mtu=1200 pt=96 ! application/x-rtp,media=video,encoding-name=H264,payload=96 ! sendrecv.",
		videoChain, h264Profile,
	)

	if cfg.EnableAudio {
		audioChain := "pulsesrc do-timestamp=true ! audioconvert ! audioresample ! opusenc audio-type=restricted-lowdelay frame-size=10 inband-fec=true ! rtpopuspay pt=97 ! application/x-rtp,media=audio,encoding-name=OPUS,payload=97 ! sendrecv."
		spec = spec + " " + audioChain
	}

	return spec, nil
}

// InjectSDPBitrate inserts or updates a b=AS:<bitrateKbps> line in the specified media section
// of an SDP description so Smart TV browsers (Samsung Tizen, LG webOS) do not throttle high-FPS or 4K video.
func InjectSDPBitrate(sdp string, mediaType string, bitrateKbps int) string {
	if bitrateKbps <= 0 || sdp == "" {
		return sdp
	}

	sep := "\n"
	if strings.Contains(sdp, "\r\n") {
		sep = "\r\n"
	}

	lines := strings.Split(sdp, sep)
	mediaPrefix := "m=" + mediaType
	bitrateLine := fmt.Sprintf("b=AS:%d", bitrateKbps)

	mediaIdx := -1
	for i, line := range lines {
		if strings.HasPrefix(line, mediaPrefix) {
			mediaIdx = i
			break
		}
	}
	if mediaIdx == -1 {
		return sdp
	}

	insertIdx := mediaIdx + 1
	for insertIdx < len(lines) && (strings.HasPrefix(lines[insertIdx], "i=") || strings.HasPrefix(lines[insertIdx], "c=")) {
		insertIdx++
	}

	if insertIdx < len(lines) && strings.HasPrefix(lines[insertIdx], "b=") {
		lines[insertIdx] = bitrateLine
		return strings.Join(lines, sep)
	}

	updated := make([]string, 0, len(lines)+1)
	updated = append(updated, lines[:insertIdx]...)
	updated = append(updated, bitrateLine)
	updated = append(updated, lines[insertIdx:]...)
	return strings.Join(updated, sep)
}
