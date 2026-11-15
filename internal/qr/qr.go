package qr

import (
	"errors"
	"fmt"
	"strings"
)

// versionSpec holds ISO/IEC 18004 Level-L single-block parameters for versions 1..6.
type versionSpec struct {
	version    int
	size       int
	dataBytes  int
	ecBytes    int
	alignCoord int // 0 if no alignment pattern (version 1)
}

var specs = []versionSpec{
	{version: 1, size: 21, dataBytes: 19, ecBytes: 7, alignCoord: 0},
	{version: 2, size: 25, dataBytes: 34, ecBytes: 10, alignCoord: 18},
	{version: 3, size: 29, dataBytes: 55, ecBytes: 15, alignCoord: 22},
	{version: 4, size: 33, dataBytes: 80, ecBytes: 20, alignCoord: 26},
	{version: 5, size: 37, dataBytes: 108, ecBytes: 26, alignCoord: 30},
	{version: 6, size: 41, dataBytes: 136, ecBytes: 36, alignCoord: 34}, // 2 blocks of (68 data, 18 ec)
}

// Level L format strings for masks 0..7 (15 bits, MSB first).
var formatBitsLevelL = [8]uint16{
	0x77c4, 0x72f3, 0x7daa, 0x789d,
	0x662f, 0x6318, 0x6c41, 0x6976,
}

// EncodeSVG encodes text into a standalone SVG QR Code (ISO/IEC 18004 Byte mode, Level L).
func EncodeSVG(text string) (string, error) {
	raw := []byte(text)
	if len(raw) == 0 {
		return "", errors.New("qr: empty payload")
	}

	var spec versionSpec
	for _, s := range specs {
		// Byte mode uses 4 mode bits + 8 length bits + 8*N data bits <= dataBytes*8.
		if len(raw)+2 <= s.dataBytes {
			spec = s
			break
		}
	}
	if spec.version == 0 {
		return "", errors.New("qr: payload exceeds maximum supported length")
	}

	codewords := buildCodewords(raw, spec)
	grid, reserved := buildBaseGrid(spec)
	placeDataBits(grid, reserved, codewords)

	// Use mask 0: (r + c) % 2 == 0.
	const maskID = 0
	for r := 0; r < spec.size; r++ {
		for c := 0; c < spec.size; c++ {
			if !reserved[r][c] && (r+c)%2 == 0 {
				grid[r][c] = !grid[r][c]
			}
		}
	}
	placeFormatBits(grid, spec.size, formatBitsLevelL[maskID])

	const quiet = 4
	total := spec.size + quiet*2
	var sb strings.Builder
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges" role="img" aria-label="QR code">`, total, total)
	fmt.Fprintf(&sb, `<rect width="%d" height="%d" fill="#ffffff"/>`, total, total)
	sb.WriteString(`<path fill="#0c0d10" d="`)
	for r := 0; r < spec.size; r++ {
		for c := 0; c < spec.size; c++ {
			if grid[r][c] {
				fmt.Fprintf(&sb, "M%d,%dh1v1h-1z", c+quiet, r+quiet)
			}
		}
	}
	sb.WriteString(`"/></svg>`)
	return sb.String(), nil
}

func buildCodewords(raw []byte, spec versionSpec) []byte {
	var bits []uint8
	appendBits := func(val int, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, uint8((val>>i)&1))
		}
	}

	// Byte mode indicator (0100) + 8-bit character count.
	appendBits(0b0100, 4)
	appendBits(len(raw), 8)
	for _, b := range raw {
		appendBits(int(b), 8)
	}

	maxBits := spec.dataBytes * 8
	for i := 0; i < 4 && len(bits) < maxBits; i++ {
		bits = append(bits, 0)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}

	data := make([]byte, 0, spec.dataBytes)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b = (b << 1) | bits[i+j]
		}
		data = append(data, b)
	}

	pads := [2]byte{0xEC, 0x11}
	for i := 0; len(data) < spec.dataBytes; i++ {
		data = append(data, pads[i%2])
	}

	if spec.version == 6 {
		// Version 6-L uses 2 blocks of 68 data bytes + 18 EC bytes each, interleaved.
		b1 := data[:68]
		b2 := data[68:136]
		ec1 := reedSolomon(b1, 18)
		ec2 := reedSolomon(b2, 18)
		out := make([]byte, 0, 172)
		for i := 0; i < 68; i++ {
			out = append(out, b1[i], b2[i])
		}
		for i := 0; i < 18; i++ {
			out = append(out, ec1[i], ec2[i])
		}
		return out
	}

	ec := reedSolomon(data, spec.ecBytes)
	return append(data, ec...)
}

func reedSolomon(data []byte, ecLen int) []byte {
	var exp [512]byte
	var logTbl [256]byte
	x := 1
	for i := 0; i < 255; i++ {
		exp[i] = byte(x)
		logTbl[x] = byte(i)
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	for i := 255; i < 512; i++ {
		exp[i] = exp[i-255]
	}
	gfMul := func(a, b byte) byte {
		if a == 0 || b == 0 {
			return 0
		}
		return exp[int(logTbl[a])+int(logTbl[b])]
	}

	// Build generator polynomial of degree ecLen.
	gen := []byte{1}
	for i := 0; i < ecLen; i++ {
		next := make([]byte, len(gen)+1)
		for j, g := range gen {
			next[j] ^= g
			next[j+1] ^= gfMul(g, exp[i])
		}
		gen = next
	}

	rem := make([]byte, ecLen)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[ecLen-1] = 0
		for j := 0; j < ecLen; j++ {
			rem[j] ^= gfMul(gen[j+1], factor)
		}
	}
	return rem
}

func buildBaseGrid(spec versionSpec) ([][]bool, [][]bool) {
	n := spec.size
	grid := make([][]bool, n)
	reserved := make([][]bool, n)
	for i := range grid {
		grid[i] = make([]bool, n)
		reserved[i] = make([]bool, n)
	}

	setModule := func(r, c int, dark bool) {
		if r >= 0 && r < n && c >= 0 && c < n {
			grid[r][c] = dark
			reserved[r][c] = true
		}
	}

	placeFinder := func(top, left int) {
		for dr := -1; dr <= 7; dr++ {
			for dc := -1; dc <= 7; dc++ {
				dark := false
				if dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6 {
					if dr == 0 || dr == 6 || dc == 0 || dc == 6 || (dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4) {
						dark = true
					}
				}
				setModule(top+dr, left+dc, dark)
			}
		}
	}

	placeFinder(0, 0)
	placeFinder(0, n-7)
	placeFinder(n-7, 0)

	if spec.alignCoord > 0 {
		cr, cc := spec.alignCoord, spec.alignCoord
		for dr := -2; dr <= 2; dr++ {
			for dc := -2; dc <= 2; dc++ {
				dark := dr == -2 || dr == 2 || dc == -2 || dc == 2 || (dr == 0 && dc == 0)
				setModule(cr+dr, cc+dc, dark)
			}
		}
	}

	for i := 8; i < n-8; i++ {
		if !reserved[6][i] {
			setModule(6, i, i%2 == 0)
		}
		if !reserved[i][6] {
			setModule(i, 6, i%2 == 0)
		}
	}

	// Dark module and format reservation.
	setModule(n-8, 8, true)
	for i := 0; i < 9; i++ {
		reserved[8][i] = true
		reserved[i][8] = true
	}
	for i := 0; i < 8; i++ {
		reserved[8][n-1-i] = true
		reserved[n-1-i][8] = true
	}

	return grid, reserved
}

func placeDataBits(grid [][]bool, reserved [][]bool, codewords []byte) {
	n := len(grid)
	bitIdx := 0
	totalBits := len(codewords) * 8

	up := true
	for col := n - 1; col > 0; col -= 2 {
		if col == 6 {
			col--
		}
		for step := 0; step < n; step++ {
			r := step
			if up {
				r = n - 1 - step
			}
			for dc := 0; dc < 2; dc++ {
				c := col - dc
				if reserved[r][c] {
					continue
				}
				var dark bool
				if bitIdx < totalBits {
					b := codewords[bitIdx/8]
					dark = ((b >> (7 - (bitIdx % 8))) & 1) == 1
					bitIdx++
				}
				grid[r][c] = dark
			}
		}
		up = !up
	}
}

func placeFormatBits(grid [][]bool, n int, fmtBits uint16) {
	bit := func(i int) bool {
		// fmtBits has bit 14 as first format bit (index 0) and bit 0 as last (index 14).
		return ((fmtBits >> (14 - i)) & 1) == 1
	}

	// Top-left horizontal (bits 0..7)
	cols := []int{0, 1, 2, 3, 4, 5, 7, 8}
	for i, c := range cols {
		grid[8][c] = bit(i)
	}
	// Top-left vertical (bits 8..14)
	rows := []int{7, 5, 4, 3, 2, 1, 0}
	for i, r := range rows {
		grid[r][8] = bit(8 + i)
	}
	// Bottom-left vertical (bits 0..6)
	for i := 0; i < 7; i++ {
		grid[n-1-i][8] = bit(i)
	}
	// Top-right horizontal (bits 7..14)
	for i := 0; i < 8; i++ {
		grid[8][n-8+i] = bit(7 + i)
	}
}
