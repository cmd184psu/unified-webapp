package daemon

import (
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// DefaultMaxURLs is the number of recent URLs kept per session (FR9).
const DefaultMaxURLs = 8

// DetectedURL is one URL found in a session's emulator output.
type DetectedURL struct {
	URL string    `json:"url"`
	At  time.Time `json:"at"`
}

// rejoinWrappedLines joins terminal lines that wrap at width without changing
// the underlying byte stream. Lines shorter than width keep their newlines.
func rejoinWrappedLines(text string, width int) string {
	if width <= 0 || text == "" {
		return text
	}
	lines := strings.Split(text, "\n")
	var out strings.Builder
	var carry strings.Builder
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		// Terminal lines are space-padded to the width; a line that fills the
		// width has no trailing padding and is the result of a wrap.
		trimmed := strings.TrimRight(line, " ")
		carry.WriteString(trimmed)
		wrapped := utf8.RuneCountInString(trimmed) == width && len(trimmed) > 0
		if wrapped && i < len(lines)-1 {
			continue
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(carry.String())
		carry.Reset()
	}
	if carry.Len() > 0 {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(carry.String())
	}
	return out.String()
}

// DetectURLs scans emulator output for http(s) URLs after rejoining wrapped
// lines. It returns unique URLs in the order they appear.
func DetectURLs(text string, width int) []string {
	joined := rejoinWrappedLines(text, width)
	matches := urlPattern.FindAllString(joined, -1)
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if seen[match] {
			continue
		}
		seen[match] = true
		out = append(out, match)
	}
	return out
}

// URLTracker keeps the most recent few URLs seen in one session's emulator
// output, each with the time it was last seen.
type URLTracker struct {
	mu   sync.Mutex
	max  int
	urls []DetectedURL
}

// NewURLTracker returns a tracker capped at max URLs (zero uses DefaultMaxURLs).
func NewURLTracker(max int) *URLTracker {
	if max <= 0 {
		max = DefaultMaxURLs
	}
	return &URLTracker{max: max}
}

// Observe scans text without modifying it and records any URLs at time at.
func (t *URLTracker) Observe(text string, width int, at time.Time) {
	found := DetectURLs(text, width)
	if len(found) == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, url := range found {
		t.recordLocked(url, at)
	}
}

func (t *URLTracker) recordLocked(url string, at time.Time) {
	for i := range t.urls {
		if t.urls[i].URL != url {
			continue
		}
		entry := t.urls[i]
		entry.At = at
		copy(t.urls[i:], t.urls[i+1:])
		t.urls[len(t.urls)-1] = entry
		return
	}
	t.urls = append(t.urls, DetectedURL{URL: url, At: at})
	if len(t.urls) > t.max {
		t.urls = append([]DetectedURL(nil), t.urls[len(t.urls)-t.max:]...)
	}
}

// URLs returns a snapshot of the tracked URLs, oldest first.
func (t *URLTracker) URLs() []DetectedURL {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]DetectedURL, len(t.urls))
	copy(out, t.urls)
	return out
}

// Strings returns a snapshot of the tracked URL strings, oldest first.
func (t *URLTracker) Strings() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.urls))
	for i := range t.urls {
		out[i] = t.urls[i].URL
	}
	return out
}
