package qr_test

import (
	"strings"
	"testing"

	"github.com/renzosandovalmio/niricast/internal/qr"
)

func TestEncodeSVG(t *testing.T) {
	svg, err := qr.EncodeSVG("http://192.168.1.61:3131")
	if err != nil {
		t.Fatalf("EncodeSVG error = %v", err)
	}
	if !strings.HasPrefix(svg, "<svg") || !strings.Contains(svg, "</svg>") {
		t.Fatalf("expected valid SVG document, got %q", svg)
	}
	if !strings.Contains(svg, "<path") && !strings.Contains(svg, "<rect") {
		t.Fatalf("expected SVG modules in output")
	}

	t.Run("rejects empty or oversized input", func(t *testing.T) {
		if _, err := qr.EncodeSVG(""); err == nil {
			t.Fatal("expected error for empty input")
		}
		if _, err := qr.EncodeSVG(strings.Repeat("a", 300)); err == nil {
			t.Fatal("expected error for oversized input")
		}
	})
}
