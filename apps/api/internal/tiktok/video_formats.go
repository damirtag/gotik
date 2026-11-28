package tiktok

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
)

// WebFormats orders published MP4 candidates by rendition and keeps mirror URLs intact.
func (v *Video) WebFormats() []Variant {
	variants := slices.Clone(v.Variants)
	slices.SortStableFunc(variants, func(a, b Variant) int {
		return cmp.Or(
			cmp.Compare(resolution(b), resolution(a)),
			cmp.Compare(codecPreference(b.Codec), codecPreference(a.Codec)),
			cmp.Compare(b.Bitrate, a.Bitrate),
		)
	})
	variants = append(variants,
		Variant{URL: v.URL, Alternatives: v.Alternatives, Width: v.Width, Height: v.Height},
		Variant{URL: v.DownloadURL, Alternatives: v.DownloadAlternatives},
	)

	formats := make([]Variant, 0, len(variants))
	seen := make(map[string]struct{})
	for _, variant := range variants {
		if strings.HasPrefix(strings.ToLower(variant.Codec), "bytevc2") {
			continue
		}
		var addresses []string
		for _, raw := range slices.Concat([]string{variant.URL}, variant.Alternatives) {
			u, err := url.Parse(raw)
			if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
				strings.EqualFold(
					u.Hostname(),
					"www.tiktok.com",
				) || strings.HasSuffix(u.Path, "/media-video-hvc1/") {
				continue
			}
			if _, duplicate := seen[raw]; !duplicate {
				seen[raw] = struct{}{}
				addresses = append(addresses, raw)
			}
		}
		if len(addresses) > 0 {
			variant.URL, variant.Alternatives = addresses[0], addresses[1:]
			formats = append(formats, variant)
		}
	}
	return formats
}

func resolution(v Variant) int {
	if v.Width == 0 || v.Height == 0 {
		return max(v.Width, v.Height)
	}
	return min(v.Width, v.Height)
}

func codecPreference(codec string) int {
	codec = strings.ToLower(codec)
	switch {
	case strings.HasPrefix(codec, "av1"):
		return 3
	case strings.HasPrefix(codec, "h265"), strings.HasPrefix(codec, "hevc"), strings.HasPrefix(codec, "bytevc1"):
		return 2
	case strings.HasPrefix(codec, "h264"), strings.HasPrefix(codec, "avc"):
		return 1
	default:
		return 0
	}
}
