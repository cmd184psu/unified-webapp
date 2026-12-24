package static

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// A page opened after a deploy must be the new one: the browser asks whether its copy is still right, and
// is told so in a few bytes when it is.
func TestABrowserAsksWhetherItsCopyIsStillRight(t *testing.T) {
	dir := setupSharedDir(t)
	if err := os.WriteFile(filepath.Join(dir, "style.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	for target, h := range map[string]http.Handler{"/style.css": NewHandler(dir), "/shared/dist/shared.css": SharedHandler(dir)} {
		first := doShared(h, http.MethodGet, target)
		if got := first.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, want no-cache", target, got)
		}
		again := httptest.NewRequest(http.MethodGet, target, nil)
		again.Header.Set("If-Modified-Since", first.Header().Get("Last-Modified"))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, again)
		if w.Code != http.StatusNotModified {
			t.Errorf("%s: second time = %d, want 304", target, w.Code)
		}
	}
}
