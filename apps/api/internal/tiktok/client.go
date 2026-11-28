// Package tiktok resolves public post URLs and extracts their embedded metadata.
package tiktok

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/damirtag/gotik/apps/api/internal/config"
)

// Client fetches public pages with bounded concurrency and redirect validation.
type Client struct {
	http      *http.Client
	slots     chan struct{}
	limit     int64
	redirects int
	mu        sync.Mutex
	resume    time.Time
}

// NewPublicTransport disables environment proxies and dials only validated public IPs.
func NewPublicTransport(concurrency int) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialPublic
	transport.MaxIdleConnsPerHost = concurrency
	transport.MaxResponseHeaderBytes = 128 << 10
	return transport
}

// NewClient configures a reusable HTTP transport and upstream request limits.
func NewClient(cfg config.Config) *Client {
	return &Client{
		http: &http.Client{
			Transport:     NewPublicTransport(cfg.Concurrency),
			Timeout:       cfg.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		slots:     make(chan struct{}, cfg.Concurrency),
		limit:     cfg.BodyLimit,
		redirects: cfg.Redirects,
	}
}

// UserAgent identifies the Go API to TikTok for page and media requests.
const UserAgent = "gotik/1.0"

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
}
var publicV6 = netip.MustParsePrefix("2000::/3")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || (ip.Is6() && !publicV6.Contains(ip)) {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func dialPublic(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	// Validate the entire answer, then connect to the checked IP without a second lookup.
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, UnsupportedURL
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	for _, ip := range ips {
		var conn net.Conn
		conn, err = dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	if err == nil {
		err = ExtractionFailed
	}
	return nil, err
}

func (c *Client) cooldown(value string) {
	until := time.Now().Add(time.Second)
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds >= 0 {
		until = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if t, err := http.ParseTime(value); err == nil {
		until = t
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if until.After(c.resume) {
		c.resume = until
	}
}

// Resolve stops at the first validated permalink.
func (c *Client) Resolve(ctx context.Context, target Target) (Target, error) {
	result, _, err := c.follow(ctx, c.http, target, true)
	return result, err
}

// Fetch retrieves the target page and parses the requested post.
func (c *Client) Fetch(ctx context.Context, target Target) (*Post, error) {
	_, page, err := c.follow(ctx, c.http, target, false)
	if err != nil {
		return nil, err
	}
	return Parse(page, target.ID)
}

func (c *Client) follow(
	ctx context.Context,
	client *http.Client,
	target Target,
	resolve bool,
) (Target, []byte, error) {
	current, err := Normalize(target.URL)
	if err != nil || current.ID != target.ID {
		return Target{}, nil, InvalidURL
	}
	for hops := 0; ; hops++ {
		if resolve && current.ID != "" {
			return current, nil, nil
		}
		page, next, err := c.get(ctx, client, current.URL)
		if err != nil {
			return Target{}, nil, err
		}
		if next == "" {
			if resolve {
				return Target{}, nil, ExtractionFailed
			}
			return current, page, nil
		}
		if hops >= c.redirects {
			return Target{}, nil, ExtractionFailed
		}
		current, err = Normalize(next)
		if err != nil || (target.ID != "" && current.ID != target.ID) {
			return Target{}, nil, ExtractionFailed
		}
	}
}

func (c *Client) get(ctx context.Context, client *http.Client, raw string) ([]byte, string, error) {
	for attempt := 0; ; attempt++ {
		select {
		case c.slots <- struct{}{}:
		case <-ctx.Done():
			return nil, "", ctx.Err()
		}
		data, next, retry, err := c.request(ctx, client, raw)
		<-c.slots
		if err == nil || !retry || attempt == 1 {
			return data, next, err
		}
		select {
		case <-ctx.Done():
			return nil, "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (c *Client) request(ctx context.Context, client *http.Client, raw string) ([]byte, string, bool, error) {
	c.mu.Lock()
	limited := time.Now().Before(c.resume)
	c.mu.Unlock()
	if limited {
		return nil, "", false, UpstreamLimited
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, "", false, InvalidURL
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html")
	res, err := client.Do(req)
	if err != nil {
		retry, cause := classifyReadError(ctx, err, io.EOF)
		return nil, "", retry, cause
	}
	defer func() { _ = res.Body.Close() }()
	slog.DebugContext(
		ctx,
		"TikTok page response",
		"host",
		req.URL.Hostname(),
		"status",
		res.StatusCode,
		"bytes",
		res.ContentLength,
	)
	switch res.StatusCode {
	case 301, 302, 303, 307, 308:
		location, err := res.Location()
		if err != nil {
			return nil, "", false, ExtractionFailed
		}
		return nil, location.String(), false, nil
	case 404, 410:
		return nil, "", false, NotFound
	case 429:
		c.cooldown(res.Header.Get("Retry-After"))
		return nil, "", false, UpstreamLimited
	case 502, 503, 504:
		if after := res.Header.Get("Retry-After"); after != "" {
			c.cooldown(after)
			return nil, "", false, UpstreamLimited
		}
		return nil, "", true, ExtractionFailed
	case 200:
	default:
		return nil, "", false, ExtractionFailed
	}
	if res.ContentLength > c.limit {
		return nil, "", false, ExtractionFailed
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, c.limit+1))
	if err != nil {
		retry, cause := classifyReadError(ctx, err, io.ErrUnexpectedEOF)
		return nil, "", retry, cause
	}
	if int64(len(data)) > c.limit {
		return nil, "", false, ExtractionFailed
	}
	return data, "", false, nil
}

func classifyReadError(ctx context.Context, err, retryable error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return true, Timeout
	}
	return errors.Is(err, retryable), ExtractionFailed
}
