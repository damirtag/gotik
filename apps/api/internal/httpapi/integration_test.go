package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

func TestSessionDelivery(t *testing.T) {
	clip, err := os.ReadFile("../../testdata/delivery.mp4")
	if err != nil {
		t.Fatal(err)
	}
	const cdn = "https://v16.tiktok.com/"
	track := []byte("ID3fixture audio data")
	origin := sessionOrigin(t, cdn, clip, track)
	defer origin.Close()
	// Each production component clones the default transport at construction. Route TLS
	// for these two fixture hosts to the local origin without changing production DNS.
	original := http.DefaultTransport
	tr := original.(*http.Transport).Clone()
	roots := origin.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	tr.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "www.tiktok.com:443" && addr != "v16.tiktok.com:443" {
			return nil, fmt.Errorf("unexpected fixture host %s", addr)
		}
		d := tls.Dialer{
			Config: &tls.Config{RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS12},
		}
		return d.DialContext(ctx, network, origin.Listener.Addr().String())
	}
	cfg := config.Config{
		Concurrency: 3,
		Timeout:     4 * time.Second,
		BodyLimit:   1 << 20,
		RPS:         10,
		Burst:       12,
	}
	for _, tc := range []struct{ name, key string }{{"unkeyed", ""}, {"keyed", testKey}} {
		t.Run(tc.name, func(t *testing.T) {
			cfg.APIKey = tc.key
			http.DefaultTransport = tr
			router := New(cfg, tiktok.NewClient(cfg), delivery.New(cfg))
			http.DefaultTransport = original
			api := httptest.NewServer(router)
			defer api.Close()
			var post response
			raw := getStreamBytes(t, api, "/api/v1/post?url="+url.QueryEscape(postURL), tc.key)
			if err := json.Unmarshal(raw, &post); err != nil || post.Data == nil || post.Data.Media == nil ||
				post.Data.Media.Video.Mode != "stream" || strings.Contains(string(raw), cdn+"video") {
				t.Fatalf("unexpected post: %s", raw)
			}
			gotVideo := getStreamBytes(t, api, post.Data.Media.Video.URL, tc.key)
			checkDirectAudio(t, post.Data, cdn+"audio")
			if !bytes.Equal(gotVideo, clip) {
				t.Fatal("incomplete video")
			}
			if os.Getenv("SDK_INTEGRATION") == "1" {
				digest := sha256.Sum256(clip)
				verifySDK(t, api.URL, postURL, hex.EncodeToString(digest[:]), tc.key, false)
			}
		})
	}
}

func verifySDK(t *testing.T, origin, post, hash, apiKey string, decode bool) {
	t.Helper()
	cmd := exec.CommandContext(
		t.Context(),
		"node",
		"../../../../packages/sdk/test/verify-download.mjs",
		origin,
		post,
		hash,
	)
	cmd.Env = append(os.Environ(), "API_KEY="+apiKey, fmt.Sprintf("VERIFY_DECODE=%t", decode))
	out, err := cmd.CombinedOutput()
	t.Logf("%s", out)
	if err != nil {
		t.Fatal(err)
	}
}

// Run explicitly, for the two posts authorized for this project. Upstream denials
// remain authoritative. The decoder is a development dependency only.
func TestApprovedWebDelivery(t *testing.T) {
	if os.Getenv("GOTIK_APPROVED_LIVE") != "1" {
		t.Skip("opt-in approved web integration")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.APIKey = testKey
	api := httptest.NewServer(New(cfg, tiktok.NewClient(cfg), delivery.New(cfg)))
	defer api.Close()
	for _, post := range []string{
		"https://www.tiktok.com/@nimxsh._/video/7695877827912076565",
		"https://www.tiktok.com/@gamepla.ys/video/7711522598219189535",
	} {
		t.Run(
			post[strings.LastIndexByte(post, '/')+1:],
			func(t *testing.T) { verifySDK(t, api.URL, post, "", testKey, true) },
		)
	}
}

func sessionOrigin(t *testing.T, cdn string, clip, track []byte) *httptest.Server {
	t.Helper()

	page := `<script id="SIGI_STATE">{"ItemModule":{"123":{"id":"123",
"video":{"playAddr":"` + cdn + `video"},"music":{"playUrl":"` + cdn + `audio","duration":1}}}}</script>`

	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("upstream received API key")
		}
		if r.Host == "www.tiktok.com" {
			http.SetCookie(
				w,
				&http.Cookie{Name: "session", Value: "fixture", Domain: "tiktok.com", Path: "/", Secure: true},
			)
			_, _ = io.WriteString(w, page)
			return
		}
		if c, err := r.Cookie("session"); err != nil || c.Value != "fixture" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/video":
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, r, "sample.mp4", time.Time{}, bytes.NewReader(clip))
		case "/audio":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(track)
		default:
			http.NotFound(w, r)
		}
	}))
}

func getStreamBytes(t *testing.T, api *httptest.Server, path, apiKey string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", api.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	res, err := api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("status %d, err %v", res.StatusCode, err)
	}
	return body
}

func checkDirectAudio(t *testing.T, post *tiktok.Post, want string) {
	t.Helper()
	audio := post.Media.Audio
	if audio == nil || audio.Mode != "direct" || audio.URL != want || audio.StreamURL != "" || post.Music.URL != want {
		t.Fatal("expected original direct TikTok audio URL")
	}
}
