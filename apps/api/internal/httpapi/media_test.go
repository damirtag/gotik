package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

type capturedPage struct {
	page  []byte
	calls int
}

func (c *capturedPage) PostSource(_ context.Context, t tiktok.Target) (*tiktok.Post, http.CookieJar, error) {
	c.calls++
	p, e := tiktok.Parse(c.page, t.ID)
	return p, nil, e
}

func TestFreshPhotoMetadataAndPermission(t *testing.T) {
	page, err := os.ReadFile("../../testdata/photo.html")
	if err != nil {
		t.Fatal(err)
	}
	source := &capturedPage{page: page}
	h := handler(config.Config{Burst: 5, RPS: 10}, source)
	for range 2 {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request("GET", "/api/v1/post?url=https://www.tiktok.com/@u/photo/7711862324969164065"))
		var r response
		if json.Unmarshal(w.Body.Bytes(), &r) != nil || w.Code != 200 || !r.Success || r.Meta.Cached ||
			r.Data.Music == nil ||
			len(r.Data.Images) != 1 ||
			r.Data.Images[0].Width != 2158 ||
			r.Data.Media.Images[0].Reason != "no_source" ||
			r.Data.Images[0].URL != "" {
			t.Fatal(w.Body.String())
		}
	}
	if source.calls != 2 {
		t.Fatal("post data was reused")
	}
}

func TestOptionalAuthorization(t *testing.T) {
	for _, tc := range []struct {
		name, key, header string
		unauthorized      bool
	}{
		{name: "disabled"},
		{name: "disabled with header", header: "Bearer invalid"},
		{name: "missing", key: testKey, unauthorized: true},
		{name: "invalid", key: testKey, header: "Bearer invalid", unauthorized: true},
		{name: "wrong scheme", key: testKey, header: "Basic " + testKey, unauthorized: true},
		{name: "valid", key: testKey, header: "Bearer " + testKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{APIKey: tc.key, Burst: 5, RPS: 10, Concurrency: 1}
			h := New(cfg, stub{}, delivery.New(cfg))
			for _, route := range []struct {
				method, path string
				want         int
			}{
				{http.MethodGet, "/health", http.StatusOK},
				{http.MethodHead, "/health", http.StatusOK},
				{http.MethodGet, "/api/v1/post?url=" + postURL, http.StatusOK},
				{http.MethodGet, "/api/v1/stream/token", http.StatusGone},
				{http.MethodHead, "/api/v1/stream/token", http.StatusGone},
			} {
				want := route.want
				if tc.unauthorized && route.path != "/health" {
					want = http.StatusUnauthorized
				}
				r := httptest.NewRequest(route.method, route.path, nil)
				if tc.header != "" {
					r.Header.Set("Authorization", tc.header)
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != want {
					t.Fatalf("%s %s: got HTTP %d, want %d", route.method, route.path, w.Code, want)
				}
				if want != http.StatusUnauthorized {
					continue
				}
				if w.Header().Get("WWW-Authenticate") != "Bearer" {
					t.Fatal("missing bearer challenge")
				}
				if route.method == http.MethodGet {
					var got response
					if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Success || got.Error == nil ||
						got.Error.Code != "UNAUTHORIZED" || got.Error.Message != "A valid API key is required." {
						t.Fatalf("unexpected unauthorized response: %s", w.Body.Bytes())
					}
				}
			}
		})
	}
}

func TestLimitsAndValidationWithoutAPIKey(t *testing.T) {
	cfg := config.Config{RPS: 0.01, Burst: 1, Concurrency: 1}
	h := New(cfg, stub{}, delivery.New(cfg))
	for _, want := range []int{http.StatusBadRequest, http.StatusTooManyRequests} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/post", nil))
		if w.Code != want {
			t.Fatalf("got HTTP %d, want %d", w.Code, want)
		}
	}
}

func TestCreatorPermissionWinsAndMissingSlideKeepsIndex(t *testing.T) {
	for _, tc := range []struct {
		controls string
		first    string
	}{
		{`"videoControl":{"allowDownload":true}`, "stream"},
		{`"videoControl":{"allowDownload":true},"itemControl":{"canDownload":false}`, "unavailable"},
		{`"author":{"downloadSetting":1}`, "unavailable"},
		{`"desc":"unknown"`, "stream"},
	} {
		page := []byte(
			`<script id="SIGI_STATE">{"ItemModule":{"123":{"id":"123",` + tc.controls + `,"imagePost":{"images":[
{"imageURL":"https://v16.tiktokcdn.com/a"},
{"imageWidth":100},
{"imageURL":"https://v16.tiktokcdn.com/b"}]}}}}</script>`,
		)
		h := handler(
			config.Config{Burst: 1, RPS: 1},
			&capturedPage{page: page},
		)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request("GET", "/api/v1/post?url="+postURL))
		var r response
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != 200 || r.Data == nil {
			t.Fatalf("metadata: %s", w.Body.String())
		}
		p := r.Data
		if len(p.Images) != 3 || p.Images[1].Width != 100 || p.Media.Images[1].Mode != "unavailable" ||
			p.Media.Images[0].Mode != tc.first ||
			p.Media.Images[2].Mode != tc.first {
			t.Fatalf("wrong capabilities: %+v", p.Media)
		}
	}
}
