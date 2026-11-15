package web

import _ "embed"

//go:embed viewer.html
var viewerHTML []byte

// ViewerHTML returns the single-file Smart TV viewer page embedded in the binary.
func ViewerHTML() []byte {
	return viewerHTML
}
