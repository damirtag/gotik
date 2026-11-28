package delivery

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/media"
	"github.com/damirtag/gotik/apps/api/internal/tiktok"
)

// OpenVideo reads the published web media using the extraction session in process.
func (h *Handler) OpenVideo(ctx context.Context, p *tiktok.Post, jar http.CookieJar) (io.ReadCloser, error) {
	if p.Video == nil || (p.DownloadAllowed != nil && !*p.DownloadAllowed) {
		return nil, tiktok.MediaUnavailable
	}
	for _, raw := range videoSources(p.Video) {
		u, err := url.Parse(raw)
		if err != nil || !tiktok.AllowedMediaURL(u) || expired(raw) {
			continue
		}
		return h.open(ctx, u, jar)
	}
	return nil, tiktok.MediaUnavailable
}

func expired(raw string) bool {
	now := time.Now()
	return !tiktok.MediaURLDeadline(raw, now.Add(linkTTL)).After(now)
}

func (h *Handler) open(ctx context.Context, u *url.URL, jar http.CookieJar) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, StreamTimeout)
	select {
	case h.slots <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return nil, ctx.Err()
	}
	release := func() { cancel(); <-h.slots }
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		release()
		return nil, tiktok.MediaUnavailable
	}
	res, err := h.fetch(req, jar)
	if err != nil {
		cause := ctx.Err()
		release()
		if cause != nil {
			return nil, cause
		}
		return nil, tiktok.MediaUnavailable
	}
	if !fullVideoResponse(res) {
		_ = res.Body.Close()
		release()
		if res.StatusCode == 429 {
			return nil, tiktok.UpstreamLimited
		}
		return nil, tiktok.MediaUnavailable
	}
	r, w := io.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = w.CloseWithError(ctx.Err()) })
	go func() {
		err := copyMedia(w, res.Body, res.ContentLength, "vide")
		stop()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		_ = w.CloseWithError(err)
		_ = res.Body.Close()
		release()
	}()
	return &videoBody{PipeReader: r, cancel: cancel}, nil
}

type videoBody struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (b *videoBody) Close() error { b.cancel(); return b.PipeReader.Close() }

func fullVideoResponse(res *http.Response) bool {
	return res.StatusCode == http.StatusOK && media.MP4Headers(res.Header) &&
		res.Header.Get("Content-Range") == "" && res.ContentLength <= media.MaxMP4Bytes
}
