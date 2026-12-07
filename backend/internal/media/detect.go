package media

import (
	"bytes"
	"net/http"
)

func httpDetect(body []byte) string {
	// net/http does not recognise WebP; check its RIFF header first.
	if len(body) >= 12 && bytes.Equal(body[0:4], []byte("RIFF")) && bytes.Equal(body[8:12], []byte("WEBP")) {
		return "image/webp"
	}
	return http.DetectContentType(body)
}
