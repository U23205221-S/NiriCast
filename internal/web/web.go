package web

import _ "embed"

//go:embed viewer.html
var viewerHTML []byte

//go:embed control.html
var controlHTML []byte

//go:embed niricast.svg
var iconSVG []byte

// ViewerHTML returns the single-file Smart TV viewer page embedded in the binary.
func ViewerHTML() []byte {
	return viewerHTML
}

// ControlHTML returns the single-file Laptop Control Panel UI embedded in the binary.
func ControlHTML() []byte {
	return controlHTML
}

// IconSVG returns the app icon; packages install the same file for the desktop entry.
func IconSVG() []byte {
	return iconSVG
}
