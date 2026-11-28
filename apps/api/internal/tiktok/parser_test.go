package tiktok

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
)

func fixture(tb testing.TB, name string) []byte {
	tb.Helper()
	b, err := os.ReadFile("../../testdata/" + name + ".html")
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

func TestCapturedPosts(t *testing.T) {
	p, err := Parse(fixture(t, "video"), "7711511120451783950")
	if err != nil || p.Type != "video" || p.Video.URL == "" || len(p.Video.Variants) != 4 ||
		p.Video.Variants[0].Width != 1080 ||
		p.Stats.Favorites == nil ||
		p.Author.Username != "camelot_cooks" ||
		p.Music.URL == "" {
		t.Fatal(p, err)
	}
	p, err = Parse(fixture(t, "photo"), "7711862324969164065")
	if err != nil || p.Type != "photo" || p.Video != nil || len(p.Images) != 1 || p.Images[0].Width != 2158 ||
		p.Images[0].URL != "https://cdn.example/photo/3" {
		t.Fatal(p, err)
	}
}

func TestWebFormatsRanksUsableRenditionsAndPreservesSignedURLs(t *testing.T) {
	const hd = "https://v16.tiktokcdn.com/%2fA?sig=a%2Bb&sig=+"
	const mirror = "https://v19.tiktokcdn.com/%2FA?sig=a+b"
	video := &Video{
		URL: "https://v16.tiktokcdn.com/default", DownloadURL: "https://v16.tiktokcdn.com/download",
		Variants: []Variant{
			{URL: "https://v16.tiktokcdn.com/h264", Width: 720, Height: 960, Codec: "h264", Bitrate: 900},
			{
				URL:          "https://www.tiktok.com/aweme/v1/play",
				Alternatives: []string{hd, mirror},
				Width:        1080,
				Height:       1440,
				Codec:        "h265_hvc1",
			},
			{URL: "https://v16.tiktokcdn.com/unsupported", Width: 2160, Height: 2880, Codec: "bytevc2"},
			{URL: "https://v16.tiktokcdn.com/media-video-hvc1/", Width: 2160, Height: 2880, Codec: "h265"},
			{
				URL:          "https://v16.tiktokcdn.com/hevc",
				Alternatives: []string{hd},
				Width:        720,
				Height:       960,
				Codec:        "h265_hvc1",
				Bitrate:      600,
			},
		},
	}
	var got []string
	for _, f := range video.WebFormats() {
		got = append(got, f.URL)
		got = append(got, f.Alternatives...)
	}
	want := []string{
		hd, mirror, "https://v16.tiktokcdn.com/hevc", "https://v16.tiktokcdn.com/h264",
		"https://v16.tiktokcdn.com/default", "https://v16.tiktokcdn.com/download",
	}
	if !slices.Equal(got, want) || video.Variants[0].Codec != "h264" || video.Variants[1].URL == hd {
		t.Fatal("candidate order or cached source URLs changed")
	}
}

func sigi(item string) []byte {
	return []byte("<script id='SIGI_STATE'>{\"ItemModule\":{\"123\":" + item + "}}</script>")
}

func TestLegacyCarouselOrder(t *testing.T) {
	page := sigi(`{"id":123,"author":"creator","imagePost":{"images":[
        {"imageURL":{"urlList":["https://cdn.example/b"]}},
        {"imageURL":{"urlList":["https://cdn.example/a"]}}
    ]}}`)
	p, err := Parse(page, "123")
	if err != nil || len(p.Images) != 2 || !strings.HasSuffix(p.Images[0].URL, "/b") ||
		!strings.HasSuffix(p.Images[1].URL, "/a") ||
		p.Music != nil ||
		p.Author.Username != "creator" {
		t.Fatal(p, err)
	}
}

func TestParseFailures(t *testing.T) {
	for _, tc := range []struct {
		page []byte
		err  error
	}{
		{[]byte("challenge"), ExtractionFailed},
		{sigi("{"), ExtractionFailed},
		{sigi(`{"id":"124"}`), ExtractionFailed},
		{sigi(`{"id":"123","privateItem":true}`), Private},
		{[]byte(`<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">
{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":10204}}}
</script>`), NotFound},
	} {
		if _, err := Parse(tc.page, "123"); !errors.Is(err, tc.err) {
			t.Errorf("got %v want %v", err, tc.err)
		}
	}
}

func BenchmarkParse(b *testing.B) {
	for _, tc := range []struct{ name, id string }{
		{"video", "7711511120451783950"},
		{"photo", "7711862324969164065"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			page := fixture(b, tc.name)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Parse(page, tc.id); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestLiveExamples(t *testing.T) {
	if os.Getenv("TIKTOK_LIVE") != "1" {
		t.Skip("set TIKTOK_LIVE=1 to fetch public example posts")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(cfg)
	for _, tc := range []struct{ path, kind string }{
		{"@camelot_cooks/video/7711511120451783950", "video"},
		{"@alwaycr/photo/7711862324969164065", "photo"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			target, err := Normalize("https://www.tiktok.com/" + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), cfg.Timeout)
			defer cancel()
			p, err := client.Fetch(ctx, target)
			if err != nil {
				t.Fatal(err)
			}
			if p.ID != target.ID || p.Type != tc.kind ||
				!p.MediaDeadline(time.Now().Add(time.Minute)).After(time.Now()) {
				t.Fatal("unexpected ID, type or URL expiration")
			}
		})
	}
}

func TestSignedAddressChoices(t *testing.T) {
	const original = "https://cdn.example/%2fA+z?k=a%2Bb&k=&token=t+u%3D&amp;end=1"
	page := sigi(`{"id":123,"video":{
   "playAddr":[{"src":"https:\/\/cdn.example\/%2fA+z?k=a%2Bb\u0026k=\u0026token=t+u%3D\u0026amp;end=1"}],
   "PlayAddrStruct":{"UrlList":["https://x.example/other","https://x.example/other","https://x.example/Other"]},
   "downloadAddr":"https://cdn.example/dl","download":{"url":"https://cdn.example/dl2"},
   "bitrateInfo":{"PlayAddr":{"UrlList":["https://cdn.example/r1","https://cdn.example/r2"]}}
 },"music":{"playUrl":["https://cdn.example/m1","https://cdn.example/m2"]}}`)
	p, err := Parse(page, "123")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://x.example/other", "https://x.example/Other"}
	if p.Video.URL != original || !slices.Equal(p.Video.Alternatives, want) {
		t.Fatal("playback URL changed or list lost order")
	}
	if !slices.Equal(p.Video.DownloadAlternatives, []string{"https://cdn.example/dl2"}) ||
		!slices.Equal(p.Video.Variants[0].Alternatives, []string{"https://cdn.example/r2"}) ||
		!slices.Equal(p.Music.Alternatives, []string{"https://cdn.example/m2"}) {
		t.Fatal("missing media alternatives")
	}
}

func TestSubtitleMetadataProducesNoVideoCandidates(t *testing.T) {
	page := []byte(`<script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">
{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"itemInfo":{"itemStruct":{"id":"123","video":{
	"subtitleInfos":[{"Url":"https://v16-webapp.tiktok.com/video/tos/captions?mime_type=video_mp4"}],
	"claInfo":{"captionInfos":[{"url":"https://www.tiktok.com/aweme/v1/play/?type=caption"}]}
}}}}}}</script>`)
	post, err := Parse(page, "123")
	if err != nil {
		t.Fatal(err)
	}
	if post.Video == nil || len(post.Video.WebFormats()) != 0 {
		t.Fatal("subtitle metadata produced a video candidate")
	}
}

func TestAlternativeExpiry(t *testing.T) {
	limit := time.Unix(1000, 0)
	for _, p := range []Post{
		{Video: &Video{Alternatives: []string{"https://cdn.example/v?expire=990&expire=700"}}},
		{Video: &Video{DownloadAlternatives: []string{"https://cdn.example/d?expires=700"}}},
		{Video: &Video{Variants: []Variant{{Alternatives: []string{"https://cdn.example/v?expire=700"}}}}},
		{Music: &Music{Alternatives: []string{"https://cdn.example/m?expire=700"}}},
		{Images: []Image{{Alternatives: []string{"https://cdn.example/i?x-expires=700"}}}},
		{Artwork: map[string][]string{"video.cover": {"https://cdn.example/c?x-expires=700"}}},
	} {
		if p.MediaDeadline(limit).Unix() != 700 {
			t.Fatal("missed alternative expiry")
		}
	}
	p := Post{Video: &Video{URL: "https://cdn.example/1234/path-token/v?expire=opaque&tk=1"}}
	if !p.MediaDeadline(limit).Equal(limit) {
		t.Fatal("inferred opaque expiry")
	}
}
