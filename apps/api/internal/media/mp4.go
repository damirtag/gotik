// Package media validates MP4 responses with bounded streaming reads.
package media

import (
	"encoding/binary"
	"io"
	"mime"
	"net/http"
	"strings"
)

// MaxMP4Bytes is the largest full file checked by the streaming verifier.
const MaxMP4Bytes = 64 << 20

// MP4Headers reports whether the response can carry unencoded MP4 bytes.
func MP4Headers(headers http.Header) bool {
	contentType, _, _ := mime.ParseMediaType(headers.Get("Content-Type"))
	encoding := headers.Get("Content-Encoding")
	validType := contentType == "video/mp4" || contentType == "application/mp4" ||
		contentType == "application/octet-stream"
	return validType &&
		(encoding == "" || strings.EqualFold(encoding, "identity"))
}

// VerifyMP4 reads and checks the complete file structure up to 64 MiB.
func VerifyMP4(res *http.Response) bool {
	if res.StatusCode != http.StatusOK || !MP4Headers(res.Header) || res.ContentLength > MaxMP4Bytes {
		return false
	}
	return CheckMP4(res.Body, res.ContentLength)
}

// CheckMP4 checks a complete MP4 box layout without buffering the media.
// A negative length indicates an unknown file size.
func CheckMP4(reader io.Reader, length int64) bool {
	return CheckMP4Track(reader, length, "")
}

// CheckMP4Track also requires the hdlr type within a moov/trak/mdia path
// when the response promises a specific kind of media.
func CheckMP4Track(reader io.Reader, length int64, handler string) bool {
	body := &io.LimitedReader{R: reader, N: MaxMP4Bytes + 1}
	if !readFileType(body) {
		return false
	}
	var movie, data bool
	for {
		kind, payload, err := readBox(body)
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		switch kind {
		case "moov":
			part := &io.LimitedReader{R: body, N: payload}
			movie = movie || matchingMovie(part, handler)
			payload = part.N
		case "mdat":
			if payload == -1 {
				n, err := io.Copy(io.Discard, body)
				data = err == nil && n > 0
				continue
			}
			data = data || payload > 0
		}
		if _, err := io.CopyN(io.Discard, body, payload); err != nil {
			return false
		}
	}
	consumed := MaxMP4Bytes + 1 - body.N
	return movie && data && completeLength(consumed, length)
}

// readBox leaves r at the payload. An mdat extending to EOF returns length -1.
func readBox(r *io.LimitedReader) (string, int64, error) {
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return "", 0, err
	}
	kind := string(header[4:])
	size, headerSize := uint64(binary.BigEndian.Uint32(header[:4])), uint64(8)
	switch size {
	case 0:
		if kind == "mdat" {
			return kind, -1, nil
		}
		return "", 0, io.ErrUnexpectedEOF
	case 1:
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return "", 0, io.ErrUnexpectedEOF
		}
		size, headerSize = binary.BigEndian.Uint64(header[:]), 16
	}
	if size < headerSize || size-headerSize > uint64(r.N) {
		return "", 0, io.ErrUnexpectedEOF
	}
	return kind, int64(size - headerSize), nil
}

func containsTrack(container *io.LimitedReader, path []string, handler string) bool {
	for container.N > 0 {
		kind, size, err := readBox(container)
		if err != nil || size < 0 {
			return false
		}
		part := &io.LimitedReader{R: container, N: size}
		if kind == path[0] {
			if len(path) == 1 {
				var fields [12]byte // full box flags, pre-defined field, handler type
				if _, err := io.ReadFull(part, fields[:]); err == nil && string(fields[8:]) == handler {
					return true
				}
			} else if containsTrack(part, path[1:], handler) {
				return true
			}
		}
		if _, err := io.CopyN(io.Discard, part, part.N); err != nil {
			return false
		}
	}
	return false
}

func matchingMovie(part *io.LimitedReader, handler string) bool {
	if handler == "" {
		return part.N > 0
	}
	return containsTrack(part, []string{"trak", "mdia", "hdlr"}, handler)
}

func completeLength(read, expected int64) bool {
	return read <= MaxMP4Bytes && (expected < 0 || read == expected)
}

func readFileType(body *io.LimitedReader) bool {
	kind, size, err := readBox(body)
	if err != nil || kind != "ftyp" || size < 8 {
		return false
	}
	_, err = io.CopyN(io.Discard, body, size)
	return err == nil
}
