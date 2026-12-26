package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The Clean section tells how big Go's build cache is, and clears it with Go's own command.
func TestCleanSectionShowsAndClearsTheGoBuildCache(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("GOCACHE", cache)
	entry := filepath.Join(cache, "00", "entry-d")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, make([]byte, 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &API{}
	view := func(w *httptest.ResponseRecorder) (got goCacheView) {
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		return got
	}
	w := httptest.NewRecorder()
	a.getGoCache(w, httptest.NewRequest(http.MethodGet, "/api/clean/go-cache", nil))
	if got := view(w); got.Path != cache || got.Bytes < 4096 {
		t.Fatalf("before: %+v", got)
	}
	w = httptest.NewRecorder()
	a.clearGoCache(w, httptest.NewRequest(http.MethodPost, "/api/clean/go-cache", nil))
	view(w)
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Fatalf("the cache entry is still there: %v", err)
	}
}
