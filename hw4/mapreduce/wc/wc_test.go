package wc

import (
	"slices"
	"testing"
)

func TestTokenize(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"To be, or not to be: that is the question.",
			[]string{"to", "be", "or", "not", "to", "be", "that", "is", "the", "question"}},
		{"HAMLET.  Hamlet,hamlet", []string{"hamlet", "hamlet", "hamlet"}},
		{"Don't", []string{"don", "t"}},
		{"  ...  ", nil},
	}
	for _, tc := range tests {
		got := Tokenize(tc.in)
		if !slices.Equal(got, tc.want) {
			t.Errorf("Tokenize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
