// Package gotik extracts public TikTok posts and opens video streams in process.
package gotik

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
	"github.com/damirtag/gotik/apps/api/internal/delivery"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

// Extractor shares bounded upstream connections and can be used concurrently.
type Extractor struct {
	posts   *tiktok.Client
	streams *delivery.Handler
}

// New constructs an extractor without reading server configuration.
func New() *Extractor {
	cfg := config.Config{Timeout: 10 * time.Second, Concurrency: 20, Redirects: 5, BodyLimit: 10 << 20}
	return &Extractor{posts: tiktok.NewClient(cfg), streams: delivery.New(cfg)}
}

// Post contains descriptive metadata and the original direct music link when available.
type Post struct {
	ID, Type, Description, AudioURL string
	Author                          *Author
	Stats                           *Stats
	CreatedAt                       *int64
}

// Author describes the public creator profile.
type Author = tiktok.Author

// Stats reports the counters supplied by TikTok.
type Stats = tiktok.Stats

func (x *Extractor) lookup(ctx context.Context, raw string) (*tiktok.Post, http.CookieJar, error) {
	t, err := tiktok.Normalize(raw)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return x.posts.PostSource(ctx, t)
}

// GetPost retrieves fresh metadata. AudioURL is empty if no permitted link is available.
func (x *Extractor) GetPost(ctx context.Context, raw string) (*Post, error) {
	p, _, err := x.lookup(ctx, raw)
	if err != nil {
		return nil, err
	}
	result := &Post{
		ID: p.ID, Type: p.Type, Description: p.Description, Author: p.Author,
		Stats: p.Stats, CreatedAt: p.CreatedAt,
	}
	if p.Music != nil {
		result.AudioURL = delivery.AudioReference(p.Music, p.DownloadAllowed == nil || *p.DownloadAllowed).URL
	}
	return result, nil
}

// OpenVideo opens a fresh upstream video. Close the reader and check the final
// read error: container and length validation continue until EOF.
func (x *Extractor) OpenVideo(ctx context.Context, raw string) (io.ReadCloser, error) {
	p, jar, err := x.lookup(ctx, raw)
	if err != nil {
		return nil, err
	}
	return x.streams.OpenVideo(ctx, p, jar)
}
