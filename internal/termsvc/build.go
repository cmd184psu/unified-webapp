package termsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/platform/config"
	"cmd184psu/unified-webapp/internal/platform/middleware"
	"cmd184psu/unified-webapp/internal/platform/response"
	"cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/proto"

	"github.com/gorilla/websocket"
)

func Build(cfg config.TermsvcConfig) (http.Handler, error) {
	staticDir := strings.TrimSpace(cfg.StaticDir)
	if err := checkStaticDir(staticDir); err != nil {
		return nil, err
	}

	socketPath := strings.TrimSpace(cfg.SocketPath)
	if socketPath == "" {
		socketPath = "/tmp/termd.sock"
	}

	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir != "" {
		if err := os.MkdirAll(dataDir, 0o750); err != nil {
			return nil, fmt.Errorf("termsvc: create data dir %s: %w", dataDir, err)
		}
	}

	srv := &server{
		socketPath: socketPath,
		staticDir:  staticDir,
		mux:        http.NewServeMux(),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 << 10,
			WriteBufferSize: 32 << 10,
			CheckOrigin:     middleware.SameOrigin,
		},
	}
	srv.routes()
	return srv.mux, nil
}

type server struct {
	socketPath string
	staticDir  string
	mux        *http.ServeMux
	upgrader   websocket.Upgrader
}

func (s *server) routes() {
	s.mux.HandleFunc("GET /api/termsvc/sessions", s.handleSessionsList)
	s.mux.HandleFunc("POST /api/termsvc/sessions", s.handleSessionsCreate)
	s.mux.HandleFunc("DELETE /api/termsvc/sessions/{name}", s.handleSessionsDelete)
	s.mux.HandleFunc("GET /api/termsvc/sessions/{name}/capture", s.handleCapture)
	s.mux.HandleFunc("GET /api/termsvc/ws", s.handleWS)
	if strings.TrimSpace(s.staticDir) != "" {
		s.mux.Handle("/", staticHandler(s.staticDir))
	}
}

func (s *server) handleSessionsList(w http.ResponseWriter, r *http.Request) {
	c, err := client.Dial(s.socketPath)
	if err != nil {
		response.WriteError(w, http.StatusBadGateway, "termsvc: daemon unavailable")
		return
	}
	defer c.Close()

	prefix := r.URL.Query().Get("prefix")
	sessions, err := c.List(r.Context(), prefix)
	if err != nil {
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	urls, err := c.ListURLs(r.Context(), prefix)
	if err != nil {
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	info, err := c.ListInfo(r.Context(), prefix)
	if err != nil {
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}

	if sessions == nil {
		sessions = []string{}
	}
	if urls == nil {
		urls = map[string][]client.DetectedURL{}
	}
	if info == nil {
		info = map[string]proto.SessionInfo{}
	}
	body := map[string]any{
		"sessions":     sessions,
		"session_urls": urls,
		"session_info": info,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func (s *server) handleSessionsCreate(w http.ResponseWriter, r *http.Request) {
	var spec proto.Spec
	if err := json.NewDecoder(r.Body).Decode(&spec); err != nil {
		response.WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(spec.Name) == "" {
		response.WriteError(w, http.StatusBadRequest, "name is required")
		return
	}

	c, err := client.Dial(s.socketPath)
	if err != nil {
		response.WriteError(w, http.StatusBadGateway, "termsvc: daemon unavailable")
		return
	}
	defer c.Close()

	if err := c.Create(r.Context(), spec); err != nil {
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (s *server) handleSessionsDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	c, err := client.Dial(s.socketPath)
	if err != nil {
		response.WriteError(w, http.StatusBadGateway, "termsvc: daemon unavailable")
		return
	}
	defer c.Close()

	alive, err := c.Has(r.Context(), name)
	if err != nil {
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	if !alive {
		response.WriteError(w, http.StatusNotFound, proto.ErrNoSession.Error())
		return
	}
	if err := c.Kill(r.Context(), name); err != nil {
		if errors.Is(err, proto.ErrNoSession) {
			response.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) handleCapture(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	history := 0
	if v := r.URL.Query().Get("history"); v != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			response.WriteError(w, http.StatusBadRequest, "invalid history")
			return
		}
		history = n
	}

	c, err := client.Dial(s.socketPath)
	if err != nil {
		response.WriteError(w, http.StatusBadGateway, "termsvc: daemon unavailable")
		return
	}
	defer c.Close()

	screen, err := c.Capture(r.Context(), name, history)
	if err != nil {
		if errors.Is(err, proto.ErrNoSession) {
			response.WriteError(w, http.StatusNotFound, err.Error())
			return
		}
		response.WriteError(w, statusForErr(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"screen": screen})
}

func statusForErr(err error) int {
	if errors.Is(err, proto.ErrNoSession) {
		return http.StatusNotFound
	}
	if errors.Is(err, client.ErrTooManySessions) {
		return http.StatusTooManyRequests
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return http.StatusBadGateway
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}

type wsSession struct {
	conn *websocket.Conn
	srv  *server

	mu   sync.Mutex
	term *termConn

	writeMu sync.Mutex
}

type termConn struct {
	attach  net.Conn
	control *client.Client
	name    string

	closeOnce sync.Once
}

func (t *termConn) Write(p []byte) (int, error) { return t.attach.Write(p) }
func (t *termConn) Output() io.Reader           { return t.attach }
func (t *termConn) Resize(cols, rows int) error {
	if t.control != nil {
		return t.control.Resize(context.Background(), t.name, cols, rows)
	}
	return nil
}
func (t *termConn) Close() error {
	t.closeOnce.Do(t.closeResources)
	return nil
}

func (t *termConn) closeResources() {
	if t.attach != nil {
		_ = t.attach.Close()
	}
	if t.control != nil {
		_ = t.control.Close()
	}
}

func (s *server) handleWS(w http.ResponseWriter, r *http.Request) {
	ws, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	ws.SetReadLimit(8 << 10)
	sess := &wsSession{conn: ws, srv: s}
	defer ws.Close()
	defer sess.closeTerm()

	for {
		mt, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		switch mt {
		case websocket.BinaryMessage:
			sess.forwardInput(data)
		case websocket.TextMessage:
			var msg struct {
				Type string `json:"type"`
				Name string `json:"name"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if err := json.Unmarshal(data, &msg); err != nil {
				sess.sendError("malformed control message")
				continue
			}
			switch msg.Type {
			case "attach":
				sess.doAttach(msg.Name, msg.Cols, msg.Rows)
			case "resize":
				sess.doResize(msg.Cols, msg.Rows)
			case "disconnect":
				sess.closeTerm()
				sess.sendStatus("disconnected")
			default:
				sess.sendError("unknown message type")
			}
		}
	}
}

func (s *wsSession) doAttach(name string, cols, rows int) {
	s.closeTerm()
	name = strings.TrimSpace(name)
	if name == "" {
		s.sendError("session name is required")
		return
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}

	control, err := client.Dial(s.srv.socketPath)
	if err != nil {
		s.sendError("termsvc: daemon unavailable")
		return
	}
	attachConn, err := control.Attach(context.Background(), name, cols, rows, 0)
	if err != nil {
		control.Close()
		s.sendError(err.Error())
		return
	}

	tc := &termConn{attach: attachConn, control: control, name: name}
	s.mu.Lock()
	s.term = tc
	s.mu.Unlock()

	s.sendStatus("connected")
	go s.pumpOutput(tc)
}

func (s *wsSession) pumpOutput(tc *termConn) {
	buf := make([]byte, 32<<10)
	out := tc.Output()
	for {
		n, err := out.Read(buf)
		if n > 0 {
			if werr := s.writeBinary(append([]byte(nil), buf[:n]...)); werr != nil {
				tc.Close()
				return
			}
		}
		if err != nil {
			s.mu.Lock()
			current := s.term == tc
			s.mu.Unlock()
			if current {
				s.sendStatus("disconnected")
				s.closeTermIfCurrent(tc)
			}
			return
		}
	}
}

func (s *wsSession) closeTermIfCurrent(tc *termConn) {
	s.mu.Lock()
	if s.term == tc {
		s.term = nil
	}
	s.mu.Unlock()
	tc.Close()
}

func (s *wsSession) forwardInput(data []byte) {
	s.mu.Lock()
	tc := s.term
	s.mu.Unlock()
	if tc != nil {
		_, _ = tc.Write(data)
	}
}

func (s *wsSession) doResize(cols, rows int) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	s.mu.Lock()
	tc := s.term
	s.mu.Unlock()
	if tc != nil {
		_ = tc.Resize(cols, rows)
	}
}

func (s *wsSession) closeTerm() {
	s.mu.Lock()
	tc := s.term
	s.term = nil
	s.mu.Unlock()
	if tc != nil {
		tc.Close()
	}
}

func (s *wsSession) sendStatus(state string) {
	msg := map[string]string{"type": "status", "state": state}
	b, _ := json.Marshal(msg)
	_ = s.writeText(b)
}

func (s *wsSession) sendError(message string) {
	msg := map[string]string{"type": "error", "message": message}
	b, _ := json.Marshal(msg)
	_ = s.writeText(b)
}

func (s *wsSession) writeText(data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteMessage(websocket.TextMessage, data)
}

func (s *wsSession) writeBinary(data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.conn.WriteMessage(websocket.BinaryMessage, data)
}

func checkStaticDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("termsvc: static_dir is not set")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("termsvc: static_dir %s: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("termsvc: static_dir %s is not a directory", dir)
	}
	return nil
}

func staticHandler(dir string) http.Handler {
	assets := onlyGet(noDirList(http.FileServer(http.Dir(dir))))
	index := filepath.Join(dir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			response.WriteError(w, http.StatusNotFound, "not found")
			return
		}
		if staticFileExists(dir, r.URL.Path) {
			assets.ServeHTTP(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			response.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		http.ServeFile(w, r, index)
	})
}

func staticFileExists(dir, urlPath string) bool {
	clean := path.Clean("/" + urlPath)
	if clean == "/" {
		clean = "/index.html"
	}
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(clean)))
	return err == nil && info.Mode().IsRegular()
}

func onlyGet(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			response.WriteError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func noDirList(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && len(r.URL.Path) > 0 && r.URL.Path[len(r.URL.Path)-1] == '/' {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
