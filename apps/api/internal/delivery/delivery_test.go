package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
)

const (
	testPost   = "https://www.tiktok.com/@test/video/123"
	testSource = "https://v16.tiktokcdn.com/media?key=private-query"
	testBearer = "private-bearer"
	testAPIKey = "public-client-token-for-test-only"
)

func testConfig() config.Config {
	return config.Config{Concurrency: 1, Redirects: 2, Timeout: time.Second, BodyLimit: 8192}
}

func newFixture(t *testing.T, fn http.HandlerFunc) (*Handler, *httptest.Server) {
	t.Helper()
	origin := httptest.NewTLSServer(fn)
	t.Cleanup(origin.Close)
	h := New(testConfig())
	transport := h.client.Transport.(*http.Transport)
	transport.TLSClientConfig = origin.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "v16.tiktokcdn.com:443" {
			t.Errorf("unexpected upstream destination %q", addr)
			return nil, fmt.Errorf("unexpected upstream destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, origin.Listener.Addr().String())
	}
	mux := http.NewServeMux()
	mux.Handle("GET "+streamPath+"{token}", h)
	mux.HandleFunc("POST /video", func(w http.ResponseWriter, _ *http.Request) {
		jar, _ := cookiejar.New(nil)
		u, _ := url.Parse(testSource)
		jar.SetCookies(u, []*http.Cookie{{Name: "web", Value: "fixture", Path: "/", Secure: true}})
		ref := h.grant("video", "123", []string{testSource}, jar, true)
		w.WriteHeader(201)
		if err := json.NewEncoder(w).Encode(ref); err != nil {
			t.Error(err)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return h, server
}

func issueLink(t *testing.T, server *httptest.Server) string {
	t.Helper()
	res, err := server.Client().Do(authenticatedRequest(t, http.MethodPost, server.URL+"/video"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("issuance status %d", res.StatusCode)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	var link struct {
		URL       string    `json:"url"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &link); err != nil || !strings.HasPrefix(link.URL, streamPath) ||
		strings.Contains(
			string(body),
			"private-",
		) || time.Until(link.ExpiresAt) <= 0 || time.Until(link.ExpiresAt) > linkTTL {
		t.Fatal("invalid public link response")
	}
	return link.URL
}

func fixtureMP4(t *testing.T) []byte {
	t.Helper()
	video, err := os.ReadFile("../../testdata/delivery.mp4")
	if err != nil {
		t.Fatal(err)
	}
	return video
}

func authenticatedRequest(t *testing.T, method, link string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, link, nil)
	if err != nil {
		t.Fatal("could not prepare media request")
	}
	req.Header.Set("Authorization", "Bearer "+testAPIKey)
	return req
}

func getMedia(t *testing.T, client *http.Client, method, link, byteRange string) (*http.Response, []byte) {
	t.Helper()
	req := authenticatedRequest(t, method, link)
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	req.Header.Set("Cookie", "client=private-browser-cookie")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal("could not fetch media link")
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, body
}

func TestCompleteVideoAndRanges(t *testing.T) {
	video := fixtureMP4(t)
	_, server := newFixture(t, sessionVideoOrigin(t, video))
	link := server.URL + issueLink(t, server)
	client := &http.Client{Timeout: 5 * time.Second}
	res, got := getMedia(t, client, http.MethodGet, link, "")
	if res.StatusCode != 200 || res.ContentLength != int64(len(video)) || !bytes.Equal(video, got) ||
		res.Header.Get("Set-Cookie") != "" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("full transfer HTTP %d, %d bytes", res.StatusCode, len(got))
	}
	checkRanges(t, client, link, video)
	t.Run("decode the downloaded file", func(t *testing.T) {
		ffmpeg, err := exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip("FFmpeg is required for the decode check")
		}
		file := filepath.Join(t.TempDir(), "downloaded.mp4")
		if err := os.WriteFile(file, got, 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), ffmpeg, "-nostdin", "-v", "error", "-xerror", "-i", file,
			"-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-").CombinedOutput(); err != nil {
			t.Fatalf("full video and audio decode: %v\n%s", err, out)
		}
	})
}

func TestUpstreamFailures(t *testing.T) {
	for _, tc := range []struct {
		name, header, value, body string
		upstream, downstream      int
	}{
		{"denied", "Set-Cookie", "private-cookie", "private-response", 403, 403},
		{"rate limited", "Retry-After", "30", "private-response", 429, 429},
		{"missing", "", "", "private-response", 404, 404},
		{"HTML challenge", "Content-Type", "text/html", "<html>private-response</html>", 200, 502},
		{"mislabeled HTML", "Content-Type", "video/mp4", "<html>private-response</html>", 200, 502},
		{"cross-origin redirect", "Location", "https://other.example.com/", "private-response", 302, 502},
		{"redirect to loopback", "Location", "https://127.0.0.1/", "private-response", 302, 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, server := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
				if tc.header != "" {
					w.Header().Set(tc.header, tc.value)
				}
				w.WriteHeader(tc.upstream)
				_, _ = io.WriteString(w, tc.body)
			})
			res, got := getMedia(t, server.Client(), http.MethodGet, server.URL+issueLink(t, server), "")
			if res.StatusCode != tc.downstream || bytes.Contains(got, []byte("private-")) ||
				res.Header.Get("Set-Cookie") != "" || res.Header.Get("Location") != "" {
				t.Fatalf("unexpected response from media endpoint, HTTP %d", res.StatusCode)
			}
			if tc.upstream == 429 && res.Header.Get("Retry-After") != "30" {
				t.Fatal("upstream retry interval was lost")
			}
		})
	}
}

func TestIncrementalDeliveryAndCancellation(t *testing.T) {
	video := fixtureMP4(t)
	disconnected := make(chan struct{})
	h, server := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(video[:8192])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(disconnected)
	})
	link := server.URL + issueLink(t, server)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := authenticatedRequest(t, http.MethodGet, link).WithContext(ctx)
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal("no response while the upstream was still sending")
	}
	defer func() { _ = res.Body.Close() }()
	first := make([]byte, 4096)
	if _, err := io.ReadFull(res.Body, first); err != nil || !bytes.Equal(first, video[:len(first)]) {
		t.Fatal("initial bytes did not arrive incrementally")
	}
	busy, _ := getMedia(t, server.Client(), http.MethodGet, link, "")
	if busy.StatusCode != 503 {
		t.Fatalf("second stream HTTP %d while the slot was occupied", busy.StatusCode)
	}
	cancel()
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("downstream cancellation did not reach the origin")
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(h.slots) != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if len(h.slots) != 0 {
		t.Fatal("cancellation did not release the stream slot")
	}
}

func TestExpiredLinkAndBlockedPrivateAddress(t *testing.T) {
	h := New(testConfig())
	h.links["expired"] = streamGrant{url: testSource, expires: time.Now().Add(-time.Second)}
	r := httptest.NewRequest("GET", streamPath+"expired", nil)
	r.SetPathValue("token", "expired")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 410 {
		t.Fatal(w.Code)
	}
	if h.grant("video", "123", []string{"https://127.0.0.1/clip.mp4"}, nil, true).Mode != "unavailable" {
		t.Fatal("accepted loopback")
	}
}

func TestTruncatedTransferFailsTheClientRead(t *testing.T) {
	video := fixtureMP4(t)
	_, server := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", fmt.Sprint(len(video)))
		_, _ = w.Write(video[:8192])
	})
	req := authenticatedRequest(t, http.MethodGet, server.URL+issueLink(t, server))
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal("no response to truncated transfer")
	}
	defer func() { _ = res.Body.Close() }()
	n, err := io.Copy(io.Discard, res.Body)
	if res.StatusCode != 200 || err == nil || n >= int64(len(video)) {
		t.Fatalf("truncated transfer was not detected: HTTP %d, %d bytes, error %v", res.StatusCode, n, err)
	}
}

func TestStructurallyInvalidVideoFailsTheClientRead(t *testing.T) {
	video := bytes.Replace(fixtureMP4(t), []byte("moov"), []byte("free"), 1)
	_, server := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", fmt.Sprint(len(video)))
		_, _ = w.Write(video)
	})
	req := authenticatedRequest(t, http.MethodGet, server.URL+issueLink(t, server))
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal("no response to structurally invalid transfer")
	}
	defer func() { _ = res.Body.Close() }()
	if n, err := io.Copy(io.Discard, res.Body); err == nil || n >= int64(len(video)) {
		t.Fatalf("client accepted structurally invalid transfer: %d bytes, error %v", n, err)
	}
}

func TestRejectsAnUnrelatedContentRange(t *testing.T) {
	_, server := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 0-9/50")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "0123456789")
	})
	res, _ := getMedia(t, server.Client(), http.MethodGet, server.URL+issueLink(t, server), "bytes=10-19")
	if res.StatusCode != http.StatusBadGateway || res.Header.Get("Content-Range") != "" {
		t.Errorf("unrelated range returned HTTP %d", res.StatusCode)
	}
}

func TestUpstreamTimeoutDuringHeadersAndFirstBytes(t *testing.T) {
	for _, stage := range []string{"headers", "first bytes"} {
		t.Run(stage, func(t *testing.T) {
			h, server := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if stage == "first bytes" {
					w.Header().Set("Content-Type", "video/mp4")
					w.(http.Flusher).Flush()
				}
				<-r.Context().Done()
			})
			h.client.Timeout = 250 * time.Millisecond
			client := &http.Client{Timeout: 5 * time.Second}
			res, _ := getMedia(t, client, http.MethodGet, server.URL+issueLink(t, server), "")
			if res.StatusCode != 504 {
				t.Fatalf("upstream timeout HTTP %d", res.StatusCode)
			}
		})
	}
}

func TestImageDelivery(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 16)...)
	for _, tc := range []struct {
		body   []byte
		status int
	}{
		{png, 200}, {[]byte("<html>not a picture</html>"), 502},
	} {
		h, srv := newFixture(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(tc.body)
		})
		ref := h.grant("image", "123-2", []string{testSource}, nil, true)
		res, got := getMedia(t, srv.Client(), "GET", srv.URL+ref.URL, "")
		const disposition = `attachment; filename="123-2.png"`
		if res.StatusCode != tc.status ||
			tc.status == 200 &&
				(!bytes.Equal(got, png) || res.Header.Get("Content-Disposition") != disposition) {
			t.Fatal(res.StatusCode)
		}
	}
}

func checkRanges(t *testing.T, client *http.Client, link string, video []byte) {
	t.Helper()
	for _, tc := range []struct {
		rangeHeader string
		start, end  int
	}{
		{"bytes=1024-2047", 1024, 2048},
		{"bytes=-256", len(video) - 256, len(video)},
		{"bytes=20000-", 20000, len(video)},
	} {
		res, got := getMedia(t, client, http.MethodGet, link, tc.rangeHeader)
		if res.StatusCode != 206 ||
			res.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", tc.start, tc.end-1, len(video)) ||
			!bytes.Equal(video[tc.start:tc.end], got) {
			t.Errorf("range %s: HTTP %d, %d bytes", tc.rangeHeader, res.StatusCode, len(got))
		}
	}
	res, _ := getMedia(t, client, http.MethodGet, link, "bytes=9999999-")
	if res.StatusCode != 416 || res.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", len(video)) {
		t.Errorf("unsatisfiable range: HTTP %d, %q", res.StatusCode, res.Header.Get("Content-Range"))
	}
	res, _ = getMedia(t, client, http.MethodGet, link, "bytes=0-1,4-5")
	if res.StatusCode != 400 {
		t.Errorf("multiple ranges: HTTP %d", res.StatusCode)
	}
	res, head := getMedia(t, client, http.MethodHead, link, "bytes=0-9")
	if res.StatusCode != 200 || len(head) != 0 || res.ContentLength != int64(len(video)) {
		t.Errorf("HEAD: HTTP %d, %d bytes", res.StatusCode, len(head))
	}
}

func sessionVideoOrigin(t *testing.T, video []byte) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || !strings.Contains(r.Header.Get("Cookie"), "web=fixture") ||
			strings.Contains(r.Header.Get("Cookie"), "client=") ||
			r.Header.Get("Referer") != "https://www.tiktok.com/" {
			t.Error("upstream request had incorrect credential scope")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path == "/media" {
			if r.URL.RawQuery != "key=private-query" {
				t.Error("signed query changed")
			}
			w.Header().Set("Location", "/video.mp4")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Set-Cookie", "session=private-upstream-cookie")
		http.ServeContent(w, r, "video.mp4", time.Unix(1000, 0), bytes.NewReader(video))
	}
}
