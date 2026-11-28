package delivery

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/media"
	"github.com/damirtag/gotik/apps/api/internal/problem"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

var singleRange = regexp.MustCompile(`^bytes=([0-9]+-[0-9]*|-[0-9]+)$`)

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	token := r.PathValue("token")
	h.mu.Lock()
	item, ok := h.links[token]
	if ok && !time.Now().Before(item.expires) {
		delete(h.links, token)
		ok = false
	}
	h.mu.Unlock()
	if !ok {
		problem.Write(w, 410, "STREAM_EXPIRED", "Refresh the post to obtain a new asset reference.")
		return
	}
	select {
	case h.slots <- struct{}{}:
	default:
		w.Header().Set("Retry-After", "1")
		problem.Write(w, 503, "BUSY", "Media delivery is busy.")
		return
	}
	defer func() { <-h.slots }()
	req, err := http.NewRequestWithContext(r.Context(), r.Method, item.url, nil)
	if err != nil {
		problem.Write(w, http.StatusBadGateway, "INVALID_MEDIA", "The upstream media URL is invalid.")
		return
	}
	if !copyRange(req, r) {
		problem.Write(w, http.StatusBadRequest, "INVALID_RANGE", "Supply a single HTTP byte range.")
		return
	}
	res, err := h.fetch(req, item.jar)
	if err != nil {
		transferError(w, r, err, "Could not connect to the upstream media source.")
		return
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		writeMediaError(w, res)
		return
	}
	writeMedia(w, req, res, item)
}

func transferError(w http.ResponseWriter, r *http.Request, err error, message string) {
	if r.Context().Err() != nil {
		return
	}
	var timeout interface{ Timeout() bool }
	if errors.As(err, &timeout) && timeout.Timeout() {
		problem.Write(
			w,
			http.StatusGatewayTimeout,
			"UPSTREAM_TIMEOUT",
			"The upstream media did not respond in time.",
		)
		return
	}
	problem.Write(w, http.StatusBadGateway, "INVALID_MEDIA", message)
}

func writeMediaError(w http.ResponseWriter, res *http.Response) {
	switch res.StatusCode {
	case 401, 403:
		problem.Write(w, http.StatusForbidden, "MEDIA_DENIED", "The upstream source denied media access.")
	case 451:
		problem.Write(w, res.StatusCode, "MEDIA_UNAVAILABLE", "The upstream source denied media access.")
	case 404, 410:
		problem.Write(w, res.StatusCode, "MEDIA_UNAVAILABLE", "The upstream media is unavailable.")
	case 416:
		if value := res.Header.Get("Content-Range"); strings.HasPrefix(value, "bytes */") {
			if _, err := strconv.ParseUint(strings.TrimPrefix(value, "bytes */"), 10, 63); err == nil {
				w.Header().Set("Content-Range", value)
			}
		}
		problem.Write(w, res.StatusCode, "INVALID_RANGE", "The requested media range is unavailable.")
	case 429:
		if value := res.Header.Get("Retry-After"); value != "" {
			_, numberErr := strconv.ParseUint(value, 10, 63)
			_, dateErr := http.ParseTime(value)
			if numberErr == nil || dateErr == nil {
				w.Header().Set("Retry-After", value)
			}
		}
		problem.Write(w, res.StatusCode, "UPSTREAM_RATE_LIMITED", "The upstream source is limiting media requests.")
	default:
		problem.Write(
			w,
			http.StatusBadGateway,
			"INVALID_MEDIA",
			"The upstream source did not provide usable media.",
		)
	}
}

// Reuse the signature lookahead buffer across transfers without retaining upstream bodies.
var mediaReaders = sync.Pool{New: func() any { return bufio.NewReader(nil) }}

func writeMedia(w http.ResponseWriter, req *http.Request, res *http.Response, item streamGrant) {
	contentType, extension, ok := mediaType(item.kind, res.Header)
	if !ok || unexpectedContentRange(res) {
		problem.Write(w, 502, "INVALID_MEDIA", "Unexpected upstream media headers.")
		return
	}
	length, valid := checkResponseLength(w, req, res)
	if !valid {
		return
	}
	var body io.Reader = res.Body
	if req.Method == http.MethodGet && res.StatusCode == http.StatusOK {
		reader := mediaReaders.Get().(*bufio.Reader)
		reader.Reset(res.Body)
		defer func() { reader.Reset(nil); mediaReaders.Put(reader) }()
		header, err := reader.Peek(16)
		if err != nil || !validPrefix(contentType, header) {
			transferError(w, req, err, "The upstream response has no valid media signature.")
			return
		}
		body = reader
	}
	for _, name := range []string{"Accept-Ranges", "ETag", "Last-Modified"} {
		if value := res.Header.Get(name); value != "" {
			w.Header().Set(name, value)
		}
	}
	if length >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+item.filename+"."+extension+`"`)
	w.WriteHeader(res.StatusCode)
	if req.Method == http.MethodHead {
		return
	}
	track := ""
	if res.StatusCode == http.StatusOK && contentType == "video/mp4" {
		track = "vide"
	}
	if err := copyMedia(w, body, length, track); err != nil {
		panic(http.ErrAbortHandler)
	}
}

// Withhold the final byte until structure and transfer length have been checked.
func copyMedia(w io.Writer, body io.Reader, length int64, track string) error {
	stream := &delayedWriter{writer: w}
	if track != "" {
		if !media.CheckMP4Track(io.TeeReader(body, stream), length, track) {
			return tiktok.MediaUnavailable
		}
	} else {
		n, err := io.Copy(stream, io.LimitReader(body, media.MaxMP4Bytes+1))
		if err != nil || n > media.MaxMP4Bytes || (length >= 0 && n != length) {
			return tiktok.MediaUnavailable
		}
	}
	if stream.pending {
		_, err := w.Write(stream.last[:])
		return err
	}
	return nil
}

type delayedWriter struct {
	writer  io.Writer
	last    [1]byte
	pending bool
}

func (s *delayedWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if s.pending {
		if _, err := s.writer.Write(s.last[:]); err != nil {
			return 0, err
		}
	}
	n, err := s.writer.Write(p[:len(p)-1])
	if err != nil {
		return n, err
	}
	s.last[0], s.pending = p[len(p)-1], true
	return len(p), nil
}

func rangeLength(request, response string) int64 {
	value, prefix := strings.CutPrefix(response, "bytes ")
	span, total, slash := strings.Cut(value, "/")
	start, end, dash := strings.Cut(span, "-")
	first, startErr := strconv.ParseInt(start, 10, 64)
	last, endErr := strconv.ParseInt(end, 10, 64)
	size, sizeErr := strconv.ParseInt(total, 10, 64)
	if !prefix || !slash || !dash || startErr != nil || endErr != nil || sizeErr != nil ||
		first < 0 || last < first || last >= size || size > media.MaxMP4Bytes {
		return 0
	}

	if !matchesRange(request, first, last, size) {
		return 0
	}
	return last - first + 1
}

func matchesRange(request string, first, last, size int64) bool {
	start, end, ok := strings.Cut(strings.TrimPrefix(request, "bytes="), "-")
	if !ok {
		return false
	}
	if start == "" {
		suffix, err := strconv.ParseInt(end, 10, 64)
		return err == nil && suffix > 0 && first == max(0, size-suffix) && last == size-1
	}
	offset, err := strconv.ParseInt(start, 10, 64)
	if err != nil || offset != first {
		return false
	}
	if end == "" {
		return last == size-1
	}
	limit, err := strconv.ParseInt(end, 10, 64)
	return err == nil && last == min(limit, size-1)
}

func copyRange(req, r *http.Request) bool {
	if values := r.Header.Values("Range"); r.Method == http.MethodGet && len(values) > 0 {
		if len(values) != 1 || !singleRange.MatchString(values[0]) {
			return false
		}
		req.Header.Set("Range", values[0])
		if validator := r.Header.Get("If-Range"); validator != "" {
			req.Header.Set("If-Range", validator)
		}
	}
	return true
}

func checkResponseLength(w http.ResponseWriter, req *http.Request, res *http.Response) (int64, bool) {
	length := res.ContentLength
	contentRange := res.Header.Get("Content-Range")
	if res.StatusCode == http.StatusPartialContent {
		span := rangeLength(req.Header.Get("Range"), contentRange)
		if span < 1 || (length >= 0 && length != span) {
			problem.Write(
				w,
				http.StatusBadGateway,
				"INVALID_MEDIA",
				"The upstream response has an invalid media range.",
			)
			return 0, false
		}
		length = span
	}
	if length > media.MaxMP4Bytes {
		problem.Write(w, http.StatusBadGateway, "INVALID_MEDIA", "The upstream media exceeds the size limit.")
		return 0, false
	}
	if res.StatusCode == http.StatusPartialContent {
		w.Header().Set("Content-Range", contentRange)
	}
	return length, true
}

func (h *Handler) fetch(req *http.Request, jar http.CookieJar) (*http.Response, error) {
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", tiktok.UserAgent)
	req.Header.Set("Referer", "https://www.tiktok.com/")
	client := h.client
	client.Jar = jar
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) > h.redirects || !tiktok.AllowedMediaURL(next.URL) {
			return http.ErrUseLastResponse
		}
		// net/http otherwise derives Referer from the previous URL, including its query.
		next.Header.Set("Referer", "https://www.tiktok.com/")
		return nil
	}
	return client.Do(req)
}

func unexpectedContentRange(res *http.Response) bool {
	return res.StatusCode == http.StatusOK && res.Header.Get("Content-Range") != ""
}
