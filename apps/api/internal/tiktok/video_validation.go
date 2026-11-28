package tiktok

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/media"
)

// VideoCandidateLimit bounds the number of eligible addresses tried per lookup.
const VideoCandidateLimit = 12

const videoProbeBytes = 64 << 10

// VideoVerifier checks published video URLs using an anonymous client.
type VideoVerifier struct {
	http  *http.Client
	slots chan struct{}
}

// NewVideoVerifier configures bounded requests to public TikTok media hosts.
func NewVideoVerifier(cfg config.Config) *VideoVerifier {
	transport := NewPublicTransport(cfg.Concurrency)
	transport.DisableCompression = true
	transport.MaxConnsPerHost = cfg.Concurrency
	return &VideoVerifier{
		http: &http.Client{
			Transport: transport,
			Timeout:   cfg.Timeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > cfg.Redirects || !allowedVideoURL(req.URL) {
					return http.ErrUseLastResponse
				}
				req.Header.Del("Referer")
				return nil
			},
		},
		slots: make(chan struct{}, cfg.Concurrency),
	}
}

// AllowedMediaURL recognizes HTTPS media destinations for the web provider.
// The transport independently enforces the public IP restriction when dialing.
func AllowedMediaURL(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Host != u.Hostname() && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range []string{
		"tiktok.com", "tiktokcdn.com", "tiktokcdn-us.com", "tiktokcdn-eu.com", "tiktokv.com", "tiktokv.us",
	} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func allowedVideoURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return host != "www.tiktok.com" && host != "tiktok.com" && AllowedMediaURL(u)
}

// Select chooses the highest-ranked usable direct video. A compatible H.264
// rendition takes precedence over newer codecs at this public boundary.
func (c *VideoVerifier) Select(ctx context.Context, _ string, video *Video) (Variant, error) {
	select {
	case c.slots <- struct{}{}:
	case <-ctx.Done():
		return Variant{}, ctx.Err()
	}
	defer func() { <-c.slots }()
	formats := preferredFormats(video)
	var attempts int
	for _, format := range formats {
		for _, raw := range slices.Concat([]string{format.URL}, format.Alternatives) {
			if err := ctx.Err(); err != nil {
				return Variant{}, err
			}
			u, err := url.Parse(raw)
			if err != nil || !allowedVideoURL(u) || expiredVideoURL(raw) {
				continue
			}
			if attempts == VideoCandidateLimit {
				return Variant{}, MediaUnavailable
			}
			attempts++
			verified, err := c.probe(ctx, raw)
			if err != nil {
				return Variant{}, err
			}
			if verified && !expiredVideoURL(raw) {
				format.URL, format.Alternatives = raw, nil
				return format, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return Variant{}, err
	}
	return Variant{}, MediaUnavailable
}

func expiredVideoURL(raw string) bool {
	now := time.Now()
	return !MediaURLDeadline(raw, now.Add(time.Minute)).After(now)
}

func (c *VideoVerifier) probe(ctx context.Context, raw string) (bool, error) {
	sample, size, err := c.readRange(ctx, raw, 0)
	if err != nil || len(sample) == 0 {
		return false, err
	}
	ready, offset := media.MP4Sample(sample, size)
	if ready || offset == 0 {
		return ready, nil
	}
	movie, sameSize, err := c.readRange(ctx, raw, offset)
	return sameSize == size && media.MP4Movie(movie, size-offset), err
}

func (c *VideoVerifier) readRange(ctx context.Context, raw string, start int64) ([]byte, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, nil
	}
	if start != 0 {
		end := min(start, math.MaxInt64-videoProbeBytes+1) + (videoProbeBytes - 1)
		req.Header.Set("Range", "bytes="+strconv.FormatInt(start, 10)+"-"+strconv.FormatInt(end, 10))
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, ctx.Err()
	}
	defer func() { _ = res.Body.Close() }()
	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		finalURL := res.Request.URL
		query := finalURL.Query()
		object := sha256.Sum256([]byte(path.Base(finalURL.Path)))
		appID, _ := strconv.ParseUint(query.Get("a"), 10, 32)
		slog.DebugContext(ctx, "TikTok CDN response",
			"host", finalURL.Hostname(), "object_hash", hex.EncodeToString(object[:6]),
			"app_id", appID, "chain_token", query.Get("tk") == "tt_chain_token",
			"range_start", start, "status", res.StatusCode)
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, 0, UpstreamLimited
	}
	if !validProbeHeaders(res, start) {
		return nil, 0, nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, videoProbeBytes+1))
	if err != nil {
		return nil, 0, ctx.Err()
	}
	if res.StatusCode == http.StatusPartialContent {
		if size := probedRangeSize(res.Header.Get("Content-Range"), start, int64(len(data))); size > 0 {
			return data, size, nil
		}
		return nil, 0, nil
	}
	if len(data) <= videoProbeBytes {
		if res.ContentLength >= 0 && res.ContentLength != int64(len(data)) {
			return nil, 0, nil
		}
		return data, int64(len(data)), nil
	}
	if res.ContentLength >= int64(len(data)) {
		return data[:videoProbeBytes], res.ContentLength, nil
	}
	return nil, 0, nil
}

func probedRangeSize(value string, start, bytesRead int64) int64 {
	rangeValue, ok := strings.CutPrefix(value, "bytes ")
	span, total, hasTotal := strings.Cut(rangeValue, "/")
	left, right, hasEnd := strings.Cut(span, "-")
	first, firstErr := strconv.ParseInt(left, 10, 64)
	last, lastErr := strconv.ParseInt(right, 10, 64)
	size, sizeErr := strconv.ParseInt(total, 10, 64)
	if !ok || !hasTotal || !hasEnd || firstErr != nil || lastErr != nil || sizeErr != nil || first != start ||
		last < first || last >= size || last-first+1 != bytesRead || bytesRead > videoProbeBytes {
		return 0
	}
	return size
}

func preferredFormats(video *Video) []Variant {
	formats := video.WebFormats()
	slices.SortStableFunc(formats, func(a, b Variant) int {
		if codecPreference(a.Codec) == 1 && codecPreference(b.Codec) != 1 {
			return -1
		}
		if codecPreference(b.Codec) == 1 && codecPreference(a.Codec) != 1 {
			return 1
		}
		return 0
	})
	return formats
}

func validProbeHeaders(res *http.Response, start int64) bool {
	if !media.MP4Headers(res.Header) {
		return false
	}
	if start == 0 {
		return res.StatusCode == http.StatusOK && res.Header.Get("Content-Range") == ""
	}
	return res.StatusCode == http.StatusPartialContent
}
