package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// deadlineServer mounts h under the middleware the way Register does.
func deadlineServer(t *testing.T, e *env, pattern string, h func(http.ResponseWriter, *http.Request)) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	deadlineMux{next: mux, a: e.api}.HandleFunc(pattern, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// A read handler that never answers is cut off at the limit with a 503 that
// names the route (AF-27b).
func TestReadDeadlineCutsOffAHungHandler(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": 80}, http.StatusOK)

	srv := deadlineServer(t, e, "GET /api/slow", func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done() // the deadline is what ends it
	})
	start := time.Now()
	res, err := http.Get(srv.URL + "/api/slow")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("timed out after %s, want the 80 ms limit", d)
	}
	if res.StatusCode != http.StatusServiceUnavailable || res.Header.Get("X-AF-Timeout") != "1" {
		t.Fatalf("status = %d, X-AF-Timeout = %q", res.StatusCode, res.Header.Get("X-AF-Timeout"))
	}
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "timed out" || body["route"] != "GET /api/slow" {
		t.Fatalf("body = %v", body)
	}
}

// A handler that answers inside the limit keeps its own response.
func TestReadDeadlineLeavesAFastHandlerAlone(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": 500}, http.StatusOK)

	srv := deadlineServer(t, e, "GET /api/fast", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	res, err := http.Get(srv.URL + "/api/fast")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || string(out) != "ok" || res.Header.Get("X-AF-Timeout") != "" {
		t.Fatalf("status = %d body = %q timeout header = %q", res.StatusCode, out, res.Header.Get("X-AF-Timeout"))
	}
}

// Streaming routes are exempt: a stream outliving the limit is not cut off.
func TestReadDeadlineSkipsStreamingRoutes(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": 40}, http.StatusOK)

	srv := deadlineServer(t, e, "GET /api/events", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		_, _ = io.WriteString(w, "event")
	})
	res, err := http.Get(srv.URL + "/api/events")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || string(out) != "event" {
		t.Fatalf("status = %d body = %q, want the stream untouched", res.StatusCode, out)
	}
}

// A request past api_slow_log_ms is logged once, with the method, path and time.
func TestSlowRequestIsLogged(t *testing.T) {
	e := newEnv(t, envOpt{})
	e.ok("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": 0, "api_slow_log_ms": 20}, http.StatusOK)

	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })

	srv := deadlineServer(t, e, "GET /api/slowlog", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(60 * time.Millisecond)
		_, _ = io.WriteString(w, "ok")
	})
	res, err := http.Get(srv.URL + "/api/slowlog")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	logged := strings.TrimSpace(buf.String())
	if !strings.Contains(logged, "slow request: GET /api/slowlog took ") {
		t.Fatalf("logged %q, want a slow request line", logged)
	}
	if n := strings.Count(logged, "slow request"); n != 1 {
		t.Fatalf("logged %d slow request lines, want 1: %q", n, logged)
	}
}

// The two thresholds are part of the settings API and reject nonsense.
func TestDeadlineSettingsRoundTrip(t *testing.T) {
	e := newEnv(t, envOpt{})
	view := decode[map[string]any](t, e.ok("GET", "/api/settings", nil, http.StatusOK))
	if view["api_read_timeout_ms"] != float64(5000) || view["api_slow_log_ms"] != float64(2000) {
		t.Fatalf("defaults = %v / %v, want 5000 / 2000", view["api_read_timeout_ms"], view["api_slow_log_ms"])
	}
	e.ok("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": 250, "api_slow_log_ms": 0}, http.StatusOK)
	view = decode[map[string]any](t, e.ok("GET", "/api/settings", nil, http.StatusOK))
	if view["api_read_timeout_ms"] != float64(250) || view["api_slow_log_ms"] != float64(0) {
		t.Fatalf("saved = %v / %v", view["api_read_timeout_ms"], view["api_slow_log_ms"])
	}
	e.field("PUT", "/api/settings", map[string]any{"api_read_timeout_ms": -1}, "api_read_timeout_ms")
}
