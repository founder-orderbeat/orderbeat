package qr

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestEncode(t *testing.T) {
	for n, size := range map[int]int{10: 21, 17: 21, 18: 25, 230: 53, 231: 57, 2953: 177} {
		m, err := Encode(bytes.Repeat([]byte("a"), n))
		if err != nil || len(m) != size {
			t.Errorf("%d bytes: %d modules, %v; want %d", n, len(m), err, size)
		}
	}
	if _, err := Encode(make([]byte, 2954)); err == nil {
		t.Error("more than a code can hold")
	}
	// QR_OUT=dir writes pictures, to check with a real reader.
	if dir := os.Getenv("QR_OUT"); dir != "" {
		for _, n := range []int{5, 60, 150, 400, 900, 1400, 2500} {
			text := strings.Repeat("eyJhbGciOiJSUzI1NiJ9.x-", 200)[:n]
			m, _ := Encode([]byte(text))
			var b strings.Builder
			const scale, quiet = 6, 4
			w := (len(m) + 2*quiet) * scale
			fmt.Fprintf(&b, "P5 %d %d 255\n", w, w)
			for y := 0; y < w; y++ {
				for x := 0; x < w; x++ {
					i, j := y/scale-quiet, x/scale-quiet
					if i >= 0 && j >= 0 && i < len(m) && j < len(m) && m[i][j] {
						b.WriteByte(0)
					} else {
						b.WriteByte(255)
					}
				}
			}
			_ = os.WriteFile(fmt.Sprintf("%s/qr%d.pgm", dir, n), []byte(b.String()), 0o644)
		}
	}
}
