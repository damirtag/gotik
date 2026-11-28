package tiktok

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
)

type videoProbeTransport func(*http.Request) (*http.Response, error)

func (f videoProbeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestVideoVerifierCapsEligibleCandidates(t *testing.T) {
	const cdn = "https://v16m.tiktokcdn-us.com"
	video := &Video{Alternatives: []string{cdn + "/stale?expire=1", "https://example.com/unrelated"}}
	for i := range 13 {
		video.Alternatives = append(video.Alternatives, fmt.Sprintf("%s/denied/%d", cdn, i))
	}
	probes := 0
	client := NewVideoVerifier(config.Config{Concurrency: 1, Timeout: time.Second})
	client.http.Transport = videoProbeTransport(func(req *http.Request) (*http.Response, error) {
		probes++
		return &http.Response{Request: req, StatusCode: http.StatusForbidden, Body: http.NoBody}, nil
	})
	if _, err := client.Select(t.Context(), "123", video); !errors.Is(err, MediaUnavailable) || probes != 12 {
		t.Fatalf("wanted MEDIA_UNAVAILABLE after 12 eligible candidates, got %v after %d", err, probes)
	}
}

func TestSelectVideoFallsBackToUsableDirectRendition(t *testing.T) {
	clip, err := os.ReadFile("../../testdata/delivery.mp4")
	if err != nil {
		t.Fatal(err)
	}
	const cdnHost = "v16m.tiktokcdn-us.com"
	const prefix = "https://" + cdnHost
	const requestURI = "/%2fready?b=+&b=%2B&sig=%3d"
	upstream := videoOrigin(t, clip, requestURI)
	defer upstream.Close()
	client := NewVideoVerifier(config.Config{Concurrency: 1, Timeout: time.Second, Redirects: 2})
	transport := client.http.Transport.(*http.Transport)
	transport.TLSClientConfig = upstream.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	transport.TLSClientConfig.ServerName = "example.com"
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != cdnHost+":443" {
			t.Errorf("unexpected dial %q", addr)
			return nil, errors.New("blocked destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	video := &Video{URL: "https://cdn.example/video", Variants: []Variant{{
		URL: prefix + ".example.com/skip", Width: 720, Height: 960, Codec: "h264",
		Alternatives: []string{
			prefix + ":444/skip",
			prefix + "/skip?expire=1",
			prefix + "/redirect",
			prefix + "/auth",
			prefix + "/denied",
			prefix + "/partial",
			prefix + "/partial-200",
			prefix + "/audio-only",
			prefix + "/captions?mime_type=video_mp4",
			prefix + requestURI,
		},
	}}}
	format, err := client.Select(t.Context(), "123", video)
	if err != nil || format.URL != prefix+requestURI || format.Width != 720 || len(format.Alternatives) != 0 {
		t.Fatalf("verified rendition missing or incorrect: %v", err)
	}
	video.Variants[0].Alternatives = video.Variants[0].Alternatives[:len(video.Variants[0].Alternatives)-1]
	if _, err := client.Select(t.Context(), "123", video); !errors.Is(err, MediaUnavailable) {
		t.Fatalf("wanted media unavailability, got %v", err)
	}
}

func TestVideoProbeRejectsUnexpectedHostsWithoutADownload(t *testing.T) {
	client := NewVideoVerifier(config.Config{Concurrency: 1, Timeout: time.Second})
	client.http.Transport.(*http.Transport).DialContext = func(_ context.Context, _, address string) (net.Conn, error) {
		t.Errorf("unexpected dial to %q", address)
		return nil, errors.New("blocked destination")
	}
	for _, host := range []string{
		"www.tiktok.com", "tiktokcdn-us.example.com", "v16m.tiktokcdn-us.com.example", "127.0.0.1",
	} {
		raw := "https://" + host + "/video"
		video := &Video{URL: raw, Alternatives: []string{strings.Replace(raw, "https:", "http:", 1)}}
		if _, err := client.Select(t.Context(), "123", video); !errors.Is(err, MediaUnavailable) {
			t.Fatalf("wanted media unavailability, got %v", err)
		}
	}
}

func videoOrigin(t *testing.T, clip []byte, requestURI string) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, header := range []string{"Cookie", "Authorization", "Referer"} {
			if r.Header.Get(header) != "" {
				t.Errorf("anonymous request carried %s", header)
			}
		}
		if r.Header.Get("Range") != "" {
			t.Error("initial verification did not start with a plain GET")
		}
		w.Header().Set("Content-Type", "video/mp4")
		switch r.URL.Path {
		case "/redirect":
			w.Header().Set("Location", "https://other.example.com/ready")
			w.WriteHeader(http.StatusFound)
		case "/denied":
			w.WriteHeader(http.StatusForbidden)
		case "/auth":
			w.WriteHeader(http.StatusUnauthorized)
		case "/partial":
			_, _ = w.Write(clip[:8192])
		case "/partial-200":
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(clip)-1, 2*len(clip)))
			_, _ = w.Write(clip)
		case "/audio-only":
			_, _ = w.Write(bytes.ReplaceAll(clip, []byte("vide"), []byte("soun")))
		case "/captions":
			_, _ = w.Write([]byte("WEBVTT\n\n00:00.000 --> 00:01.000\nCaption\n"))
		case "//ready":
			if r.RequestURI != requestURI {
				t.Error("the signed address changed on the wire")
			}
			_, _ = w.Write(clip)
		default:
			t.Errorf("unexpected request for %q", r.URL.Path)
		}
	}))
}
