package wc

import (
	"strings"
	"unicode"
)

// IsSeparator reports whether r separates words.
// Any rune that is not a letter is a separator.
func IsSeparator(r rune) bool {
	return !unicode.IsLetter(r)
}

// Tokenize splits text into lowercase words.
func Tokenize(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), IsSeparator)
}

// Count returns how many times each word appears in text.
func Count(text string) map[string]int {
	counts := make(map[string]int)
	for _, w := range Tokenize(text) {
		counts[w]++
	}
	return counts
}

// Merge adds up word counts from several partial results.
func Merge(parts ...map[string]int) map[string]int {
	total := make(map[string]int)
	for _, part := range parts {
		for w, n := range part {
			total[w] += n
		}
	}
	return total
}