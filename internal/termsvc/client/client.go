// Package client is the Go client for the termd unix socket.
package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// Re-exported sentinels.
var (
	ErrNoSession       = proto.ErrNoSession
	ErrProtocolVersion = proto.ErrProtocolVersion
	ErrInvalidName     = proto.ErrInvalidName
	// ErrTooManySessions belongs in proto beside the other sentinels; it is
	// defined here because proto.go is outside this task.
	ErrTooManySessions = errors.New("termsvc: too many sessions")
)

// DetectedURL is one URL found on a session's screen and the last time a scan saw it.
// The daemon defines the same wire shape; this type belongs in proto.
type DetectedURL struct {
	URL string    `json:"url"`
	At  time.Time `json:"at"`
}

// Spec is an alias for proto.Spec.
type Spec = proto.Spec

// AttachHeader is an alias for proto.AttachHeader.
type AttachHeader = proto.AttachHeader

// Client speaks the daemon protocol over a unix socket. The control connection
// stays usable after Attach because each Attach opens its own connection.
//
// After a call fails once its request has been written, the control connection
// is in an indeterminate state: the Client is marked broken, its connection is
// closed, and every later call returns the recorded error. The caller must
// Close the Client and dial a new one. Attach is not affected because it dials
// its own connection.
type Client struct {
	path    string
	conn    net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
	mu      sync.Mutex
	version int
	broken  error
}

// Dial connects to the daemon socket and performs the handshake.
func Dial(path string) (*Client, error) {
	return DialVersion(path, proto.ProtocolVersion)
}

// DialVersion connects with an explicit protocol version.
func DialVersion(path string, version int) (*Client, error) {
	conn, r, w, err := dialConn(context.Background(), path, version)
	if err != nil {
		return nil, err
	}
	return &Client{path: path, conn: conn, r: r, w: w, version: version}, nil
}

// Close closes the control connection.
func (c *Client) Close() error { return c.conn.Close() }

func protoError(msg string) error {
	switch msg {
	case proto.ErrNoSession.Error():
		return proto.ErrNoSession
	case proto.ErrProtocolVersion.Error():
		return proto.ErrProtocolVersion
	case proto.ErrInvalidName.Error():
		return proto.ErrInvalidName
	case ErrTooManySessions.Error():
		return ErrTooManySessions
	}
	return errors.New(msg)
}

func writeJSON(w io.Writer, v any) error {
	return json.NewEncoder(w).Encode(v)
}

// watchContext applies the context deadline/cancellation to conn and returns a
// cleanup that stops the watcher and clears the deadline.
func watchContext(ctx context.Context, conn net.Conn) func() {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
		close(stopped)
	})
	return func() {
		if !stop() {
			<-stopped
		}
		_ = conn.SetDeadline(time.Time{})
	}
}

// exchange writes one request line and decodes one reply line on conn.
func exchange(ctx context.Context, conn net.Conn, r *bufio.Reader, w *bufio.Writer, req, reply any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	cleanup := watchContext(ctx, conn)
	defer cleanup()
	if err := writeJSON(w, req); err != nil {
		return err
	}
	if err := w.Flush(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return err
	}
	line, err := r.ReadString('\n')
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return err
	}
	return json.Unmarshal([]byte(strings.TrimSpace(line)), reply)
}

func dialConn(ctx context.Context, path string, version int) (net.Conn, *bufio.Reader, *bufio.Writer, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return nil, nil, nil, err
	}
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	var hs handshakeResponse
	if err := exchange(ctx, conn, r, w, handshakeRequest{Version: version}, &hs); err != nil {
		conn.Close()
		return nil, nil, nil, err
	}
	if hs.Error != "" {
		conn.Close()
		return nil, nil, nil, protoError(hs.Error)
	}
	if version > hs.Version {
		conn.Close()
		return nil, nil, nil, ErrProtocolVersion
	}
	return conn, r, w, nil
}

// Wire request types embed the typed proto requests and add the op field the
// daemon dispatch expects.
type handshakeRequest struct {
	Version int `json:"version"`
}

type handshakeResponse struct {
	Version int    `json:"version"`
	Error   string `json:"error,omitempty"`
}

type createRequest struct {
	Op string `json:"op"`
	proto.CreateRequest
}

type listRequest struct {
	Op string `json:"op"`
	proto.ListRequest
}

type hasRequest struct {
	Op string `json:"op"`
	proto.HasRequest
}

type deadRequest struct {
	Op string `json:"op"`
	proto.DeadRequest
}

type tagRequest struct {
	Op string `json:"op"`
	proto.TagRequest
}

type killRequest struct {
	Op string `json:"op"`
	proto.KillRequest
}

type sendTextRequest struct {
	Op string `json:"op"`
	proto.SendTextRequest
}

type sendKeysRequest struct {
	Op string `json:"op"`
	proto.SendKeysRequest
}

type captureRequest struct {
	Op string `json:"op"`
	proto.CaptureRequest
}

type resizeRequest struct {
	Op string `json:"op"`
	proto.ResizeRequest
}

type attachRequest struct {
	Op string `json:"op"`
	proto.AttachRequest
}

type urlsRequest struct {
	Op string `json:"op"`
	proto.URLsRequest
}

// wireReply carries the common status fields and the typed proto replies. The
// URLs fields use DetectedURL because the daemon returns URLs with timestamps.
type wireReply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	proto.ListReply
	proto.HasReply
	proto.DeadReply
	proto.TagReply
	proto.CaptureReply
	URLs        []DetectedURL                `json:"urls,omitempty"`
	SessionURLs map[string][]DetectedURL     `json:"session_urls,omitempty"`
	SessionInfo map[string]proto.SessionInfo `json:"session_info,omitempty"`
}

type attachResponse struct {
	Error string `json:"error,omitempty"`
	proto.AttachHeader
}

func (c *Client) call(ctx context.Context, req any) (wireReply, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.broken != nil {
		return wireReply{}, c.broken
	}
	// Record whether the context was already failed before the request could be
	// written; such a failure does not corrupt the control connection.
	preCtxErr := error(nil)
	if ctx != nil {
		preCtxErr = ctx.Err()
	} else {
		ctx = context.Background()
	}
	var resp wireReply
	if err := exchange(ctx, c.conn, c.r, c.w, req, &resp); err != nil {
		// Only mark the client broken when the request may have been written.
		// A context that was already cancelled/expired returns before writing.
		if preCtxErr == nil {
			c.broken = err
			_ = c.conn.Close()
		}
		return wireReply{}, err
	}
	if resp.Error != "" {
		return resp, protoError(resp.Error)
	}
	if !resp.OK {
		return resp, errors.New("termsvc: daemon returned not-ok")
	}
	return resp, nil
}

func (c *Client) Create(ctx context.Context, spec proto.Spec) error {
	req := createRequest{Op: "create", CreateRequest: proto.CreateRequest{Version: c.version, Spec: spec}}
	_, err := c.call(ctx, req)
	return err
}

func (c *Client) List(ctx context.Context, prefix string) ([]string, error) {
	req := listRequest{Op: "list", ListRequest: proto.ListRequest{Version: c.version, Prefix: prefix}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

func (c *Client) ListURLs(ctx context.Context, prefix string) (map[string][]DetectedURL, error) {
	req := listRequest{Op: "list", ListRequest: proto.ListRequest{Version: c.version, Prefix: prefix}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.SessionURLs, nil
}

func (c *Client) ListInfo(ctx context.Context, prefix string) (map[string]proto.SessionInfo, error) {
	req := listRequest{Op: "list", ListRequest: proto.ListRequest{Version: c.version, Prefix: prefix}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.SessionInfo, nil
}

func (c *Client) Has(ctx context.Context, name string) (bool, error) {
	req := hasRequest{Op: "has", HasRequest: proto.HasRequest{Version: c.version, Name: name}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return false, err
	}
	return resp.Has, nil
}

func (c *Client) Dead(ctx context.Context, name string) (bool, error) {
	req := deadRequest{Op: "dead", DeadRequest: proto.DeadRequest{Version: c.version, Name: name}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return false, err
	}
	return resp.Dead, nil
}

func (c *Client) Tag(ctx context.Context, name, key string) (string, error) {
	req := tagRequest{Op: "tag", TagRequest: proto.TagRequest{Version: c.version, Name: name, Key: key}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return "", err
	}
	return resp.Value, nil
}

func (c *Client) Kill(ctx context.Context, name string) error {
	req := killRequest{Op: "kill", KillRequest: proto.KillRequest{Version: c.version, Name: name}}
	_, err := c.call(ctx, req)
	return err
}

func (c *Client) Resize(ctx context.Context, name string, cols, rows int) error {
	req := resizeRequest{Op: "resize", ResizeRequest: proto.ResizeRequest{Version: c.version, Name: name, Cols: cols, Rows: rows}}
	_, err := c.call(ctx, req)
	return err
}

func (c *Client) SendText(ctx context.Context, name, text string) error {
	req := sendTextRequest{Op: "send_text", SendTextRequest: proto.SendTextRequest{Version: c.version, Name: name, Text: text}}
	_, err := c.call(ctx, req)
	return err
}

func (c *Client) SendKeys(ctx context.Context, name string, keys []string) error {
	req := sendKeysRequest{Op: "send_keys", SendKeysRequest: proto.SendKeysRequest{Version: c.version, Name: name, Keys: keys}}
	_, err := c.call(ctx, req)
	return err
}

func (c *Client) Capture(ctx context.Context, name string, history int) (string, error) {
	req := captureRequest{Op: "capture", CaptureRequest: proto.CaptureRequest{Version: c.version, Name: name, History: history}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return "", err
	}
	return resp.Screen, nil
}

func (c *Client) URLs(ctx context.Context, name string) ([]DetectedURL, error) {
	req := urlsRequest{Op: "urls", URLsRequest: proto.URLsRequest{Version: c.version, Name: name}}
	resp, err := c.call(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.URLs, nil
}

// Attach opens a separate connection for the session, performs the handshake
// on it, and returns the streaming connection. The control connection remains
// open and usable. After an attach connection drops, calling Attach again by
// session name on the same Client reattaches and replays the session output.
func (c *Client) Attach(ctx context.Context, name string, cols, rows, history int) (net.Conn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	conn, r, w, err := dialConn(ctx, c.path, c.version)
	if err != nil {
		return nil, err
	}
	req := attachRequest{Op: "attach", AttachRequest: proto.AttachRequest{
		Version: c.version,
		Name:    name,
		Cols:    cols,
		Rows:    rows,
		History: history,
	}}
	var resp attachResponse
	if err := exchange(ctx, conn, r, w, req, &resp); err != nil {
		conn.Close()
		return nil, err
	}
	if resp.Error != "" {
		conn.Close()
		return nil, protoError(resp.Error)
	}
	if resp.Version == 0 {
		conn.Close()
		return nil, errors.New("termsvc: attach reply missing version")
	}
	if resp.Version > proto.ProtocolVersion {
		conn.Close()
		return nil, ErrProtocolVersion
	}
	return &bufferedConn{Conn: conn, r: r}, nil
}

// bufferedConn wraps a net.Conn with a bufio.Reader.
type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}
