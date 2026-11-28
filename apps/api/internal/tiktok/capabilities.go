package tiktok

// StreamReference describes one position in the original post, including unavailable slides.
type StreamReference struct {
	Mode      string `json:"mode"`
	URL       string `json:"url,omitempty"`
	StreamURL string `json:"stream_url,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// Capabilities records delivery options in the same order as post metadata.
type Capabilities struct {
	Video  *StreamReference  `json:"video,omitempty"`
	Images []StreamReference `json:"images,omitempty"`
	Audio  *StreamReference  `json:"audio,omitempty"`
}
