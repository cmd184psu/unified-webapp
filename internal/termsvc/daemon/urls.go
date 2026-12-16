package daemon

import (
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// DefaultMaxURLs is the number of recent URLs kept per session.
const DefaultMaxURLs = 8

var urlPattern = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `]+`)

// DetectedURL is one URL found on a session's screen and the last time a scan saw it.
type DetectedURL struct {
	URL string    `json:"url"`
	At  time.Time `json:"at"`
}

// openURL reports whether the last space-separated word of s starts a URL.
func openURL(s string) bool {
	word := s[strings.LastIndexByte(s, ' ')+1:]
	return strings.HasPrefix(word, "http://") || strings.HasPrefix(word, "https://")
}

// rejoinWrappedLines rejoins the rows of a screen of the given width. A row that fills
// the width continues onto the next row only while the text so far ends in an unfinished
// URL, so ordinary full-width rows stay apart. The text is never changed, only read.
func rejoinWrappedLines(text string, width int) []string {
	var rows []string
	cur := ""
	for _, raw := range strings.Split(text, "\n") {
		row := strings.TrimRight(raw, " \r")
		full := width > 0 && utf8.RuneCountInString(row) == width
		cur += row
		if !(full && openURL(cur)) {
			rows = append(rows, cur)
			cur = ""
		}
	}
	if cur != "" {
		rows = append(rows, cur)
	}
	return rows
}

// DetectURLs returns the distinct http(s) URLs on a screen, in the order they appear,
// after rejoining URLs that wrap at width.
func DetectURLs(text string, width int) []string {
	seen := map[string]bool{}
	var out []string
	for _, row := range rejoinWrappedLines(text, width) {
		for _, u := range urlPattern.FindAllString(row, -1) {
			if !seen[u] {
				seen[u] = true
				out = append(out, u)
			}
		}
	}
	return out
}

// URLTracker keeps the most recent URLs seen on one session's screen, oldest first.
type URLTracker struct {
	mu   sync.Mutex
	max  int
	urls []DetectedURL
}

// NewURLTracker returns a tracker that keeps at most max URLs (0 means DefaultMaxURLs).
func NewURLTracker(max int) *URLTracker {
	if max <= 0 {
		max = DefaultMaxURLs
	}
	return &URLTracker{max: max}
}

// Observe records the URLs on the screen text at time at. A URL's At is the last scan
// that saw it. A tracked prefix is replaced by its longer form only when the prefix is
// absent from this scan, so distinct prefix-sharing URLs that are both visible coexist.
func (t *URLTracker) Observe(text string, width int, at time.Time) {
	found := DetectURLs(text, width)
	present := make(map[string]bool, len(found))
	for _, u := range found {
		present[u] = true
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	for _, u := range found {
		idx := -1
		for i := range t.urls {
			if t.urls[i].URL == u {
				idx = i
				break
			}
		}
		if idx >= 0 {
			entry := t.urls[idx]
			entry.At = at
			t.urls = append(t.urls[:idx], t.urls[idx+1:]...)
			t.urls = append(t.urls, entry)
			continue
		}

		growIdx := -1
		for i := range t.urls {
			old := t.urls[i].URL
			if !present[old] && len(u) > len(old) && strings.HasPrefix(u, old) {
				growIdx = i
				break
			}
		}
		if growIdx >= 0 {
			t.urls = append(t.urls[:growIdx], t.urls[growIdx+1:]...)
			t.urls = append(t.urls, DetectedURL{URL: u, At: at})
			continue
		}

		t.urls = append(t.urls, DetectedURL{URL: u, At: at})
	}

	if len(t.urls) > t.max {
		t.urls = append([]DetectedURL(nil), t.urls[len(t.urls)-t.max:]...)
	}
}

// URLs returns a copy of the tracked URLs, oldest first.
func (t *URLTracker) URLs() []DetectedURL {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]DetectedURL, len(t.urls))
	copy(out, t.urls)
	return out
}
