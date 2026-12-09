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
	DefaultCinemaBitrateKbps   = 16000
	DefaultCinema30BitrateKbps = 10000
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
	AudioDevice string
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

// DetectDefaultAudioMonitor returns the PipeWire/PulseAudio monitor source for the default output sink.
// It returns an empty string if detection fails or the sink name contains unsafe characters.
func DetectDefaultAudioMonitor(probe func() (string, error)) string {
	if probe == nil {
		probe = defaultSinkProbe
	}
	raw, err := probe()
	if err != nil {
		return ""
	}
	sink := strings.TrimSpace(raw)
	if sink == "" || !isSafeGStreamerValue(sink) {
		return ""
	}
	if strings.HasSuffix(sink, ".monitor") {
		return sink
	}
	return sink + ".monitor"
}

func defaultSinkProbe() (string, error) {
	out, err := exec.Command("pactl", "get-default-sink").Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func isSafeGStreamerValue(v string) bool {
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.', r == '_', r == '-', r == ':', r == '@':
		default:
			return false
		}
	}
	return v != ""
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

	// Disable PipeWire clock provision on the video screencast source: Wayland compositors
	// (such as Niri) advance PipeWire ticks per damage-driven frame using a 1024/48000 quantum,
	// making GstPipeWireClock run at ~1.28x at 60 fps or stall on static/24 fps scenes.
	// Combined with pulsesrc provide-clock=false, this ensures the pipeline uses GstSystemClock.
	// Use a low-rate keepalive-time=500 (2 fps while idle) so static Extended TV screens do not
	// starve vah264enc CBR or WebRTC GCC/jitter buffers when motion resumes (unlike keepalive-time=16
	// which previously caused DMA-BUF pool exhaustion before min-buffers=8 and pre-queue gldownload).
	src := fmt.Sprintf("pipewiresrc name=pwsrc path=%d do-timestamp=true provide-clock=false min-buffers=8 keepalive-time=500", cfg.NodeID)
	if cfg.PipeWireFD > 0 {
		src = fmt.Sprintf("pipewiresrc name=pwsrc fd=%d path=%d do-timestamp=true provide-clock=false min-buffers=8 keepalive-time=500", cfg.PipeWireFD, cfg.NodeID)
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
		targetUsage := 6
		keyInt := 30
		maxQP := 36
		if profile == ProfileCinema {
			keyInt = 60
			maxQP = 28
		}
		cpbSize := bitrate / 2
		if cpbSize < 1000 {
			cpbSize = 1000
		}
		videoChain = fmt.Sprintf(
			"%s ! %s ! glupload ! glcolorconvert ! video/x-raw(memory:GLMemory),format=NV12 ! gldownload ! %s ! vapostproc ! video/x-raw(memory:VAMemory),format=NV12 ! vah264enc rate-control=cbr bitrate=%d cpb-size=%d key-int-max=%d b-frames=0 ref-frames=1 num-slices=4 target-usage=%d max-qp=%d",
			src, dmabufCaps, postDownloadQueue, bitrate, cpbSize, keyInt, targetUsage, maxQP,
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

	webrtcLatencyMs := 0
	if profile == ProfileCinema {
		webrtcLatencyMs = 40
	}

	// Decouple video/audio RTP threads before webrtcbin without dropping individual RTP packets of a keyframe
	// (a single 1080p IDR frame splits into 80-150 MTU-1200 RTP buffers; frame dropping already happens pre-encoder).
	const rtpDecoupleQueue = "queue max-size-buffers=0 max-size-bytes=0 max-size-time=100000000"

	spec := fmt.Sprintf(
		"webrtcbin name=sendrecv bundle-policy=balanced latency=%d %s ! video/x-h264,stream-format=byte-stream,alignment=au,profile=%s ! h264parse config-interval=-1 ! rtph264pay config-interval=-1 aggregate-mode=zero-latency mtu=1200 pt=96 ! application/x-rtp,media=video,encoding-name=H264,payload=96 ! %s ! sendrecv.",
		webrtcLatencyMs, videoChain, h264Profile, rtpDecoupleQueue,
	)

	if cfg.EnableAudio {
		// Avoid do-timestamp=true on pulsesrc (overwrites sample-accurate timestamps and causes chirps)
		// and set provide-clock=false alongside pipewiresrc so GstSystemClock stays authoritative.
		// Request 80ms/20ms (4 Opus frames) to match PipeWire-Pulse's negotiated ringbuffer without overruns.
		pulseSrc := "pulsesrc provide-clock=false buffer-time=80000 latency-time=20000"
		if isSafeGStreamerValue(cfg.AudioDevice) {
			pulseSrc = fmt.Sprintf(`pulsesrc device="%s" provide-clock=false buffer-time=80000 latency-time=20000`, cfg.AudioDevice)
		}
		audioChain := fmt.Sprintf(
			"%s ! audioconvert ! audioresample ! audio/x-raw,format=S16LE,rate=48000,channels=2 ! opusenc audio-type=generic bitrate=128000 frame-size=20 inband-fec=true packet-loss-percentage=5 ! rtpopuspay pt=97 ! application/x-rtp,media=audio,encoding-name=OPUS,payload=97,clock-rate=48000,encoding-params=(string)2 ! %s ! sendrecv.",
			pulseSrc, rtpDecoupleQueue,
		)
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
