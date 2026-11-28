package gotik_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	gotik "github.com/damirtag/gotik/apps/api"
)

func TestEmbedded(t *testing.T) {
	clip, err := os.ReadFile("testdata/delivery.mp4")
	if err != nil {
		t.Fatal(err)
	}
	const video = "https://v16.tiktok.com/v"
	const post = "https://www.tiktok.com/@test/video/123"
	const audio = "https://v16.tiktok.com/music?sig=x%2By"
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "www.tiktok.com" {
			http.SetCookie(w, &http.Cookie{Name: "test", Value: "yes", Domain: "tiktok.com", Secure: true, Path: "/"})
			_, _ = io.WriteString(w, `<script id="SIGI_STATE">{"ItemModule":{"123":{"id":"123",
"video":{"playAddr":"`+video+`"},"music":{"playUrl":"`+audio+`"}}}}</script>`)
			return
		}
		if r.Host != "v16.tiktok.com" || r.URL.Path != "/v" {
			http.NotFound(w, r)
			return
		}
		if c, err := r.Cookie("test"); err != nil || c.Value != "yes" {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(clip)
	}))
	defer origin.Close()
	original := http.DefaultTransport
	tr := original.(*http.Transport).Clone()
	roots := origin.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	tr.DialTLSContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		d := tls.Dialer{Config: &tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12}}
		return d.DialContext(ctx, network, origin.Listener.Addr().String())
	}
	http.DefaultTransport = tr
	x := gotik.New()
	http.DefaultTransport = original
	p, err := x.GetPost(t.Context(), post)
	if err != nil || p.ID != "123" || p.AudioURL != audio {
		t.Fatalf("metadata: %v, %v", p, err)
	}
	r, err := x.OpenVideo(t.Context(), post)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	b, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(b, clip) {
		t.Fatalf("video: %d bytes, %v", len(b), err)
	}
}
