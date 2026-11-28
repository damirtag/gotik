package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

type benchmarkPage []byte

func (page benchmarkPage) PostSource(_ context.Context, target tiktok.Target) (*tiktok.Post, http.CookieJar, error) {
	post, err := tiktok.Parse(page, target.ID)
	return post, nil, err
}

// BenchmarkPostHTTP measures the HTTP handler, including authentication, parsing and JSON serialization.
func BenchmarkPostHTTP(b *testing.B) {
	page, err := os.ReadFile("../../testdata/photo.html")
	if err != nil {
		b.Fatal(err)
	}
	server := handler(config.Config{Burst: 1000000, RPS: 1000000, Timeout: 10 * time.Second}, benchmarkPage(page))
	path := "/api/v1/post?url=https://www.tiktok.com/@u/photo/7711862324969164065"
	req, err := http.NewRequestWithContext(b.Context(), http.MethodGet, path, nil)
	if err != nil {
		b.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testKey)
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		r := req.Clone(b.Context())
		for pb.Next() {
			w := httptest.NewRecorder()
			server.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				b.Errorf("unexpected status %d", w.Code)
				return
			}
		}
	})
}
