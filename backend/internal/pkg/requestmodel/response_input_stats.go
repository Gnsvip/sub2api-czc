package requestmodel

import (
	"bytes"
	"strconv"
)

// ResponseInputStats is an optional, scalar-only observer on the existing
// duplicate-key pass. It cannot change validation, select a route or grant
// admission. No user string or reference to the body survives the scan.
type ResponseInputStats struct {
	HistoryImageBytes          int64
	HistoryImageCount          int
	total, current, part       int64
	totalImages, currentImages int
	user, image                bool
}

func matchesScalar(raw []byte, expected string) bool {
	if len(raw) == len(expected) {
		return string(raw) == expected
	}
	if len(raw) > len(expected)*6 || !bytes.Contains(raw, []byte{'\\'}) {
		return false
	}
	v, err := strconv.Unquote("\"" + string(raw) + "\"")
	return err == nil && v == expected
}

func (v *ResponseInputStats) observe(s *duplicateScanner, value []byte) {
	frames := s.stack
	n := len(frames)
	if n != 3 && n != 5 {
		return
	}
	if !frames[0].object || frames[1].object || !frames[2].object {
		return
	}
	key := func(i int) []byte { f := frames[i]; return s.body[f.keyStart:f.keyEnd] }
	if !matchesScalar(key(0), "input") {
		return
	}
	if n == 3 {
		if matchesScalar(key(2), "role") {
			v.user = matchesScalar(value, "user")
		}
		return
	}
	if frames[3].object || !frames[4].object || (!matchesScalar(key(2), "content") && !matchesScalar(key(2), "output")) {
		return
	}
	if matchesScalar(key(4), "type") {
		v.image = matchesScalar(value, "input_image")
	}
	if matchesScalar(key(4), "image_url") && bytes.HasPrefix(value, []byte("data:image/")) {
		if head, data, ok := bytes.Cut(value, []byte(",")); ok && bytes.HasSuffix(head, []byte(";base64")) {
			v.part = int64(len(data))
		}
	}
}

func (v *ResponseInputStats) closeObject(depth int) {
	switch depth {
	case 5:
		if v.image && v.part > 0 {
			v.current += v.part
			v.currentImages++
		}
		v.image = false
		v.part = 0
	case 3:
		if v.user {
			v.HistoryImageBytes = v.total
			v.HistoryImageCount = v.totalImages
		}
		v.total += v.current
		v.totalImages += v.currentImages
		v.user = false
		v.current = 0
		v.currentImages = 0
	}
}
