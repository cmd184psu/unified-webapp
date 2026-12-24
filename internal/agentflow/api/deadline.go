package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	// defaultAPIReadTimeoutMS is the GET handler deadline until the setting says
	// otherwise (AF-27b).
	defaultAPIReadTimeoutMS = 5000
	// defaultAPISlowLogMS is the slow-request threshold until the setting says
	// otherwise (AF-27b).
	defaultAPISlowLogMS = 2000
)

// streamingRoutes answer for as long as the client listens, so the read
// deadline would cut them off (AF-27b). The list is explicit on purpose: a new
// streaming route has to be added here.
var streamingRoutes = map[string]bool{
	"GET /api/events":             true, // SSE: the event stream (RC5)
	"GET /api/stages/{id}/stream": true, // stage log follow (UI3)
	"GET /api/jobs/{id}":          true, // a job wait (?wait=SECONDS) holds the request until the job ends
	// Seat terminals upgrade to a WebSocket, which needs the raw connection.
	"GET /api/seats/{callsign}/terminal":              true,
	"GET /api/peer/projects/{slug}/history":           true, // a project's whole history can take minutes
	"GET /api/peer/seats/{callsign}/terminal":         true,
	"GET /api/peers/{name}/seats/{callsign}/terminal": true,
}

// deadlineMux wraps each route as it is registered: GET handlers run under the
// read deadline and every request is timed for the slow log.
type deadlineMux struct {
	next muxer
	a    *API
}

func (m deadlineMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.next.HandleFunc(pattern, m.a.withDeadline(pattern, h))
}

// requestLimits reads the two thresholds, falling back to the defaults when the
// store cannot answer so a broken settings row never fails a request.
func (a *API) requestLimits(ctx context.Context) (readMS, slowMS int) {
	readMS, slowMS = defaultAPIReadTimeoutMS, defaultAPISlowLogMS
	if a.deps.Store == nil {
		return
	}
	if s, err := a.deps.Store.GetSettings(ctx); err == nil {
		readMS, slowMS = s.APIReadTimeoutMS, s.APISlowLogMS
	}
	return
}

// withDeadline bounds a GET handler by api_read_timeout_ms and logs any request
// slower than api_slow_log_ms (AF-27b). A handler that runs past the deadline
// is abandoned: the context handed to it is cancelled and the client gets
// 503 {"error":"timed out","route":...} with X-AF-Timeout: 1, so a stuck read
// cannot hold a request open forever.
func (a *API) withDeadline(pattern string, h func(http.ResponseWriter, *http.Request)) func(http.ResponseWriter, *http.Request) {
	method := pattern
	if m, _, ok := strings.Cut(pattern, " "); ok {
		method = m
	}
	return func(w http.ResponseWriter, r *http.Request) {
		// A stream lasts as long as its client listens, so it is neither timed
		// out nor reported as a slow request.
		if streamingRoutes[pattern] {
			h(w, r)
			return
		}
		start := time.Now()
		readMS, slowMS := a.requestLimits(r.Context())
		defer func() {
			if slowMS <= 0 {
				return
			}
			if d := time.Since(start); d >= time.Duration(slowMS)*time.Millisecond {
				log.Printf("slow request: %s %s took %s", r.Method, r.URL.Path, d.Round(10*time.Millisecond))
			}
		}()
		if method != http.MethodGet || readMS <= 0 {
			h(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(readMS)*time.Millisecond)
		defer cancel()
		tw := &timeoutWriter{w: w, h: make(http.Header)}
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer func() {
				// net/http recovers handler panics on its own goroutine; this one
				// is ours, so it must not take the process down.
				if rec := recover(); rec != nil {
					log.Printf("panic in %s: %v", pattern, rec)
					if tw.expire() {
						writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error", "route": pattern})
					}
				}
			}()
			h(tw, r.WithContext(ctx))
		}()
		select {
		case <-done:
		case <-ctx.Done():
			// The handler may have started a response already; then it is too
			// late to replace it and the connection is the client's to drop.
			if !tw.expire() {
				return
			}
			w.Header().Set("X-AF-Timeout", "1")
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "timed out", "route": pattern})
		}
	}
}

// timeoutWriter is the writer a read handler sees. expire turns every later
// write into a no-op so an abandoned handler cannot corrupt the 503 that
// replaced its response, and it reports false when a response was already
// under way.
type timeoutWriter struct {
	mu   sync.Mutex
	w    http.ResponseWriter
	h    http.Header
	code int
	dead bool
}

func (t *timeoutWriter) Header() http.Header { return t.h }

func (t *timeoutWriter) WriteHeader(code int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.writeHeaderLocked(code)
}

func (t *timeoutWriter) writeHeaderLocked(code int) {
	if t.dead || t.code != 0 {
		return
	}
	t.code = code
	dst := t.w.Header()
	for k, vs := range t.h {
		dst[k] = vs
	}
	t.w.WriteHeader(code)
}

func (t *timeoutWriter) Write(b []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.dead {
		return len(b), nil
	}
	if t.code == 0 {
		t.writeHeaderLocked(http.StatusOK)
	}
	return t.w.Write(b)
}

// expire abandons the response. It reports false when headers were already
// sent, so the caller knows the 503 cannot replace them.
func (t *timeoutWriter) expire() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	sent := t.code != 0
	t.dead = true
	return !sent
}
