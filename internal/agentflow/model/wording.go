package model

import "strings"

// wordEdges are the marks that may stand around a word without being part of it.
const wordEdges = ".,;:!?()[]"

// KeepsWording says whether new wording for a line holds every word, number and name of the line, so that
// nothing the owner agreed to is lost. When it cannot be sure it says no.
func KeepsWording(before, after string) bool {
	words := map[string]bool{}
	for _, word := range plainWords(after) {
		words[word] = true
	}
	old := plainWords(before)
	for _, word := range old {
		if !words[word] {
			return false
		}
	}
	return len(old) > 0
}

// plainWords are the words of a text without the punctuation around them.
func plainWords(s string) []string {
	var out []string
	for _, field := range strings.Fields(squeeze(s)) {
		if word := strings.Trim(field, wordEdges); word != "" {
			out = append(out, word)
		}
	}
	return out
}
