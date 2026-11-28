package media

import (
	"bytes"
	"encoding/binary"
)

// MP4Sample checks a bounded prefix and returns the offset of any movie metadata
// that follows a media-data box outside that prefix.
func MP4Sample(data []byte, length int64) (ready bool, movieOffset int64) {
	if int64(len(data)) == length {
		return CheckMP4Track(bytes.NewReader(data), length, "vide"), 0
	}
	kind, header, size := box(data, length)
	if kind != "ftyp" || !completeFileType(size, header, len(data)) {
		return false, 0
	}
	var movie, payload bool
	for offset := size; offset < int64(len(data)); offset += size {
		part := data[offset:]
		kind, header, size = box(part, length-offset)
		if size == 0 {
			break
		}
		switch kind {
		case "moov":
			movie = size <= int64(len(part)) && hasVideoTrack(part[header:size])
		case "mdat":
			payload = size > int64(header) && len(part) > header
			end := offset + size
			if payload && !movie && outsideSample(end, len(data), length) {
				return false, end
			}
		}
		if movie && payload {
			return true, 0
		}
	}
	return false, 0
}

// MP4Movie checks a bounded sample starting after a verified media-data box.
func MP4Movie(data []byte, length int64) bool {
	for len(data) > 0 {
		kind, header, size := box(data, length)
		if size == 0 || size > int64(len(data)) {
			return false
		}
		if kind == "moov" {
			return hasVideoTrack(data[header:size])
		}
		data, length = data[size:], length-size
	}
	return false
}

func hasVideoTrack(data []byte) bool {
	for len(data) > 0 {
		kind, header, size := box(data, int64(len(data)))
		if size == 0 {
			return false
		}
		if kind == "trak" {
			handler := boxPayload(boxPayload(data[header:size], "mdia"), "hdlr")
			if len(handler) >= 12 && string(handler[8:12]) == "vide" {
				return true
			}
		}
		data = data[size:]
	}
	return false
}

func boxPayload(data []byte, want string) []byte {
	for len(data) > 0 {
		kind, header, size := box(data, int64(len(data)))
		if size == 0 {
			return nil
		}
		if kind == want {
			return data[header:size]
		}
		data = data[size:]
	}
	return nil
}

func box(data []byte, remaining int64) (kind string, header int, size int64) {
	if len(data) < 8 || remaining < 8 {
		return "", 0, 0
	}
	header = 8
	length := uint64(binary.BigEndian.Uint32(data[:4]))
	switch length {
	case 0:
		length = uint64(remaining)
	case 1:
		if len(data) < 16 {
			return "", 0, 0
		}
		header, length = 16, binary.BigEndian.Uint64(data[8:16])
	}
	if length < uint64(header) || length > uint64(remaining) {
		return "", 0, 0
	}
	return string(data[4:8]), header, int64(length)
}

// An incomplete next header requires a new probe at the exact box boundary.
func outsideSample(end int64, sample int, length int64) bool {
	return end >= int64(sample)-7 && end < length
}

func completeFileType(size int64, header, sample int) bool {
	return size >= int64(header)+8 && size <= int64(sample)
}
