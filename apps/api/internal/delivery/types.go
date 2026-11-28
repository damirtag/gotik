package delivery

import (
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/damirtag/gotik/apps/api/internal/media"
)

func mediaType(kind string, h http.Header) (string, string, bool) {
	if kind == "video" {
		return "video/mp4", "mp4", media.MP4Headers(h)
	}
	if e := h.Get("Content-Encoding"); e != "" && !strings.EqualFold(e, "identity") {
		return "", "", false
	}
	t, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	if !strings.HasPrefix(t, kind+"/") {
		return "", "", false
	}
	switch t {
	case "image/jpeg":
		return t, "jpg", true
	case "image/png", "image/gif", "image/webp", "image/avif", "image/heic":
		return t, strings.Split(t, "/")[1], true

	}
	return "", "", false
}

func validPrefix(t string, p []byte) bool {
	if len(p) < 16 {
		return false
	}
	switch t {
	case "video/mp4":
		return string(p[4:8]) == "ftyp"
	case "image/avif":
		return string(p[4:8]) == "ftyp" && slices.Contains([]string{"avif", "avis", "mif1"}, string(p[8:12]))
	case "image/heic":
		return string(p[4:8]) == "ftyp" && slices.Contains([]string{"heic", "mif1"}, string(p[8:12]))
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return http.DetectContentType(p) == t

	}
	return false
}
