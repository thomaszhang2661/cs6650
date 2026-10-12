package wc

import (
	"bytes"
	"maps"
	"testing"
)

func TestSplitPreservesCounts(t *testing.T) {
	text := "To be, or not to be: that is the question. Whether 'tis nobler, café naïve 你好世界"
	for n := 1; n <= 12; n++ {
		chunks := Split([]byte(text), n)

		if len(chunks) != n {
			t.Fatalf("n=%d: got %d chunks", n, len(chunks))
		}
		if joined := bytes.Join(chunks, nil); string(joined) != text {
			t.Fatalf("n=%d: chunks do not rejoin to the original text", n)
		}

		merged := make(map[string]int)
		for _, c := range chunks {
			for w, k := range Count(string(c)) {
				merged[w] += k
			}
		}

		parts := make([]map[string]int, 0, len(chunks))
		for _, c := range chunks {
			parts = append(parts, Count(string(c)))
		}
		// if !maps.Equal(merged, Count(text)) {
		// 	t.Errorf("n=%d: counts differ: got %v, want %v", n, merged, Count(text))
		// }
		if merged := Merge(parts...); !maps.Equal(merged, Count(text)) {
			t.Errorf("n=%d: counts differ", n)
		}
	}
}