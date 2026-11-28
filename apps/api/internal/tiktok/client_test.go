package tiktok

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
)

func TestNormalize(t *testing.T) {
	for _, raw := range []string{
		"https://www.tiktok.com/@a/video/9876543210987654321?x=1",
		"http://TIKTOK.COM/@a/photo/9876543210987654321/#fragment",
	} {
		v, err := Normalize(raw)
		if err != nil || v.ID != "9876543210987654321" || v.URL != "https://www.tiktok.com/@a/video/"+v.ID {
			t.Fatal(v, err)
		}
	}
	for _, host := range []string{"vm", "vt"} {
		v, err := Normalize("https://" + host + ".tiktok.com/Ab12?tracking=1")
		if err != nil || v.ID != "" || v.URL != "https://"+host+".tiktok.com/Ab12/" {
			t.Fatal(v, err)
		}
	}
	for _, raw := range []string{
		"",
		"file:///a",
		"http://127.0.0.1/test",
		"https://www.tiktok.com.invalid/@a/video/1",
		"https://u@www.tiktok.com/@a/video/1",
		"https://www.tiktok.com:443/@a/video/1",
		"https://www.tiktok.com/@a/video/%2f1",
		"https://www.tiktok.com/@a/video/xyz",
		"https://vm.tiktok.com/a/b",
		"https://www.tiktok.com/@a",
	} {
		if _, err := Normalize(raw); err == nil {
			t.Error(raw)
		}
	}
}

func TestPublicIP(t *testing.T) {
	for _, raw := range []string{
		"0.0.0.0",
		"127.0.0.1",
		"10.1.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"::ffff:192.168.1.1",
		"::1",
		"fd00::1",
		"fe80::1",
		"64:ff9b::a00:1",
		"224.0.0.1",
		"255.255.255.255",
		"::",
		"2002:7f00:1::",
	} {
		if publicIP(netip.MustParseAddr(raw)) {
			t.Error(raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "2606:4700:4700::1111"} {
		if !publicIP(netip.MustParseAddr(raw)) {
			t.Error(raw)
		}
	}
	if _, err := dialPublic(t.Context(), "tcp", "127.0.0.1:443"); !errors.Is(err, UnsupportedURL) {
		t.Fatal(err)
	}
}

type localTransport struct {
	server    *url.URL
	transport http.RoundTripper
}

func (tr localTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	local := req.Clone(req.Context())
	local.URL.Scheme = tr.server.Scheme
	local.URL.Host = tr.server.Host
	return tr.transport.RoundTrip(local)
}

func testClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	sv := httptest.NewServer(handler)
	t.Cleanup(sv.Close)
	u, err := url.Parse(sv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(config.Config{Concurrency: 1, BodyLimit: 8192, Redirects: 2, Timeout: time.Second})
	c.http.Transport = localTransport{u, sv.Client().Transport}
	return c
}

func TestVideoSourceUsesAnIsolatedCookieJar(t *testing.T) {
	target, _ := Normalize("https://www.tiktok.com/@a/video/7711511120451783950")
	page := fixture(t, "video")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			t.Error("a fresh page lookup received a previous session")
		}
		http.SetCookie(
			w,
			&http.Cookie{Name: "session", Value: "local-test", Domain: "tiktok.com", Secure: true, Path: "/"},
		)
		_, _ = w.Write(page)
	})
	for range 2 {
		video, jar, err := c.PostSource(t.Context(), target)
		if err != nil || video.Video == nil || video.Video.URL == "" {
			t.Fatal("video source lookup failed", err)
		}
		sameDomain, _ := url.Parse("https://video.tiktok.com/media")
		otherDomain, _ := url.Parse("https://video.tiktokcdn.com/media")
		if len(jar.Cookies(sameDomain)) != 1 || len(jar.Cookies(otherDomain)) != 0 {
			t.Fatal("page cookies escaped their origin scope or were dropped")
		}
	}
}

func TestResolveAndRedirectValidation(t *testing.T) {
	target, _ := Normalize("https://vm.tiktok.com/abc/")
	for _, tc := range []struct {
		location string
		ok       bool
	}{
		{"https://www.tiktok.com/@a/photo/123?track=1", true},
		{"http://127.0.0.1/a", false},
		{"https://tiktok.com.invalid/a", false},
		{"https://vt.tiktok.com/loop/", false},
	} {
		var requests atomic.Int32
		c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.Header().Set("Location", tc.location)
			w.WriteHeader(302)
		})
		got, err := c.Resolve(t.Context(), target)
		if tc.ok {
			if err != nil || got.ID != "123" || requests.Load() != 1 {
				t.Fatal(got, err)
			}
		} else if err == nil || requests.Load() > 3 {
			t.Fatal(tc, requests.Load())
		}
	}
}

func TestClientResponseHandling(t *testing.T) {
	target, _ := Normalize("https://www.tiktok.com/@a/video/7711511120451783950")
	page := fixture(t, "video")
	for _, tc := range []struct {
		status int
		want   error
		calls  int32
	}{
		{429, UpstreamLimited, 1},
		{403, ExtractionFailed, 1},
		{404, NotFound, 1},
		{503, nil, 2},
	} {
		var requests atomic.Int32
		c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
			if requests.Add(1) == 1 {
				w.WriteHeader(tc.status)
				return
			}
			_, _ = w.Write(page)
		})
		_, err := c.Fetch(t.Context(), target)
		if !errors.Is(err, tc.want) || requests.Load() != tc.calls {
			t.Fatal(tc, err, requests.Load())
		}
		if tc.status == 429 {
			_, err = c.Fetch(t.Context(), target)
			if !errors.Is(err, UpstreamLimited) || requests.Load() != 1 {
				t.Fatal("cooldown", err)
			}
		}
	}
	c := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte(strings.Repeat("z", 512)))
	})
	c.limit = 32
	if _, err := c.Fetch(t.Context(), target); !errors.Is(err, ExtractionFailed) {
		t.Fatal(err)
	}
}

func TestClientTimeout(t *testing.T) {
	c := testClient(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	target, _ := Normalize("https://www.tiktok.com/@a/video/123")
	if _, err := c.Fetch(ctx, target); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestMediaDeadline(t *testing.T) {
	p := Post{
		Images: []Image{{URL: "https://cdn.example/a?x-expires=900"}, {URL: "https://cdn.example/b?expire=800"}},
		Music:  &Music{URL: "https://cdn.example/c?expire=invalid"},
	}
	if got := p.MediaDeadline(time.Unix(1000, 0)).Unix(); got != 800 {
		t.Fatal(got)
	}
}

func TestPlaybackInfoPerCandidate(t *testing.T) {
	const marked = "https://cdn.example/a?x=%2f&tk=no&tk=tt%5Fchain_token"
	for _, raw := range []string{
		"https://cdn.example/a?tk=other",
		"https://cdn.example/a?tk=tt_chain_token_other",
		"https://cdn.example/a#tk=tt_chain_token",
		"https://cdn.example/a?next=tk%3Dtt_chain_token",
	} {
		post := Post{ID: "123", Type: "photo", Images: []Image{{URL: raw, Alternatives: []string{marked}}}}
		post.SetPlaybackInfo()
		if post.EmbedURL != "https://www.tiktok.com/player/v1/123" || len(post.MediaAccess) != 1 ||
			post.MediaAccess[marked].AccessHint != "likely_session_bound" {
			t.Fatal("incorrect per-address metadata", raw)
		}
		post.Images[0].Alternatives = nil
		post.SetPlaybackInfo()
		if post.MediaAccess != nil {
			t.Fatal("unexpected hint on unmarked photo")
		}
	}
}
