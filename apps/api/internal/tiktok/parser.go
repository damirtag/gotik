package tiktok

import (
	"bytes"
	"encoding/json"
	"strings"

	"golang.org/x/net/html"
)

const universal = "__UNIVERSAL_DATA_FOR_REHYDRATION__"

// Parse extracts the matching post from a public HTML page.
func Parse(page []byte, id string) (*Post, error) {
	tokens := html.NewTokenizer(bytes.NewReader(page))
	var legacy []byte
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if legacy != nil {
				var state struct{ ItemModule map[string]json.RawMessage }
				if json.Unmarshal(legacy, &state) == nil {
					return parseItem(state.ItemModule[id], id)
				}
			}
			return nil, ExtractionFailed
		case html.StartTagToken:
			key := scriptID(tokens)
			if key != universal && key != "SIGI_STATE" && key != "sigi-persisted-data" {
				continue
			}
			if tokens.Next() != html.TextToken {
				continue
			}
			if key != universal {
				legacy = bytes.Clone(tokens.Text())
				continue
			}
			var envelope struct {
				Scope struct {
					Detail *struct {
						StatusCode json.Number
						ItemInfo   struct{ ItemStruct json.RawMessage }
					} `json:"webapp.video-detail"`
				} `json:"__DEFAULT_SCOPE__"`
			}
			if json.Unmarshal(tokens.Text(), &envelope) != nil {
				return nil, ExtractionFailed
			}
			detail := envelope.Scope.Detail
			if detail == nil {
				continue
			}
			switch detail.StatusCode.String() {
			case "", "0":
			case "10204":
				return nil, NotFound
			default:
				return nil, ExtractionFailed
			}
			return parseItem(detail.ItemInfo.ItemStruct, id)
		}
	}
}

type item struct {
	ID              json.Number
	Desc            string
	CreateTime      json.Number
	PrivateItem     bool
	Secret          bool
	DownloadSetting *int
	VideoControl    downloadControl
	ItemControl     downloadControl
	Author          json.RawMessage
	Music           *struct {
		ID                                           json.Number
		Title, AuthorName                            string
		PlayURL, CoverThumb, CoverMedium, CoverLarge addresses
		Duration                                     json.Number
	}
	Stats *struct{ PlayCount, DiggCount, CommentCount, ShareCount, CollectCount json.Number }
	Video *struct {
		PlayAddr, PlayAddrStruct, DownloadAddr, DownloadAddrStruct, Download addresses
		Cover, OriginCover, DynamicCover, ShareCover, ReflowCover, Thumbnail addresses
		ZoomCover                                                            map[string]addresses
		Width, Height                                                        int
		Duration                                                             json.Number
		BitrateInfo                                                          renditions
	}
	ImagePost *struct {
		Images            []upstreamImage
		Cover, ShareCover upstreamImage
	}
}

type downloadControl struct {
	AllowDownload   *bool
	CanDownload     *bool
	PreventDownload bool
}

func (i *item) downloadAllowed() *bool {
	var allowed *bool
	deny := false
	var author struct{ DownloadSetting *int }
	_ = json.Unmarshal(i.Author, &author)
	if (i.DownloadSetting != nil && *i.DownloadSetting != 0) ||
		(author.DownloadSetting != nil && *author.DownloadSetting != 0) {
		return &deny
	}
	for _, c := range []downloadControl{i.VideoControl, i.ItemControl} {
		if c.PreventDownload {
			return &deny
		}
		for _, v := range []*bool{c.AllowDownload, c.CanDownload} {
			if v != nil {
				if !*v {
					return &deny
				}
				allowed = v
			}
		}
	}
	return allowed
}

type upstreamImage struct {
	ImageWidth, ImageHeight int
	ImageURL                addresses
}
type rendition struct {
	Bitrate             int
	CodecType, GearName string
	PlayAddr            struct {
		URLList       addresses
		Width, Height int
	}
}
type renditions []rendition

func (r *renditions) UnmarshalJSON(raw []byte) error {
	if raw[0] == '{' {
		var v rendition
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		*r = []rendition{v}
		return nil
	}
	return json.Unmarshal(raw, (*[]rendition)(r))
}

func number(n json.Number) *int64 {
	v, err := n.Int64()
	if err != nil || v < 0 {
		return nil
	}
	return &v
}

func parseItem(raw json.RawMessage, id string) (*Post, error) {
	var i item
	if json.Unmarshal(raw, &i) != nil || i.ID.String() != id || id == "" {
		return nil, ExtractionFailed
	}
	if i.PrivateItem || i.Secret {
		return nil, Private
	}
	p := &Post{DownloadAllowed: i.downloadAllowed(), ID: id, Description: i.Desc, CreatedAt: number(i.CreateTime)}
	p.Author = parseAuthor(i.Author, p)
	i.addArtwork(p)
	p.Music = i.music()
	if s := i.Stats; s != nil {
		stats := Stats{
			number(s.PlayCount),
			number(s.DiggCount),
			number(s.CommentCount),
			number(s.ShareCount),
			number(s.CollectCount),
		}
		if stats != (Stats{}) {
			p.Stats = &stats
		}
	}
	if i.ImagePost != nil {
		p.Type = "photo"
		p.Images = i.images()
	} else {
		p.Type = "video"
		p.Video = i.video()
	}
	return p, nil
}

func scriptID(tokens *html.Tokenizer) string {
	tag, attrs := tokens.TagName()
	if !bytes.Equal(tag, []byte("script")) {
		return ""
	}
	var key string
	for attrs {
		var k, v []byte
		k, v, attrs = tokens.TagAttr()
		if bytes.Equal(k, []byte("id")) {
			key = string(v)
		}
	}
	return key
}

func parseAuthor(raw json.RawMessage, p *Post) *Author {
	var a struct {
		ID                                      json.Number
		UniqueID, Nickname                      string
		AvatarThumb, AvatarMedium, AvatarLarger addresses
	}
	if json.Unmarshal(raw, &a) == nil {
		avatar, _ := choices(a.AvatarThumb, a.AvatarMedium, a.AvatarLarger)
		p.addArtwork("author.avatarThumb", a.AvatarThumb)
		p.addArtwork("author.avatarMedium", a.AvatarMedium)
		p.addArtwork("author.avatarLarger", a.AvatarLarger)
		value := Author{a.ID.String(), a.UniqueID, a.Nickname, avatar}
		if value != (Author{}) {
			return &value
		}
	} else if len(raw) > 0 && raw[0] == '"' {
		var username string
		if json.Unmarshal(raw, &username) == nil && strings.TrimSpace(username) != "" {
			return &Author{Username: username}
		}
	}
	return nil
}

func (i *item) images() []Image {
	images := make([]Image, 0, len(i.ImagePost.Images))
	for _, img := range i.ImagePost.Images {
		link, alternatives := choices(img.ImageURL)

		images = append(images, Image{
			URL: link, Width: img.ImageWidth, Height: img.ImageHeight, Alternatives: alternatives,
		})
	}

	return images
}

func (i *item) video() *Video {
	v := i.Video
	if v == nil {
		return &Video{}
	}
	video := &Video{Width: v.Width, Height: v.Height, Duration: number(v.Duration)}
	video.URL, video.Alternatives = choices(v.PlayAddr, v.PlayAddrStruct)
	video.DownloadURL, video.DownloadAlternatives = choices(v.DownloadAddr, v.Download, v.DownloadAddrStruct)
	video.Cover, _ = choices(v.Cover)
	for _, b := range v.BitrateInfo {
		link, alternatives := choices(b.PlayAddr.URLList)
		if link == "" {
			continue
		}
		video.Variants = append(
			video.Variants,
			Variant{
				URL: link, Alternatives: alternatives, Bitrate: b.Bitrate, Width: b.PlayAddr.Width,
				Height: b.PlayAddr.Height, Codec: b.CodecType, Quality: b.GearName,
			},
		)
		if video.URL == "" {
			video.URL, video.Alternatives = link, alternatives
		}
	}
	if video.URL == "" {
		video.URL, video.Alternatives = video.DownloadURL, video.DownloadAlternatives
	}
	return video
}

func (p *Post) addArtwork(role string, urls addresses) {
	if len(urls) == 0 {
		return
	}
	if p.Artwork == nil {
		p.Artwork = make(map[string][]string)
	}
	p.Artwork[role] = urls
}

func (i *item) addArtwork(p *Post) {
	if v := i.Video; v != nil {
		p.addArtwork("video.cover", v.Cover)
		p.addArtwork("video.originCover", v.OriginCover)
		p.addArtwork("video.dynamicCover", v.DynamicCover)
		p.addArtwork("video.shareCover", v.ShareCover)
		p.addArtwork("video.reflowCover", v.ReflowCover)
		p.addArtwork("video.thumbnail", v.Thumbnail)
		for size, urls := range v.ZoomCover {
			p.addArtwork("video.zoomCover."+size, urls)
		}
	}
	if m := i.Music; m != nil {
		p.addArtwork("music.coverThumb", m.CoverThumb)
		p.addArtwork("music.coverMedium", m.CoverMedium)
		p.addArtwork("music.coverLarge", m.CoverLarge)
	}
	if img := i.ImagePost; img != nil {
		p.addArtwork("imagePost.cover", img.Cover.ImageURL)
		p.addArtwork("imagePost.shareCover", img.ShareCover.ImageURL)
	}
}

func (i *item) music() *Music {
	if m := i.Music; m != nil {
		music := Music{ID: m.ID.String(), Title: m.Title, Author: m.AuthorName, Duration: number(m.Duration)}
		music.URL, music.Alternatives = choices(m.PlayURL)
		if music.ID != "" || music.Title != "" || music.Author != "" || music.URL != "" || music.Duration != nil {
			return &music
		}
	}
	return nil
}
