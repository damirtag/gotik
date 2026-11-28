package tiktok

import (
	"net/url"
	"slices"
	"strconv"
	"time"
)

// Post represents a video or photo post with normalized metadata.
type Post struct {
	DownloadAllowed *bool                  `json:"-"`
	Media           *Capabilities          `json:"media,omitempty"`
	Artwork         map[string][]string    `json:"artwork,omitempty"`
	ID              string                 `json:"id"`
	Type            string                 `json:"type"`
	EmbedURL        string                 `json:"embed_url,omitempty"`
	MediaAccess     map[string]MediaAccess `json:"media_access,omitempty"`
	Description     string                 `json:"description,omitempty"`
	CreatedAt       *int64                 `json:"created_at,omitempty"`
	Author          *Author                `json:"author,omitempty"`
	Video           *Video                 `json:"video,omitempty"`
	Images          []Image                `json:"images,omitempty"`
	Music           *Music                 `json:"music,omitempty"`
	Stats           *Stats                 `json:"stats,omitempty"`
}

// MediaAccess describes a signal in a published URL, independently of playback success.
type MediaAccess struct {
	AccessHint string `json:"access_hint"`
}

// SetPlaybackInfo derives player metadata from a normalized post for legacy tooling.
func (p *Post) SetPlaybackInfo() {
	p.EmbedURL = "https://www.tiktok.com/player/v1/" + p.ID
	p.MediaAccess = nil
	p.eachMediaURL(func(raw string) {
		if _, marked := p.MediaAccess[raw]; marked {
			return
		}
		u, err := url.Parse(raw)
		if err != nil || !slices.Contains(u.Query()["tk"], "tt_chain_token") {
			return
		}
		if p.MediaAccess == nil {
			p.MediaAccess = make(map[string]MediaAccess)
		}
		p.MediaAccess[raw] = MediaAccess{AccessHint: "likely_session_bound"}
	})
}

// Author identifies the creator of a post.
type Author struct {
	ID       string `json:"id,omitempty"`
	Username string `json:"username,omitempty"`
	Nickname string `json:"nickname,omitempty"`
	Avatar   string `json:"avatar,omitempty"`
}

// Video contains the published playback and download addresses.
type Video struct {
	DownloadAlternatives []string  `json:"download_alternatives,omitempty"`
	Alternatives         []string  `json:"alternatives,omitempty"`
	URL                  string    `json:"url"`
	DownloadURL          string    `json:"download_url,omitempty"`
	Duration             *int64    `json:"duration,omitempty"`
	Width                int       `json:"width,omitempty"`
	Height               int       `json:"height,omitempty"`
	Cover                string    `json:"cover,omitempty"`
	Variants             []Variant `json:"variants,omitempty"`
}

// Variant describes one encoding and its playback URL.
type Variant struct {
	Alternatives []string `json:"alternatives,omitempty"`
	URL          string   `json:"url"`
	Bitrate      int      `json:"bitrate,omitempty"`
	Width        int      `json:"width,omitempty"`
	Height       int      `json:"height,omitempty"`
	Codec        string   `json:"codec,omitempty"`
	Quality      string   `json:"quality,omitempty"`
}

// Image describes one slide in the original carousel order.
type Image struct {
	Alternatives []string `json:"alternatives,omitempty"`
	URL          string   `json:"url"`
	Width        int      `json:"width,omitempty"`
	Height       int      `json:"height,omitempty"`
}

// Music describes the audio track associated with a post.
type Music struct {
	Alternatives []string `json:"alternatives,omitempty"`
	ID           string   `json:"id,omitempty"`
	Title        string   `json:"title,omitempty"`
	Author       string   `json:"author,omitempty"`
	URL          string   `json:"url,omitempty"`
	Duration     *int64   `json:"duration,omitempty"`
}

// Stats holds engagement counts supplied by TikTok.
type Stats struct {
	Views     *int64 `json:"views,omitempty"`
	Likes     *int64 `json:"likes,omitempty"`
	Comments  *int64 `json:"comments,omitempty"`
	Shares    *int64 `json:"shares,omitempty"`
	Favorites *int64 `json:"favorites,omitempty"`
}

// MediaDeadline caps the local TTL at the earliest advertised URL expiry.
func (p *Post) MediaDeadline(deadline time.Time) time.Time {
	p.eachMediaURL(func(raw string) { deadline = MediaURLDeadline(raw, deadline) })
	return deadline
}

func (p *Post) eachMediaURL(check func(string)) {
	checkAll := func(urls []string) {
		for _, u := range urls {
			check(u)
		}
	}
	for _, urls := range p.Artwork {
		checkAll(urls)
	}
	if p.Author != nil {
		check(p.Author.Avatar)
	}
	if p.Music != nil {
		check(p.Music.URL)
		checkAll(p.Music.Alternatives)
	}
	if v := p.Video; v != nil {
		check(v.URL)
		check(v.DownloadURL)
		checkAll(v.Alternatives)
		checkAll(v.DownloadAlternatives)
		check(v.Cover)
		for _, variant := range v.Variants {
			check(variant.URL)
			checkAll(variant.Alternatives)
		}
	}
	for _, image := range p.Images {
		check(image.URL)
		checkAll(image.Alternatives)
	}
}

// MediaURLDeadline caps a deadline at the URL's advertised expiry, if present.
func MediaURLDeadline(raw string, limit time.Time) time.Time {
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery == "" {
		return limit
	}
	query := u.Query()
	for _, key := range []string{"expire", "x-expires", "expires"} {
		for _, value := range query[key] {
			seconds, err := strconv.ParseInt(value, 10, 64)
			if err == nil && seconds <= limit.Unix() {
				limit = time.Unix(seconds, 0)
			}
		}
	}
	return limit
}
