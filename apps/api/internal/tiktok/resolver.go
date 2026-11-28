package tiktok

import (
	"net/url"
	"regexp"
	"strings"
)

// Target holds a normalized URL and the post ID when known.
type Target struct{ URL, ID string }

var (
	permalink = regexp.MustCompile(`^/(@[a-zA-Z0-9_.-]{1,64})/(?:video|photo)/([0-9]{1,20})/?$`)
	shortPath = regexp.MustCompile(`^/([a-zA-Z0-9_-]{1,128})/?$`)
)

// Normalize validates a supported TikTok URL and strips tracking parameters.
func Normalize(raw string) (Target, error) {
	if len(raw) > 8192 {
		return Target{}, InvalidURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return Target{}, InvalidURL
	}
	host := strings.ToLower(u.Host)
	switch host {
	case "www.tiktok.com", "tiktok.com":
		if m := permalink.FindStringSubmatch(u.EscapedPath()); m != nil {
			return Target{"https://www.tiktok.com/" + m[1] + "/video/" + m[2], m[2]}, nil
		}
	case "vm.tiktok.com", "vt.tiktok.com":
		if m := shortPath.FindStringSubmatch(u.EscapedPath()); m != nil {
			return Target{"https://" + host + "/" + m[1] + "/", ""}, nil
		}
	}
	return Target{}, UnsupportedURL
}
