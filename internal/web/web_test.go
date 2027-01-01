package web_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/U23205221-S/NiriCast/internal/web"
)

func TestViewerHTML(t *testing.T) {
	html := string(web.ViewerHTML())

	required := []struct {
		name string
		want string
	}{
		{"WebSocket signaling endpoint", `"/ws"`},
		{"standard fullscreen request", "requestFullscreen"},
		{"WebKit prefixed fullscreen for older Tizen/webOS", "webkitRequestFullscreen"},
		{"iOS style video fullscreen fallback", "webkitEnterFullscreen"},
		{"profile switch endpoint", "/api/profile"},
		{"autoplay without audio gate", "playsinline"},
		{"loading state", `data-state="connecting"`},
		{"error state", `data-state="error"`},
		{"empty state", `data-state="waiting"`},
		{"visible keyboard focus style", ":focus-visible"},
		{"zero playout delay hint to prevent buffer buildup", "playoutDelayHint"},
		{"standard WebRTC jitter buffer target for low-latency playback", "jitterBufferTarget"},
		{"live receiver jitter buffer delay telemetry", "jitterBufferDelay"},
		{"live video decode time telemetry", "totalDecodeTime"},
		{"live dropped frame telemetry", "framesDropped"},
		{"manual 30/60 fps selector endpoint", "/api/fps"},
		{"session PIN pairing endpoint", "/api/pair"},
		{"single-field numeric PIN input for Smart TV IME", `type="tel" inputmode="numeric"`},
		{"audio mute/unmute toggle", "btn-audio"},
		{"dedicated audio element separate from video", `<audio id="audio"`},
		{"accumulates video and audio tracks on MediaStream", "addTrack"},
		{"live WebRTC stats telemetry", "getStats"},
		{"fullscreen Smart TV GPU compositor anchor", `id="compositor-anchor"`},
	}
	for _, tt := range required {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(html, tt.want) {
				t.Fatalf("viewer HTML missing %q", tt.want)
			}
		})
	}

	t.Run("contains no em dash character", func(t *testing.T) {
		if strings.ContainsRune(html, '\u2014') {
			t.Fatal("viewer HTML must not contain an em dash")
		}
	})

	t.Run("does not remove focus outline without replacement", func(t *testing.T) {
		if strings.Contains(html, "outline: none") || strings.Contains(html, "outline:none") {
			t.Fatal("viewer HTML must not disable focus outlines")
		}
	})
}

func TestControlHTML(t *testing.T) {
	html := string(web.ControlHTML())

	required := []struct {
		name string
		want string
	}{
		{"status endpoint", "/api/status"},
		{"profile endpoint", "/api/profile"},
		{"fps endpoint", "/api/fps"},
		{"live bitrate endpoint", "/api/bitrate"},
		{"collapsible quick start guide for newcomers", `id="quick-guide"`},
		{"progressive disclosure help tooltips", `class="help-tip"`},
		{"max resolution endpoint", "/api/resolution"},
		{"niri action endpoint", "/api/niri"},
		{"niri targets endpoint", "/api/niri/targets"},
		{"qr code endpoint", "/api/qr.svg"},
		{"session PIN display", "pairing-pin"},
		{"LAN port toggle endpoint", "/api/lan"},
		{"unpair TV endpoint", "/api/unpair"},
		{"language toggle EN", "btn-lang-en"},
		{"language toggle ES", "btn-lang-es"},
		{"language preference persistence", "niricast_lang"},
		{"visible keyboard focus style", ":focus-visible"},
		{"loading state", `data-state="loading"`},
		{"error state", `data-state="error"`},
		{"empty state", `data-state="empty"`},
	}
	for _, tt := range required {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(html, tt.want) {
				t.Fatalf("control HTML missing %q", tt.want)
			}
		})
	}

	t.Run("contains no em dash character", func(t *testing.T) {
		if strings.ContainsRune(html, '\u2014') {
			t.Fatal("control HTML must not contain an em dash")
		}
	})

	t.Run("does not remove focus outline without replacement", func(t *testing.T) {
		if strings.Contains(html, "outline: none") || strings.Contains(html, "outline:none") {
			t.Fatal("control HTML must not disable focus outlines")
		}
	})
}

func TestControlHTMLSpanishOrthography(t *testing.T) {
	html := string(web.ControlHTML())
	_, es, ok := strings.Cut(html, "\n        es: {")
	if !ok {
		t.Fatal("Spanish dictionary not found")
	}
	es, _, ok = strings.Cut(es, "\n      };")
	if !ok {
		t.Fatal("end of Spanish dictionary not found")
	}

	unaccented := regexp.MustCompile(`(?i)\b(\w*cion|sesion|guia|rapid[ao]s?|dialogo|digitos?|telemetria|dinamic[ao]|peliculas?|envi[ao]|nitidos?|ahi|max|esta cerrado|como funciona)\b`)
	for _, line := range strings.Split(es, "\n") {
		_, value, ok := strings.Cut(line, `: "`)
		if !ok {
			continue
		}
		if m := unaccented.FindString(value); m != "" {
			t.Errorf("missing accent in %q: %s", m, strings.TrimSpace(line))
		}
		if strings.Contains(value, "?") && !strings.Contains(value, "¿") {
			t.Errorf("missing opening question mark: %s", strings.TrimSpace(line))
		}
	}
}

func TestControlHTMLReportsWorkerError(t *testing.T) {
	html := string(web.ControlHTML())
	if !strings.Contains(html, "st.worker_error") {
		t.Fatal("control panel must render worker_error from /api/status")
	}
	if n := strings.Count(html, "workerPythonMissing: "); n != 2 {
		t.Fatalf("workerPythonMissing translations = %d, want 2 (en, es)", n)
	}
}

func TestControlHTMLTranslatesEveryMessage(t *testing.T) {
	html := string(web.ControlHTML())
	_, dict, _ := strings.Cut(html, "\n        en: {")
	en, rest, _ := strings.Cut(dict, "\n        es: {")
	es, script, _ := strings.Cut(rest, "\n      };")

	key := regexp.MustCompile(`(?m)^ {10}(\w+): "`)
	keys := func(block string) map[string]bool {
		found := map[string]bool{}
		for _, m := range key.FindAllStringSubmatch(block, -1) {
			found[m[1]] = true
		}
		return found
	}
	enKeys, esKeys := keys(en), keys(es)
	if len(enKeys) == 0 {
		t.Fatal("English dictionary not found")
	}
	for k := range enKeys {
		if !esKeys[k] {
			t.Errorf("missing Spanish text for %q", k)
		}
	}
	for k := range esKeys {
		if !enKeys[k] {
			t.Errorf("missing English text for %q", k)
		}
	}
	if m := regexp.MustCompile(`setBanner\(\w+, "\w+", "[^"]+`).FindString(script); m != "" {
		t.Errorf("banner text bypasses translation: %s", m)
	}
}

func TestViewerHTMLTranslatesEveryMessage(t *testing.T) {
	html := string(web.ViewerHTML())
	_, dict, _ := strings.Cut(html, "\n    en: {")
	en, rest, _ := strings.Cut(dict, "\n    es: {")
	es, script, ok := strings.Cut(rest, "\n  };")
	if !ok {
		t.Fatal("viewer dictionaries not found")
	}
	key := regexp.MustCompile(`(?m)^ {6}(\w+): "`)
	defined := map[string]int{}
	for _, block := range []string{en, es} {
		for _, m := range key.FindAllStringSubmatch(block, -1) {
			defined[m[1]]++
		}
	}
	for k, n := range defined {
		if n != 2 {
			t.Errorf("%q is defined in %d of 2 languages", k, n)
		}
	}
	for _, m := range regexp.MustCompile(`\bt\("(\w+)"\)|data-i18n="(\w+)"`).FindAllStringSubmatch(html, -1) {
		if k := m[1] + m[2]; defined[k] == 0 {
			t.Errorf("message %q has no text", k)
		}
	}
	// Old Smart TV browsers only understand ES5.
	if m := regexp.MustCompile("(?m)=>|^\\s*(const|let) |`").FindString(script); m != "" {
		t.Errorf("viewer script is not ES5: %q", m)
	}
}

func TestControlHTMLCanQuit(t *testing.T) {
	html := string(web.ControlHTML())
	for _, want := range []string{`id="btn-quit"`, `"/api/quit"`, `id="stopped"`, `data-i18n="quit"`} {
		if !strings.Contains(html, want) {
			t.Errorf("control panel is missing %s", want)
		}
	}
}

func TestPagesUseTheAppIcon(t *testing.T) {
	if !strings.HasPrefix(string(web.IconSVG()), "<svg ") {
		t.Fatal("the icon is not an SVG")
	}
	for name, html := range map[string][]byte{"control": web.ControlHTML(), "viewer": web.ViewerHTML()} {
		if !strings.Contains(string(html), `<link rel="icon" type="image/svg+xml" href="/niricast.svg">`) {
			t.Errorf("%s does not link the icon", name)
		}
	}
}
