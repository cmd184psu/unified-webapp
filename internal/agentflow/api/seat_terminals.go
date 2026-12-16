// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/coord"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

// seatTerminalInfo is the metadata a terminal tab needs. The queue path is the
// registered path, or the service's <queue_dir>/<callsign>.md default. It is
// returned only to an authenticated owner/peer request, never as part of the
// terminal byte stream.
type seatTerminalInfo struct {
	Node             string `json:"node"`
	Callsign         string `json:"callsign"`
	Kind             string `json:"kind"`
	Provider         string `json:"provider"`
	DeclaredProvider string `json:"declared_provider,omitempty"`
	Session          string `json:"session,omitempty"`
	QueueFile        string `json:"queue_file,omitempty"`
	Terminal         bool   `json:"terminal"`
}

// terminalProcess is one live attach client. Closing it detaches the viewer; it
// never kills the registered tmux session.
type terminalProcess interface {
	io.Reader
	io.Writer
	Resize(cols, rows int) error
	Wait() error
	Close() error
}

// startSeatTerminal is a seam for tests; production attaches to the owner's
// registered local tmux target.
var startSeatTerminal = startTmuxTerminal

func (a *API) registerSeatTerminals(muxer muxer) {
	// The owner's node. The browser reaches the local route or the Mac proxy;
	// the peer routes are reached only with the paired key.
	muxer.HandleFunc("GET /api/seats/{callsign}/terminal/info", a.seatTerminalInfoLocal)
	muxer.HandleFunc("GET /api/seats/{callsign}/terminal", a.seatTerminalLocal)
	muxer.HandleFunc("GET /api/peer/seats/{callsign}/terminal/info", a.seatTerminalInfoPeer)
	muxer.HandleFunc("GET /api/peer/seats/{callsign}/terminal", a.seatTerminalPeer)

	// The Mac side. The browser gets a same-origin WebSocket; the Mac opens the
	// upstream WebSocket with the stored outbound key.
	muxer.HandleFunc("GET /api/peers/{name}/seats/{callsign}/terminal/info", a.seatTerminalInfoProxy)
	muxer.HandleFunc("GET /api/peers/{name}/seats/{callsign}/terminal", a.seatTerminalProxy)
}

func (a *API) seatTerminalInfoFor(callsign string) (seatTerminalInfo, error) {
	// A managed seat (including queue seats adopted into the store) takes
	// precedence over the hand-run coord registry.
	if sm := a.managedSeatManager(); sm != nil {
		if ms, err := sm.Get(context.Background(), callsign); err == nil {
			session := strings.TrimSpace(ms.Session)
			return seatTerminalInfo{
				Node:             ms.Node,
				Callsign:         ms.Callsign,
				Provider:         ms.Provider,
				DeclaredProvider: ms.Provider,
				Session:          ms.Session,
				Terminal:         mux.Valid(session),
			}, nil
		}
	}
	if a.deps.Coord == nil {
		return seatTerminalInfo{}, coord.ErrUnknownSeat
	}
	reg, found, err := a.deps.Coord.Seat(callsign)
	if err != nil {
		return seatTerminalInfo{}, err
	}
	if !found {
		return seatTerminalInfo{}, coord.ErrUnknownSeat
	}
	queue := reg.QueueFile
	if strings.TrimSpace(queue) == "" && a.deps.Coord.Cfg != nil {
		dir := strings.TrimRight(a.deps.Coord.Cfg.QueueDir, "/")
		if dir != "" {
			queue = filepath.Join(dir, reg.Callsign+".md")
		}
	}
	return seatTerminalInfo{
		Node:             a.nodeName(),
		Callsign:         reg.Callsign,
		Kind:             string(reg.Kind),
		Provider:         reg.Provider,
		DeclaredProvider: reg.Provider,
		Session:          reg.Where,
		QueueFile:        queue,
		Terminal:         reg.Kind != coord.KindGUI && mux.Valid(strings.TrimSpace(reg.Where)),
	}, nil
}

func writeSeatTerminalInfoErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, coord.ErrUnknownSeat):
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such seat"})
	case err != nil && err.Error() == "the coordinator module is off":
		writeJSON(w, http.StatusNotFound, errorBody{Error: err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "the seat metadata could not be read"})
	}
}

func (a *API) seatTerminalInfoLocal(w http.ResponseWriter, r *http.Request) {
	info, err := a.seatTerminalInfoFor(r.PathValue("callsign"))
	if err != nil {
		writeSeatTerminalInfoErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// seatTerminalLocal opens the browser's authenticated terminal. The registered
// target is resolved server-side; the browser never sends a session name.
func (a *API) seatTerminalLocal(w http.ResponseWriter, r *http.Request) {
	info, err := a.seatTerminalInfoFor(r.PathValue("callsign"))
	if err != nil {
		writeSeatTerminalInfoErr(w, err)
		return
	}
	if !info.Terminal {
		writeJSON(w, http.StatusConflict, errorBody{Error: "this seat has no terminal; use its existing controls"})
		return
	}
	a.serveSeatTerminal(w, r, info.Session)
}

// seatTerminalInfoPeer is the owning node's metadata route for the Mac.
func (a *API) seatTerminalInfoPeer(w http.ResponseWriter, r *http.Request) {
	if !a.seatTerminalPeerAuth(w, r) {
		return
	}
	a.seatTerminalInfoLocal(w, r)
}

// seatTerminalPeer is the owning node's authenticated terminal route. A browser
// never reaches it directly; the Mac proxy dials it with the paired key.
func (a *API) seatTerminalPeer(w http.ResponseWriter, r *http.Request) {
	if !a.seatTerminalPeerAuth(w, r) {
		return
	}
	info, err := a.seatTerminalInfoFor(r.PathValue("callsign"))
	if err != nil {
		writeSeatTerminalInfoErr(w, err)
		return
	}
	if !info.Terminal {
		writeJSON(w, http.StatusConflict, errorBody{Error: "this seat has no terminal"})
		return
	}
	a.serveSeatTerminal(w, r, info.Session)
}

func (a *API) seatTerminalPeerAuth(w http.ResponseWriter, r *http.Request) bool {
	if !a.peersEnabled() || a.deps.Store == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return false
	}
	if _, ok := a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r)); !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return false
	}
	return true
}

var seatTerminalUpgrader = websocket.Upgrader{
	ReadBufferSize:  32 << 10,
	WriteBufferSize: 32 << 10,
	CheckOrigin:     seatTerminalSameOrigin,
}

func seatTerminalSameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true // a paired Mac client and the Go tests do not send Origin
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

type seatTerminalSocket struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

func (s *seatTerminalSocket) write(mt int, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.WriteMessage(mt, data)
}

func (s *seatTerminalSocket) status(state, message string) {
	msg := map[string]string{"type": "status", "state": state}
	if message != "" {
		msg["message"] = message
	}
	b, _ := json.Marshal(msg)
	_ = s.write(websocket.TextMessage, b)
}

func (s *seatTerminalSocket) error(message string) {
	b, _ := json.Marshal(map[string]string{"type": "error", "message": message})
	_ = s.write(websocket.TextMessage, b)
}

func terminalSize(r *http.Request) (cols, rows int) {
	cols, rows = 80, 24
	if n, err := strconv.Atoi(r.URL.Query().Get("cols")); err == nil && n > 0 && n <= 1000 {
		cols = n
	}
	if n, err := strconv.Atoi(r.URL.Query().Get("rows")); err == nil && n > 0 && n <= 1000 {
		rows = n
	}
	return cols, rows
}

func (a *API) serveSeatTerminal(w http.ResponseWriter, r *http.Request, target string) {
	cols, rows := terminalSize(r)
	conn, err := seatTerminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	sock := &seatTerminalSocket{conn: conn}
	defer conn.Close()

	seatMux := ""
	if a.deps.Store != nil {
		if set, serr := a.deps.Store.GetSettings(r.Context()); serr == nil {
			seatMux = set.SeatMux
		}
	}
	proc, err := seatTerminalStarter(seatMux)(target, cols, rows)
	if err != nil {
		sock.error("the seat session could not be attached")
		return
	}
	defer proc.Close()
	sock.status("connected", "")

	go func() {
		_ = proc.Wait()
		sock.status("disconnected", "")
		_ = conn.Close()
	}()
	go func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := proc.Read(buf)
			if n > 0 {
				if werr := sock.write(websocket.BinaryMessage, append([]byte(nil), buf[:n]...)); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		switch mt {
		case websocket.BinaryMessage:
			if _, err := proc.Write(data); err != nil {
				return
			}
		case websocket.TextMessage:
			var msg struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "resize":
				if msg.Cols > 0 && msg.Cols <= 1000 && msg.Rows > 0 && msg.Rows <= 1000 {
					_ = proc.Resize(msg.Cols, msg.Rows)
				}
			case "disconnect":
				return
			}
		}
	}
}

// --- Mac proxy -----------------------------------------------------------------

func (a *API) seatTerminalPeerProxy(w http.ResponseWriter, r *http.Request) (store.Peer, string, *peerclient.Client, bool) {
	if !a.peersEnabled() || a.deps.Store == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return store.Peer{}, "", nil, false
	}
	name := r.PathValue("name")
	p, err := a.deps.Store.GetPeer(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "no such peer"})
		return store.Peer{}, "", nil, false
	}
	if !p.Enabled {
		writeJSON(w, http.StatusConflict, errorBody{Error: "the peer is disabled"})
		return store.Peer{}, "", nil, false
	}
	key, err := a.readPeerKey(name)
	if err != nil || key == "" {
		writeJSON(w, http.StatusConflict, errorBody{Error: "the peer has no outbound key"})
		return store.Peer{}, "", nil, false
	}
	return p, key, &peerclient.Client{Peer: p.Name, Timeout: 15 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}, true
}

func (a *API) seatTerminalInfoProxy(w http.ResponseWriter, r *http.Request) {
	p, key, client, ok := a.seatTerminalPeerProxy(w, r)
	if !ok {
		return
	}
	suffix := "/api/peer/seats/" + url.PathEscape(r.PathValue("callsign")) + "/terminal/info"
	var out seatTerminalInfo
	if err := client.Do(r.Context(), http.MethodGet, strings.TrimRight(p.BaseURL, "/")+suffix, key, p.HostHeader, nil, &out); err != nil {
		writeSeatTerminalProxyErr(w, err)
		return
	}
	out.Node = p.Name
	writeJSON(w, http.StatusOK, out)
}

func (a *API) seatTerminalProxy(w http.ResponseWriter, r *http.Request) {
	p, key, _, ok := a.seatTerminalPeerProxy(w, r)
	if !ok {
		return
	}
	upstream, err := a.dialSeatTerminalPeer(r.Context(), p, key, r.PathValue("callsign"), r.URL.RawQuery)
	if err != nil {
		writeSeatTerminalProxyErr(w, err)
		return
	}
	defer upstream.Close()

	browser, err := seatTerminalUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer browser.Close()

	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			mt, data, err := upstream.ReadMessage()
			if err != nil {
				return
			}
			if err := browser.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		for {
			mt, data, err := browser.ReadMessage()
			if err != nil {
				return
			}
			if err := upstream.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}()
	<-done
}

func (a *API) dialSeatTerminalPeer(ctx context.Context, p store.Peer, key, callsign, rawQuery string) (*websocket.Conn, error) {
	base, err := url.Parse(p.BaseURL)
	if err != nil {
		return nil, err
	}
	switch base.Scheme {
	case "https":
		base.Scheme = "wss"
	default:
		base.Scheme = "ws"
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/api/peer/seats/" + url.PathEscape(callsign) + "/terminal"
	base.RawQuery = rawQuery
	header := http.Header{}
	header.Set("Authorization", "Bearer "+key)
	if p.HostHeader != "" {
		header.Set("Host", p.HostHeader)
	}
	d := websocket.Dialer{
		HandshakeTimeout: 15 * time.Second,
		TLSClientConfig:  nil,
	}
	if p.InsecureSkipVerify {
		d.TLSClientConfig = insecureTLSConfig()
	}
	conn, _, err := d.DialContext(ctx, base.String(), header)
	return conn, err
}

func insecureTLSConfig() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true}
}

func writeSeatTerminalProxyErr(w http.ResponseWriter, err error) {
	var he *peerclient.HTTPError
	if errors.As(err, &he) {
		writeJSON(w, he.StatusCode, errorBody{Error: "the owning node refused the terminal"})
		return
	}
	writeJSON(w, http.StatusBadGateway, errorBody{Error: "the peer is offline or did not answer"})
}

// --- local tmux PTY ------------------------------------------------------------

type ptyTerminal struct {
	file *os.File
	cmd  *exec.Cmd
	once sync.Once
}

func (p *ptyTerminal) Read(b []byte) (int, error)  { return p.file.Read(b) }
func (p *ptyTerminal) Write(b []byte) (int, error) { return p.file.Write(b) }

func (p *ptyTerminal) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	return pty.Setsize(p.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

func (p *ptyTerminal) Wait() error { return p.cmd.Wait() }

func (p *ptyTerminal) Close() error {
	p.once.Do(func() {
		_ = p.file.Close()
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	})
	return nil
}

func startTmuxTerminal(target string, cols, rows int) (terminalProcess, error) {
	if !mux.Valid(target) {
		return nil, errors.New("invalid tmux target")
	}
	bin := "tmux"
	if p, err := exec.LookPath("tmux"); err == nil {
		bin = p
	} else {
		for _, p := range []string{"/opt/homebrew/bin/tmux", "/usr/local/bin/tmux", "/usr/bin/tmux"} {
			if _, err := exec.LookPath(p); err == nil {
				bin = p
				break
			}
		}
	}
	cmd := exec.Command(bin, "attach-session", "-t", "="+target)
	env := make([]string, 0, len(os.Environ())+2)
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "TMUX=") || strings.HasPrefix(e, "TMUX_PANE=") {
			continue
		}
		env = append(env, e)
	}
	env = append(env, "TERM=xterm-256color", "COLORTERM=truecolor")
	cmd.Env = env
	ws := &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
	f, err := pty.StartWithSize(cmd, ws)
	if err != nil {
		return nil, err
	}
	return &ptyTerminal{file: f, cmd: cmd}, nil
}
