package wc

import "unicode/utf8"

// Split divides data into n chunks of roughly equal size.
// Every cut falls on a separator, so no word is split across chunks.
func Split(data []byte, n int) [][]byte {
	chunks := make([][]byte, 0, n)
	start := 0
	for i := 1; i < n; i++ {
		cut := findCut(data, max(start, i*len(data)/n))
		chunks = append(chunks, data[start:cut])
		start = cut
	}
	return append(chunks, data[start:])
}

// findCut returns the first position at or after pos where a separator starts.
func findCut(data []byte, pos int) int {
	// Step off the middle of a multi-byte character.
	for pos < len(data) && !utf8.RuneStart(data[pos]) {
		pos++
	}
	for pos < len(data) {
		r, size := utf8.DecodeRune(data[pos:])
		if IsSeparator(r) {
			return pos
		}
		pos += size
	}
	return len(data)
}