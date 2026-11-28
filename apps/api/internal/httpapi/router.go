// Package httpapi exposes post extraction and health checks over HTTP.
package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/problem"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"

	"golang.org/x/time/rate"
)

type source interface {
	PostSource(context.Context, tiktok.Target) (*tiktok.Post, http.CookieJar, error)
}
type meta struct {
	Cached  bool  `json:"cached"`
	Latency int64 `json:"latency_ms"`
}
type response struct {
	Success bool           `json:"success"`
	Data    *tiktok.Post   `json:"data,omitempty"`
	Meta    *meta          `json:"meta,omitempty"`
	Error   *problem.Error `json:"error,omitempty"`
}

func send(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("write response", "error", err)
	}
}

func fail(w http.ResponseWriter, status int, code, message string) {
	problem.Write(w, status, code, message)
}

var failures = map[tiktok.Error]struct {
	status int
	msg    string
}{
	tiktok.InvalidURL:       {400, "Supply a valid TikTok URL."},
	tiktok.UnsupportedURL:   {400, "This TikTok URL format is unsupported."},
	tiktok.NotFound:         {404, "The requested TikTok post is unavailable."},
	tiktok.Private:          {403, "The requested TikTok post is private."},
	tiktok.ExtractionFailed: {502, "Could not extract public TikTok post data."},
	tiktok.MediaUnavailable: {502, "The post has no usable public media."},
	tiktok.UpstreamLimited:  {429, "TikTok is limiting requests. Try again later."},
	tiktok.Timeout:          {504, "TikTok did not respond in time."},
}

// New builds the API routes with a shared request rate limiter.
func New(cfg config.Config, posts source, streams *delivery.Handler) http.Handler {
	mux := http.NewServeMux()
	limiter := rate.NewLimiter(rate.Limit(cfg.RPS), cfg.Burst)
	mux.HandleFunc(
		"GET /health",
		func(w http.ResponseWriter, _ *http.Request) { send(w, 200, map[string]string{"status": "ok"}) },
	)
	mux.HandleFunc("GET /api/v1/post", func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if !limiter.Allow() {
			w.Header().Set("Retry-After", strconv.FormatInt(int64(math.Ceil(1/cfg.RPS)), 10))
			fail(w, 429, "RATE_LIMITED", "API request limit reached.")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		values := query["url"]
		if err != nil || len(query) != 1 || len(values) != 1 {
			fail(w, 400, string(tiktok.InvalidURL), "Supply one TikTok URL.")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), cfg.Timeout)
		defer cancel()
		target, err := tiktok.Normalize(values[0])
		if err != nil {
			writePostError(w, err)
			return
		}
		post, jar, err := posts.PostSource(ctx, target)
		if err != nil {
			if r.Context().Err() == nil {
				writePostError(w, err)
			}
			return
		}
		streams.Describe(ctx, post, jar)
		send(w, 200, response{Success: true, Data: post, Meta: &meta{false, time.Since(start).Milliseconds()}})
	})
	mux.Handle("GET /api/v1/stream/{token}", streams)
	for _, path := range []string{"/health", "/api/v1/post", "/api/v1/stream/{token}"} {
		mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Allow", "GET, HEAD")
			fail(w, 405, "METHOD_NOT_ALLOWED", "Use GET for this endpoint.")
		})
	}
	mux.HandleFunc(
		"/",
		func(w http.ResponseWriter, _ *http.Request) { fail(w, 404, "ROUTE_NOT_FOUND", "Endpoint not found.") },
	)
	if cfg.APIKey == "" {
		return mux
	}
	expected := sha256.Sum256([]byte(cfg.APIKey))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			scheme, key, ok := strings.Cut(r.Header.Get("Authorization"), " ")
			got := sha256.Sum256([]byte(key))
			if !ok || !strings.EqualFold(scheme, "Bearer") ||
				subtle.ConstantTimeCompare(got[:], expected[:]) != 1 {
				w.Header().Set("WWW-Authenticate", "Bearer")
				fail(w, http.StatusUnauthorized, "UNAUTHORIZED", "A valid API key is required.")
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func writePostError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		err = tiktok.Timeout
	}
	var code tiktok.Error
	if errors.As(err, &code) {
		if spec, ok := failures[code]; ok {
			fail(w, spec.status, string(code), spec.msg)
			return
		}
	}
	slog.Error("post request failed", "error", err)
	fail(w, 500, "INTERNAL_ERROR", "Internal server error.")
}
