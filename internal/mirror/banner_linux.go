package mirror

import "encoding/binary"

const bannerHeight = 32

const (
	bannerBackground uint32 = 0x00212830
	bannerHeld       uint32 = 0x00164e46
	bannerForeground uint32 = 0x00ffffff
)

// bannerPixels draws the mirror status in its native Wayland window. The
// glyphs use a compact alphabet so no font server or toolkit is needed.
func bannerPixels(label string, width int, held bool) []byte {
	background := bannerBackground
	if held {
		background = bannerHeld
	}
	buf := make([]byte, 4*width*bannerHeight)
	for i := 0; i < len(buf); i += 4 {
		binary.LittleEndian.PutUint32(buf[i:], background)
	}
	scale := 2
	if width < 16+len(label)*12 {
		scale = 1
	}
	for i, ch := range label {
		x := 8 + i*6*scale
		for row, bits := range bannerGlyphs[ch] {
			for col := range 5 {
				if bits&(16>>col) == 0 {
					continue
				}
				for dy := range scale {
					for dx := range scale {
						px := x + col*scale + dx
						if px < width {
							py := (bannerHeight-7*scale)/2 + row*scale + dy
							binary.LittleEndian.PutUint32(buf[4*(py*width+px):], bannerForeground)
						}
					}
				}
			}
		}
	}
	return buf
}

var bannerGlyphs = map[rune][7]byte{
	'A': {14, 17, 17, 31, 17, 17, 17},
	'B': {30, 17, 17, 30, 17, 17, 30},
	'C': {14, 17, 16, 16, 16, 17, 14},
	'D': {30, 17, 17, 17, 17, 17, 30},
	'E': {31, 16, 16, 30, 16, 16, 31},
	'F': {31, 16, 16, 30, 16, 16, 16},
	'G': {14, 17, 16, 23, 17, 17, 15},
	'I': {14, 4, 4, 4, 4, 4, 14},
	'L': {16, 16, 16, 16, 16, 16, 31},
	'N': {17, 25, 25, 21, 19, 19, 17},
	'O': {14, 17, 17, 17, 17, 17, 14},
	'P': {30, 17, 17, 30, 16, 16, 16},
	'R': {30, 17, 17, 30, 20, 18, 17},
	'S': {15, 16, 16, 14, 1, 1, 30},
	'T': {31, 4, 4, 4, 4, 4, 4},
	'U': {17, 17, 17, 17, 17, 17, 14},
	'V': {17, 17, 17, 17, 17, 10, 4},
	'W': {17, 17, 17, 21, 21, 27, 17},
	'Y': {17, 17, 10, 4, 4, 4, 4},
	'8': {14, 17, 17, 14, 17, 17, 14},
}
