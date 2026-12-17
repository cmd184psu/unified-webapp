// Package daemon implements the standalone terminal session daemon (termd).
// It owns sessions, speaks a JSON-line protocol over a unix socket, and
// performs a per-connection version handshake.
package daemon

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strings"
	"sync"

	"cmd184psu/unified-webapp/internal/termsvc/proto"

	"github.com/creack/pty"
)

// DefaultMaxSessions is the default session cap (FR7).
const DefaultMaxSessions = 64

// DefaultScrollbackLines is how many scrolled-off lines each session keeps for
// capture. The emulator default (10000 lines) let one session that prints
// without bound hold about 200 MB; 1000 lines bounds it near 20 MB.
const DefaultScrollbackLines = 1000

// ErrTooManySessions is returned when Create would exceed the daemon's
// configured session cap.
var ErrTooManySessions = errors.New("termsvc: too many sessions")

var errAttachHistory = errors.New("termsvc: attach history is not supported")

// Daemon owns the session table and the listening socket.
type Daemon struct {
	mu          sync.Mutex
	sessions    map[string]*Session
	starting    map[string]struct{}
	maxSessions int
	ringBytes   int
	path        string
	ln          net.Listener

	// HomesRoot is the directory a session's Spec.Home must resolve under.
	// Empty means the daemon has no homes root and refuses any Spec.Home.
	HomesRoot string
}

// New creates a Daemon listening on path, with a bounded session table and
// per-session ring buffer. Zero values use DefaultMaxSessions and
// DefaultRingSize.
func New(path string, maxSessions, ringBytes int) *Daemon {
	if maxSessions <= 0 {
		maxSessions = DefaultMaxSessions
	}
	if ringBytes <= 0 {
		ringBytes = DefaultRingSize
	}
	return &Daemon{
		sessions:    map[string]*Session{},
		starting:    map[string]struct{}{},
		maxSessions: maxSessions,
		ringBytes:   ringBytes,
		path:        path,
	}
}

// Listen creates the unix socket at path with mode 0600 and starts listening.
func (d *Daemon) Listen(path string) error {
	if path == "" {
		return errors.New("termsvc: socket path required")
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if err := os.Chmod(path, 0600); err != nil {
		ln.Close()
		return err
	}
	d.mu.Lock()
	d.path = path
	old := d.ln
	d.ln = ln
	d.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return nil
}

// Serve accepts connections until ctx is done or the listener closes.
func (d *Daemon) Serve(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	ln := d.ln
	d.mu.Unlock()
	if ln == nil {
		return errors.New("termsvc: not listening")
	}
	done := make(chan struct{})
	defer close(done)
	go closeListenerOnDone(ctx, ln, done)
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go d.handleConn(conn)
	}
}

func closeListenerOnDone(ctx context.Context, ln net.Listener, done <-chan struct{}) {
	select {
	case <-ctx.Done():
		_ = ln.Close()
	case <-done:
	}
}

// Close stops listening and kills all sessions.
func (d *Daemon) Close() error {
	d.mu.Lock()
	ln := d.ln
	d.ln = nil
	path := d.path
	sessions := make([]*Session, 0, len(d.sessions))
	for _, s := range d.sessions {
		sessions = append(sessions, s)
	}
	d.sessions = map[string]*Session{}
	d.mu.Unlock()
	if ln != nil {
		ln.Close()
	}
	for _, s := range sessions {
		_ = s.Kill()
	}
	if path != "" {
		os.Remove(path)
	}
	return nil
}

// --- Session operations ---------------------------------------------------

func (d *Daemon) session(name string) *Session {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessions[name]
}

func (d *Daemon) Create(spec proto.Spec) error {
	if !Valid(spec.Name) {
		return proto.ErrInvalidName
	}
	d.mu.Lock()
	if _, ok := d.sessions[spec.Name]; ok {
		d.mu.Unlock()
		return errors.New("termsvc: session already exists")
	}
	if _, ok := d.starting[spec.Name]; ok {
		d.mu.Unlock()
		return errors.New("termsvc: session already exists")
	}
	if d.maxSessions > 0 && len(d.sessions)+len(d.starting) >= d.maxSessions {
		d.mu.Unlock()
		return ErrTooManySessions
	}
	d.starting[spec.Name] = struct{}{}
	d.mu.Unlock()

	s, err := d.start(spec)
	if err != nil {
		d.mu.Lock()
		delete(d.starting, spec.Name)
		d.mu.Unlock()
		return err
	}

	d.mu.Lock()
	delete(d.starting, spec.Name)
	d.sessions[spec.Name] = s
	d.mu.Unlock()
	return nil
}

func (d *Daemon) List(prefix string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, 0, len(d.sessions))
	for name := range d.sessions {
		if prefix == "" || strings.HasPrefix(name, prefix) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

func (d *Daemon) Has(name string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.sessions[name]
	return ok, nil
}

func (d *Daemon) Dead(name string) (bool, error) {
	s := d.session(name)
	if s == nil {
		return false, proto.ErrNoSession
	}
	return s.Dead(), nil
}

func (d *Daemon) Tag(name, key string) (string, error) {
	s := d.session(name)
	if s == nil {
		return "", proto.ErrNoSession
	}
	return s.Tag(key), nil
}

func (d *Daemon) Kill(name string) error {
	d.mu.Lock()
	s := d.sessions[name]
	delete(d.sessions, name)
	d.mu.Unlock()
	if s == nil {
		return nil
	}
	return s.Kill()
}

func (d *Daemon) Resize(name string, cols, rows int) error {
	s := d.session(name)
	if s == nil {
		return proto.ErrNoSession
	}
	return resizeSession(s, cols, rows)
}

func resizeSession(s *Session, cols, rows int) error {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	s.mu.Lock()
	f := s.pty
	if s.VT != nil {
		s.VT.Resize(cols, rows)
	}
	s.mu.Unlock()
	if f == nil {
		return proto.ErrNoSession
	}
	return pty.Setsize(f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

func (d *Daemon) SendText(name, text string) error {
	s := d.session(name)
	if s == nil {
		return proto.ErrNoSession
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.typeText(text)
}

func (d *Daemon) SendKeys(name string, keys []string) error {
	s := d.session(name)
	if s == nil {
		return proto.ErrNoSession
	}
	for _, k := range keys {
		seq := Key(k)
		if seq == nil {
			return fmt.Errorf("termsvc: unknown key %q", k)
		}
		s.writeMu.Lock()
		s.settle()
		err := s.writePaced(seq)
		s.writeMu.Unlock()
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *Daemon) Capture(name string, history int) (string, error) {
	s := d.session(name)
	if s == nil {
		return "", proto.ErrNoSession
	}
	return s.Capture(history), nil
}

func (d *Daemon) Attach(name string, conn io.ReadWriteCloser, cols, rows, history int) error {
	if history != 0 {
		return errAttachHistory
	}
	s := d.session(name)
	if s == nil {
		return proto.ErrNoSession
	}
	if conn == nil {
		return errors.New("termsvc: nil attach client")
	}
	if cols > 0 && rows > 0 {
		if err := resizeSession(s, cols, rows); err != nil {
			return err
		}
	}
	return s.Attach(conn)
}

// URLs returns the URLs recently seen on the session's screen, oldest first, each with the
// time of the last scan that saw it. The tracker is the only source.
func (d *Daemon) URLs(name string) ([]DetectedURL, error) {
	s := d.session(name)
	if s == nil {
		return nil, proto.ErrNoSession
	}
	return s.URLs.URLs(), nil
}

// --- wire protocol ---

type rpcReq struct {
	Op      string     `json:"op"`
	Version int        `json:"version,omitempty"`
	Name    string     `json:"name,omitempty"`
	Prefix  string     `json:"prefix,omitempty"`
	Spec    proto.Spec `json:"spec,omitempty"`
	Text    string     `json:"text,omitempty"`
	Keys    []string   `json:"keys,omitempty"`
	History int        `json:"history,omitempty"`
	Cols    int        `json:"cols,omitempty"`
	Rows    int        `json:"rows,omitempty"`
	Key     string     `json:"key,omitempty"`
}

type rpcResp struct {
	OK          bool                         `json:"ok"`
	Error       string                       `json:"error,omitempty"`
	Sessions    []string                     `json:"sessions,omitempty"`
	Has         bool                         `json:"has"`
	Dead        bool                         `json:"dead"`
	Value       string                       `json:"value,omitempty"`
	Screen      string                       `json:"screen,omitempty"`
	URLs        []DetectedURL                `json:"urls,omitempty"`
	SessionURLs map[string][]DetectedURL     `json:"session_urls,omitempty"`
	SessionInfo map[string]proto.SessionInfo `json:"session_info,omitempty"`
}

func (d *Daemon) handleConn(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	defer w.Flush()

	// Handshake: first line must be a version announcement.
	line, err := r.ReadString('\n')
	if err != nil {
		return
	}
	line = strings.TrimSpace(line)
	var hs struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal([]byte(line), &hs); err != nil {
		writeJSON(w, map[string]string{"error": "bad handshake"})
		return
	}
	if hs.Version > proto.ProtocolVersion {
		writeJSON(w, map[string]string{"error": proto.ErrProtocolVersion.Error()})
		return
	}
	writeJSON(w, map[string]int{"version": proto.ProtocolVersion})
	w.Flush()

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var req rpcReq
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			writeJSON(w, rpcResp{OK: false, Error: err.Error()})
			w.Flush()
			continue
		}
		if req.Version > proto.ProtocolVersion {
			writeJSON(w, rpcResp{OK: false, Error: proto.ErrProtocolVersion.Error()})
			w.Flush()
			return
		}
		if req.Op == "attach" {
			if err := d.handleAttach(conn, w, req); err != nil {
				fmt.Fprintf(os.Stderr, "termsvc: attach %s: %v\n", req.Name, err)
			}
			return
		}
		writeJSON(w, d.dispatch(req))
		w.Flush()
	}
}

func (d *Daemon) dispatch(req rpcReq) rpcResp {
	switch req.Op {
	case "create":
		if err := d.Create(req.Spec); err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true}
	case "list":
		sessions, err := d.List(req.Prefix)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		sessionURLs := make(map[string][]DetectedURL, len(sessions))
		sessionInfo := make(map[string]proto.SessionInfo, len(sessions))
		for _, name := range sessions {
			if s := d.session(name); s != nil {
				sessionURLs[name] = s.URLs.URLs()
				sessionInfo[name] = s.Info()
			}
		}
		return rpcResp{OK: true, Sessions: sessions, SessionURLs: sessionURLs, SessionInfo: sessionInfo}
	case "has":
		has, err := d.Has(req.Name)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true, Has: has}
	case "dead":
		dead, err := d.Dead(req.Name)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true, Dead: dead}
	case "tag":
		value, err := d.Tag(req.Name, req.Key)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true, Value: value}
	case "kill":
		if err := d.Kill(req.Name); err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true}
	case "resize":
		if err := d.Resize(req.Name, req.Cols, req.Rows); err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true}
	case "send_text":
		if err := d.SendText(req.Name, req.Text); err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true}
	case "send_keys":
		if err := d.SendKeys(req.Name, req.Keys); err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true}
	case "capture":
		screen, err := d.Capture(req.Name, req.History)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true, Screen: screen}
	case "urls":
		urls, err := d.URLs(req.Name)
		if err != nil {
			return rpcResp{OK: false, Error: err.Error()}
		}
		return rpcResp{OK: true, URLs: urls}
	default:
		return rpcResp{OK: false, Error: "termsvc: unknown op " + req.Op}
	}
}

func (d *Daemon) handleAttach(conn net.Conn, w *bufio.Writer, req rpcReq) error {
	if req.History != 0 {
		writeJSON(w, rpcResp{OK: false, Error: errAttachHistory.Error()})
		w.Flush()
		return nil
	}
	s := d.session(req.Name)
	if s == nil {
		writeJSON(w, rpcResp{OK: false, Error: proto.ErrNoSession.Error()})
		w.Flush()
		return nil
	}
	if req.Cols > 0 && req.Rows > 0 {
		if err := resizeSession(s, req.Cols, req.Rows); err != nil {
			writeJSON(w, rpcResp{OK: false, Error: err.Error()})
			w.Flush()
			return nil
		}
	}
	header := proto.AttachHeader{Version: proto.ProtocolVersion, Name: req.Name, Cols: req.Cols, Rows: req.Rows, History: req.History}
	writeJSON(w, header)
	w.Flush()
	return s.Attach(conn)
}

func writeJSON(w io.Writer, v interface{}) {
	b, _ := json.Marshal(v)
	w.Write(b)
	w.Write([]byte("\n"))
}

// --- Client ---

// Client speaks the daemon protocol over a unix socket.
type Client struct {
	conn    net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
	mu      sync.Mutex
	version int
}

// Dial connects to the daemon socket and performs the handshake.
func Dial(path string) (*Client, error) {
	return DialVersion(path, proto.ProtocolVersion)
}

func DialVersion(path string, version int) (*Client, error) {
	conn, err := net.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, r: bufio.NewReader(conn), w: bufio.NewWriter(conn), version: version}
	writeJSON(c.w, map[string]int{"version": version})
	if err := c.w.Flush(); err != nil {
		conn.Close()
		return nil, err
	}

	line, err := c.r.ReadString('\n')
	if err != nil {
		conn.Close()
		return nil, err
	}
	var hs struct {
		Version int    `json:"version"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &hs); err != nil {
		conn.Close()
		return nil, err
	}
	if hs.Error != "" {
		conn.Close()
		return nil, protoError(hs.Error)
	}
	if version > hs.Version {
		conn.Close()
		return nil, proto.ErrProtocolVersion
	}
	return c, nil
}

func (c *Client) Close() error { return c.conn.Close() }

func protoError(msg string) error {
	switch msg {
	case proto.ErrNoSession.Error():
		return proto.ErrNoSession
	case proto.ErrProtocolVersion.Error():
		return proto.ErrProtocolVersion
	case proto.ErrInvalidName.Error():
		return proto.ErrInvalidName
	case errAttachHistory.Error():
		return errAttachHistory
	case ErrTooManySessions.Error():
		return ErrTooManySessions
	}
	return errors.New(msg)
}

func (c *Client) call(req rpcReq) (rpcResp, error) {
	req.Version = c.version
	c.mu.Lock()
	defer c.mu.Unlock()
	writeJSON(c.w, req)
	if err := c.w.Flush(); err != nil {
		return rpcResp{}, err
	}
	line, err := c.r.ReadString('\n')
	if err != nil {
		return rpcResp{}, err
	}
	var resp rpcResp
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &resp); err != nil {
		return rpcResp{}, err
	}
	if !resp.OK && resp.Error != "" {
		return resp, protoError(resp.Error)
	}
	return resp, nil
}

func (c *Client) Create(ctx context.Context, spec proto.Spec) error {
	_, err := c.call(rpcReq{Op: "create", Spec: spec})
	return err
}

func (c *Client) List(ctx context.Context, prefix string) ([]string, error) {
	resp, err := c.call(rpcReq{Op: "list", Prefix: prefix})
	if err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

// ListURLs returns, for each session whose name starts with prefix, its recent URLs.
func (c *Client) ListURLs(ctx context.Context, prefix string) (map[string][]DetectedURL, error) {
	resp, err := c.call(rpcReq{Op: "list", Prefix: prefix})
	if err != nil {
		return nil, err
	}
	return resp.SessionURLs, nil
}

func (c *Client) Has(ctx context.Context, name string) (bool, error) {
	resp, err := c.call(rpcReq{Op: "has", Name: name})
	if err != nil {
		return false, err
	}
	return resp.Has, nil
}

func (c *Client) Dead(ctx context.Context, name string) (bool, error) {
	resp, err := c.call(rpcReq{Op: "dead", Name: name})
	if err != nil {
		return false, err
	}
	return resp.Dead, nil
}

func (c *Client) Tag(ctx context.Context, name, key string) (string, error) {
	resp, err := c.call(rpcReq{Op: "tag", Name: name, Key: key})
	if err != nil {
		return "", err
	}
	return resp.Value, nil
}

func (c *Client) Kill(ctx context.Context, name string) error {
	_, err := c.call(rpcReq{Op: "kill", Name: name})
	return err
}

func (c *Client) Resize(ctx context.Context, name string, cols, rows int) error {
	_, err := c.call(rpcReq{Op: "resize", Name: name, Cols: cols, Rows: rows})
	return err
}

func (c *Client) SendText(ctx context.Context, name, text string) error {
	_, err := c.call(rpcReq{Op: "send_text", Name: name, Text: text})
	return err
}

func (c *Client) SendKeys(ctx context.Context, name string, keys []string) error {
	_, err := c.call(rpcReq{Op: "send_keys", Name: name, Keys: keys})
	return err
}

func (c *Client) Capture(ctx context.Context, name string, history int) (string, error) {
	resp, err := c.call(rpcReq{Op: "capture", Name: name, History: history})
	if err != nil {
		return "", err
	}
	return resp.Screen, nil
}

func (c *Client) URLs(ctx context.Context, name string) ([]DetectedURL, error) {
	resp, err := c.call(rpcReq{Op: "urls", Name: name})
	if err != nil {
		return nil, err
	}
	return resp.URLs, nil
}

// Attach switches the connection to streaming mode and returns it.
func (c *Client) Attach(ctx context.Context, name string, cols, rows, history int) (net.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	writeJSON(c.w, rpcReq{Op: "attach", Version: c.version, Name: name, Cols: cols, Rows: rows, History: history})
	if err := c.w.Flush(); err != nil {
		return nil, err
	}

	line, err := c.r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSpace(line)
	var resp rpcResp
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, protoError(resp.Error)
	}
	var header proto.AttachHeader
	if err := json.Unmarshal([]byte(line), &header); err != nil {
		return nil, err
	}
	if header.Version > proto.ProtocolVersion {
		return nil, proto.ErrProtocolVersion
	}
	// Return a buffered wrapper sharing the reader.
	return &bufferedConn{Conn: c.conn, r: c.r}, nil
}

// bufferedConn wraps a net.Conn with a bufio.Reader.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}

// start prepares the session's private home when the spec names one, then
// starts it. A Home without a configured homes root is refused with an error
// that says so, never run with the daemon's own HOME.
func (d *Daemon) start(spec proto.Spec) (*Session, error) {
	if spec.Home != "" {
		if d.HomesRoot == "" {
			return nil, fmt.Errorf("%w: the daemon has no homes root (start termd with -homes-root)", ErrHomeOutsideRoot)
		}
		var err error
		if spec, err = ApplyHome(spec, d.HomesRoot); err != nil {
			return nil, err
		}
	}
	return Start(spec, d.ringBytes)
}
