// Package delivery serves short-lived references to upstream media.
package delivery

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

const (
	streamPath = "/api/v1/stream/"
	linkTTL    = 90 * time.Second
	maxGrants  = 4096
	// StreamTimeout bounds the complete upstream transfer.
	StreamTimeout = 2 * time.Minute
)

type streamGrant struct {
	url, kind, filename string
	jar                 http.CookieJar
	expires             time.Time
}

// Handler issues expiring grants and serves authorized media.
type Handler struct {
	mu        sync.Mutex
	links     map[string]streamGrant
	client    http.Client
	slots     chan struct{}
	redirects int
	verify    func(context.Context, string, *tiktok.Video) (tiktok.Variant, error)
}

// New constructs the bounded registry and its upstream clients.
func New(cfg config.Config) *Handler {
	tr := tiktok.NewPublicTransport(cfg.Concurrency)
	tr.DisableCompression = true
	tr.ResponseHeaderTimeout = cfg.Timeout
	return &Handler{
		links:     make(map[string]streamGrant),
		client:    http.Client{Transport: tr, Timeout: StreamTimeout},
		slots:     make(chan struct{}, cfg.Concurrency),
		redirects: cfg.Redirects,
		verify:    tiktok.NewVideoVerifier(cfg).Select,
	}
}

// Prune releases expired records and their upstream sessions.
func (h *Handler) Prune(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneLocked(now)
}

func (h *Handler) pruneLocked(now time.Time) {
	for k, a := range h.links {
		if !a.expires.After(now) {
			delete(h.links, k)
		}
	}
}

func unavailable(reason string) tiktok.StreamReference {
	return tiktok.StreamReference{Mode: "unavailable", Reason: reason}
}

func (h *Handler) grant(kind, filename string, urls []string, jar http.CookieJar, allowed bool) tiktok.StreamReference {
	if !allowed {
		return unavailable("download_permission")
	}
	now := time.Now()
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil || !tiktok.AllowedMediaURL(u) {
			continue
		}
		expires := tiktok.MediaURLDeadline(raw, now.Add(linkTTL))
		if !now.Before(expires) {
			continue
		}
		token := rand.Text()
		h.mu.Lock()
		if len(h.links) >= maxGrants {
			h.pruneLocked(now)
		}
		if len(h.links) >= maxGrants {
			h.mu.Unlock()
			return unavailable("capacity")
		}
		h.links[token] = streamGrant{raw, kind, filename, jar, expires}
		h.mu.Unlock()
		return tiktok.StreamReference{
			Mode:      "stream",
			URL:       streamPath + token,
			ExpiresAt: expires.UTC().Format(time.RFC3339Nano),
		}
	}
	return unavailable("no_source")
}

// Describe replaces upstream media candidates with deliverable public fields.
// Every call owns a freshly parsed post and its domain-scoped jar.
func (h *Handler) Describe(ctx context.Context, p *tiktok.Post, jar http.CookieJar) {
	allowed := p.DownloadAllowed == nil || *p.DownloadAllowed
	caps := &tiktok.Capabilities{}
	p.Media = caps
	p.Artwork, p.MediaAccess, p.EmbedURL = nil, nil, ""
	if p.Video != nil {
		ref, selected := h.videoReference(ctx, p.ID, p.Video, jar, allowed)
		publishVideo(p.Video, ref, selected)
		caps.Video = &ref
	}
	for i := range p.Images {
		img := &p.Images[i]
		ref := h.grant(
			"image",
			p.ID+"-"+strconv.Itoa(i+1),
			append([]string{img.URL}, img.Alternatives...),
			jar,
			allowed,
		)
		img.URL, img.Alternatives = ref.URL, nil
		caps.Images = append(caps.Images, ref)
	}
	if m := p.Music; m != nil {
		ref := AudioReference(m, allowed)
		m.URL, m.Alternatives = ref.URL, nil
		caps.Audio = &ref
	}
}

func (h *Handler) videoReference(
	ctx context.Context, id string, v *tiktok.Video, jar http.CookieJar, allowed bool,
) (tiktok.StreamReference, tiktok.Variant) {
	if !allowed {
		return unavailable("download_permission"), tiktok.Variant{}
	}
	// Optional anonymous validation cannot consume the whole metadata deadline.
	probe, cancel := context.WithTimeout(ctx, time.Second)
	chosen, err := h.verify(probe, id, v)
	cancel()
	if err == tiktok.UpstreamLimited {
		return unavailable("rate_limited"), tiktok.Variant{}
	}
	if err == nil && chosen.URL != "" {
		fallback := h.grant("video", id, []string{chosen.URL}, jar, true)
		expires := tiktok.MediaURLDeadline(chosen.URL, time.Now().Add(linkTTL))
		return tiktok.StreamReference{
			Mode: "direct", URL: chosen.URL, StreamURL: fallback.URL,
			ExpiresAt: expires.UTC().Format(time.RFC3339Nano),
		}, chosen
	}
	return h.grant("video", id, videoSources(v), jar, true), tiktok.Variant{}
}

func publishVideo(v *tiktok.Video, ref tiktok.StreamReference, chosen tiktok.Variant) {
	download := chosen.URL != "" &&
		(v.DownloadURL == chosen.URL || slices.Contains(v.DownloadAlternatives, chosen.URL))
	var variants []tiktok.Variant
	for _, f := range v.Variants {
		if chosen.URL != "" && (f.URL == chosen.URL || slices.Contains(f.Alternatives, chosen.URL)) {
			variants = []tiktok.Variant{chosen}
			break
		}
	}
	if chosen.Width > 0 && chosen.Height > 0 {
		v.Width, v.Height = chosen.Width, chosen.Height
	}
	v.URL, v.DownloadURL = ref.URL, ""
	if download {
		v.DownloadURL = chosen.URL
	}
	v.Variants, v.Alternatives, v.DownloadAlternatives = variants, nil, nil
}

// AudioReference selects an original, unexpired TikTok music link.
func AudioReference(m *tiktok.Music, allowed bool) tiktok.StreamReference {
	if !allowed {
		return unavailable("download_permission")
	}
	now := time.Now()
	for _, raw := range append([]string{m.URL}, m.Alternatives...) {
		u, err := url.Parse(raw)
		if err != nil || !tiktok.AllowedMediaURL(u) {
			continue
		}
		expiry := tiktok.MediaURLDeadline(raw, now.Add(linkTTL))
		if expiry.After(now) {
			return tiktok.StreamReference{Mode: "direct", URL: raw, ExpiresAt: expiry.UTC().Format(time.RFC3339Nano)}
		}
	}
	return unavailable("no_source")
}

func videoSources(v *tiktok.Video) []string {
	urls := slices.Concat([]string{v.URL}, v.Alternatives)
	for _, f := range v.WebFormats() {
		urls = append(urls, f.URL)
		urls = append(urls, f.Alternatives...)
	}
	return urls
}
