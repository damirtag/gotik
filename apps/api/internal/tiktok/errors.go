package tiktok

// Error identifies a public extraction failure.
type Error string

func (e Error) Error() string { return string(e) }

// Extraction error codes returned to API clients.
const (
	InvalidURL       Error = "INVALID_URL"
	UnsupportedURL   Error = "UNSUPPORTED_URL"
	NotFound         Error = "POST_NOT_FOUND"
	Private          Error = "POST_PRIVATE"
	ExtractionFailed Error = "EXTRACTION_FAILED"
	MediaUnavailable Error = "MEDIA_UNAVAILABLE"
	UpstreamLimited  Error = "UPSTREAM_RATE_LIMITED"
	Timeout          Error = "UPSTREAM_TIMEOUT"
)
