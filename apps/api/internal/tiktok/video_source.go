package tiktok

import (
	"context"
	"net/http"
	"net/http/cookiejar"

	"golang.org/x/net/publicsuffix"
)

// PostSource resolves and extracts fresh post metadata with a private, domain-scoped session.
// The delivery layer checks permission before issuing any references.
func (c *Client) PostSource(ctx context.Context, target Target) (*Post, http.CookieJar, error) {
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err != nil {
		return nil, nil, err
	}
	client := *c.http
	client.Jar = jar
	if target.ID == "" {
		target, _, err = c.follow(ctx, &client, target, true)
		if err != nil {
			return nil, nil, err
		}
	}
	_, page, err := c.follow(ctx, &client, target, false)
	if err != nil {
		return nil, nil, err
	}
	post, err := Parse(page, target.ID)
	if err != nil {
		return nil, nil, err
	}
	return post, jar, nil
}
