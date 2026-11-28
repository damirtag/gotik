package tiktok

import (
	"encoding/json"
	"net/url"
)

// Web hydration uses strings, address lists and lists of source objects.
// Interpret only known URL-bearing members. Never construct a URL from a media ID.
type addresses []string

func (a *addresses) UnmarshalJSON(raw []byte) error {
	// Lists may contain literal URLs or objects with a src member.
	if raw[0] != '[' {
		return a.addEntry(raw)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	for _, entry := range entries {
		if err := a.addEntry(entry); err != nil {
			return err
		}
	}
	return nil
}

func (a *addresses) addEntry(raw []byte) error {
	switch raw[0] {
	case '"':
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return err
		}
		a.add(value)
	case '{':
		var entry struct {
			Src, URL string
			URLList  []string
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			return err
		}
		a.add(entry.Src)
		a.add(entry.URL)
		for _, rawURL := range entry.URLList {
			a.add(rawURL)
		}
	}
	return nil
}

func (a *addresses) add(raw string) {
	if raw != "" && validMediaURL(raw) {
		*a = append(*a, raw)
	}
}

func validMediaURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// choices retains the first occurrence of each exact URL within one asset role.
func choices(groups ...addresses) (primary string, alternatives []string) {
	seen := make(map[string]struct{})
	for _, group := range groups {
		for _, s := range group {
			if _, exists := seen[s]; exists {
				continue
			}
			seen[s] = struct{}{}
			if primary == "" {
				primary = s
			} else {
				alternatives = append(alternatives, s)
			}
		}
	}
	return primary, alternatives
}
