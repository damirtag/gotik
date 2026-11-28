package media

import (
	"bytes"
	"os"
	"testing"
)

func TestPromisedTrack(t *testing.T) {
	source, err := os.ReadFile("../../testdata/delivery.mp4")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"vide", "soun"} {
		if !CheckMP4Track(bytes.NewReader(source), int64(len(source)), kind) {
			t.Fatalf("missing fixture track %s", kind)
		}
		other := bytes.ReplaceAll(source, []byte(kind), []byte("text"))
		if CheckMP4Track(bytes.NewReader(other), int64(len(other)), kind) {
			t.Fatalf("accepted unrelated track for %s", kind)
		}
	}
}
