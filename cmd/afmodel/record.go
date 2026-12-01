package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Exchange is one request/response pair as saved on disk.
type Exchange struct {
	Seq    int             `json:"seq"`
	At     time.Time       `json:"at"`
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Status int             `json:"status"`
	Req    json.RawMessage `json:"req"`  // request body (JSON), verbatim
	Resp   string          `json:"resp"` // response body, verbatim (SSE text when streamed)
	CType  string          `json:"content_type"`
}

func record(listen, upstream, dir string) error {
	if upstream == "" {
		return errors.New("record needs -upstream")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	var mu sync.Mutex
	seq := 0
	client := &http.Client{Timeout: 30 * time.Minute}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req, err := http.NewRequestWithContext(r.Context(), r.Method, upstream+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := client.Do(req)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		var saved bytes.Buffer
		buf := make([]byte, 4096)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				saved.Write(buf[:n])
				_, _ = w.Write(buf[:n])
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			if rerr != nil {
				break
			}
		}
		mu.Lock()
		seq++
		n := seq
		mu.Unlock()
		raw := json.RawMessage(body)
		if !json.Valid(raw) {
			raw, _ = json.Marshal(string(body))
		}
		ex := Exchange{Seq: n, At: time.Now().UTC(), Method: r.Method, Path: r.URL.Path, Status: resp.StatusCode,
			Req: raw, Resp: saved.String(), CType: resp.Header.Get("Content-Type")}
		out, _ := json.MarshalIndent(ex, "", " ")
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%04d.json", n)), out, 0o644); err != nil {
			log.Println("save:", err)
		}
	})
	log.Printf("afmodel record: %s -> %s, saving to %s", listen, upstream, dir)
	return http.ListenAndServe(listen, h)
}
