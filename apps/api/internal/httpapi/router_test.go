package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

type stub struct{ err error }

const (
	testKey = "0123456789abcdef0123456789abcdef"
	postURL = "https://www.tiktok.com/@fixture/video/123"
)

func (s stub) PostSource(context.Context, tiktok.Target) (*tiktok.Post, http.CookieJar, error) {
	return &tiktok.Post{ID: "123", Type: "video", Video: &tiktok.Video{}}, nil, s.err
}

func handler(cfg config.Config, s source) http.Handler {
	cfg.APIKey = testKey
	cfg.Concurrency = 1
	return New(cfg, s, delivery.New(cfg))
}

func request(method, path string) *http.Request {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Authorization", "Bearer "+testKey)
	return r
}

func TestPostHTTP(t *testing.T) {
	cfg := config.Config{Burst: 20, RPS: 10}
	for _, tc := range []struct {
		err  error
		http int
		code string
	}{
		{nil, 200, ""},
		{tiktok.InvalidURL, 400, "INVALID_URL"},
		{tiktok.UnsupportedURL, 400, "UNSUPPORTED_URL"},
		{tiktok.NotFound, 404, "POST_NOT_FOUND"},
		{tiktok.Private, 403, "POST_PRIVATE"},
		{tiktok.MediaUnavailable, 502, "MEDIA_UNAVAILABLE"},
		{tiktok.ExtractionFailed, 502, "EXTRACTION_FAILED"},
		{tiktok.UpstreamLimited, 429, "UPSTREAM_RATE_LIMITED"},
		{context.DeadlineExceeded, 504, "UPSTREAM_TIMEOUT"},
		{errors.New("internal details"), 500, "INTERNAL_ERROR"},
	} {
		w := httptest.NewRecorder()
		handler(cfg, stub{tc.err}).ServeHTTP(w, request("GET", "/api/v1/post?url="+postURL))
		var r response
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != tc.http {
			t.Fatal(w.Code, w.Body.String())
		}
		if tc.err == nil {
			if !r.Success || r.Meta.Cached || r.Data.ID != "123" {
				t.Fatal(r)
			}
		} else if r.Success || r.Data != nil || r.Error.Code != tc.code || r.Error.Message == "internal details" {
			t.Fatal(r)
		}
	}
}

func TestRoutingAndRateLimit(t *testing.T) {
	h := handler(config.Config{RPS: 0.01, Burst: 1}, stub{})
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/health", 200},
		{"DELETE", "/api/v1/post", 405},
		{"GET", "/other", 404},
		{"GET", "/api/v1/post", 400},
		{"GET", "/api/v1/post?url=a", 429},
		{"GET", "/health", 200},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request(tc.method, tc.path))
		if w.Code != tc.want || !json.Valid(w.Body.Bytes()) {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}

func TestPostRejectsFormatSwitch(t *testing.T) {
	h := handler(config.Config{RPS: 10, Burst: 10}, stub{})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, request("GET", "/api/v1/post?url=x&format=best"))
	var got response
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 400 || got.Error == nil ||
		got.Error.Code != string(tiktok.InvalidURL) {
		t.Fatalf("format switch returned HTTP %d", w.Code)
	}
}
