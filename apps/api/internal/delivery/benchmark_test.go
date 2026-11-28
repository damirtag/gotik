package delivery

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

type discardResponse struct{ header http.Header }

func (w discardResponse) Header() http.Header       { return w.header }
func (discardResponse) WriteHeader(int)             {}
func (discardResponse) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkStreamVideo(b *testing.B) {
	payload, err := os.ReadFile("../../testdata/delivery.mp4")
	if err != nil {
		b.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	header := http.Header{"Content-Type": {"video/mp4"}}
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for b.Loop() {
		res := &http.Response{
			StatusCode:    200,
			Header:        header,
			Body:          io.NopCloser(bytes.NewReader(payload)),
			ContentLength: int64(len(payload)),
		}
		writeMedia(discardResponse{make(http.Header)}, r, res, streamGrant{kind: "video", filename: "123"})
	}
}
