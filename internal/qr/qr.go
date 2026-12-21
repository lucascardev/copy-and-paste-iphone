package qr

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// RenderTerminal returns a compact Unicode half-block QR code suitable for terminals.
func RenderTerminal(content string) (string, error) {
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bitmap := q.Bitmap()
	if len(bitmap) == 0 {
		return "", nil
	}

	var b strings.Builder
	rows := len(bitmap)
	cols := len(bitmap[0])

	for y := 0; y < rows; y += 2 {
		for x := 0; x < cols; x++ {
			top := bitmap[y][x]
			bottom := false
			if y+1 < rows {
				bottom = bitmap[y+1][x]
			}
			// Invert for dark terminals: white module = light block, black module = space
			switch {
			case !top && !bottom:
				b.WriteRune('█')
			case !top && bottom:
				b.WriteRune('▀')
			case top && !bottom:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}
