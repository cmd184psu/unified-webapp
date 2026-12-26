// Package mux (termsvc backend): a Multiplexer built on the termsvc client.
package mux

import (
	"context"
	"errors"
	"fmt"
	"time"

	termsvcclient "cmd184psu/unified-webapp/internal/termsvc/client"
	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// Termsvc is the termsvc multiplexer: it speaks to a termd over its unix socket.
type Termsvc struct {
	// Socket is the path to the termd unix socket.
	Socket string
}

var _ Multiplexer = (*Termsvc)(nil)

// NewTermsvc wraps a termd socket path in a Termsvc multiplexer.
func NewTermsvc(socketPath string) *Termsvc {
	return &Termsvc{Socket: socketPath}
}

func invalidName(name string) error {
	return fmt.Errorf("mux: invalid session name %q", name)
}

func (m *Termsvc) translate(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, termsvcclient.ErrNoSession) {
		return ErrNoSession
	}
	return err
}

// dial opens one connection for the duration of a single call; the caller closes it.
// A failed call marks the client broken, so a connection is never reused.
func (m *Termsvc) dial() (*termsvcclient.Client, error) {
	if m.Socket == "" {
		return nil, errors.New("mux: termsvc socket path required")
	}
	return termsvcclient.Dial(m.Socket)
}

func (m *Termsvc) Create(ctx context.Context, s Spec) error {
	if !Valid(s.Name) {
		return invalidName(s.Name)
	}
	if len(s.Argv) == 0 {
		return fmt.Errorf("mux: session %s has no program", s.Name)
	}
	c, err := m.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	spec := proto.Spec{
		Name: s.Name,
		Dir:  s.Dir,
		Argv: s.Argv,
		Env:  s.Env,
		Home: s.Home,
		Tags: s.Tags,
	}
	return m.translate(c.Create(ctx, spec))
}

func (m *Termsvc) SendText(ctx context.Context, name, text string) error {
	if !Valid(name) {
		return invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	return m.translate(c.SendText(ctx, name, text))
}

func (m *Termsvc) SendKeys(ctx context.Context, name string, keys ...string) error {
	if !Valid(name) {
		return invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	return m.translate(c.SendKeys(ctx, name, keys))
}

func (m *Termsvc) Capture(ctx context.Context, name string, history int) (string, error) {
	if !Valid(name) {
		return "", invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return "", err
	}
	defer c.Close()
	screen, err := c.Capture(ctx, name, history)
	return screen, m.translate(err)
}

// redrawWait is how long a program gets to draw its screen after each change of its size. termd keeps two changes
// half a second apart.
const redrawWait = 700 * time.Millisecond

// The size a session gets when it is drawn again and the terminal service does not know its size, as services from
// before 2026-12-17 do not. It is large enough for a seat's whole screen; a window that opens sets its own size.
const (
	drawnCols = 160
	drawnRows = 45
)

// Redraw makes the session one line smaller and gives it its size back. A full-screen program draws everything again
// when its size changes, and only then.
func (m *Termsvc) Redraw(ctx context.Context, name string) error {
	if !Valid(name) {
		return invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	size, err := sizeOf(ctx, c, name)
	if err != nil {
		return m.translate(err)
	}
	// It must get its size back, also when nobody waits any more.
	ctx = context.WithoutCancel(ctx)
	for _, rows := range []int{size.Rows - 1, size.Rows} {
		if err := c.Resize(ctx, name, size.Cols, rows); err != nil {
			return m.translate(err)
		}
		time.Sleep(redrawWait)
	}
	return nil
}

// sizeOf is the session's size as the terminal service reports it, or the size for a service that reports none.
func sizeOf(ctx context.Context, c *termsvcclient.Client, name string) (proto.SessionInfo, error) {
	there, err := c.Has(ctx, name)
	if err != nil {
		return proto.SessionInfo{}, err
	}
	if !there {
		return proto.SessionInfo{}, ErrNoSession
	}
	all, err := c.ListInfo(ctx, name)
	if err != nil {
		return proto.SessionInfo{}, err
	}
	if size := all[name]; size.Rows >= 2 {
		return size, nil
	}
	return proto.SessionInfo{Cols: drawnCols, Rows: drawnRows}, nil
}

func (m *Termsvc) List(ctx context.Context, prefix string) ([]string, error) {
	c, err := m.dial()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	names, err := c.List(ctx, prefix)
	if err != nil {
		return nil, m.translate(err)
	}
	return names, nil
}

func (m *Termsvc) Has(ctx context.Context, name string) (bool, error) {
	if !Valid(name) {
		return false, invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return false, err
	}
	defer c.Close()
	ok, err := c.Has(ctx, name)
	if err != nil {
		return false, m.translate(err)
	}
	return ok, nil
}

func (m *Termsvc) Dead(ctx context.Context, name string) (bool, error) {
	if !Valid(name) {
		return false, invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return false, err
	}
	defer c.Close()
	dead, err := c.Dead(ctx, name)
	if err != nil {
		return false, m.translate(err)
	}
	return dead, nil
}

func (m *Termsvc) Tag(ctx context.Context, name, key string) (string, error) {
	if !Valid(name) {
		return "", invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return "", err
	}
	defer c.Close()
	val, err := c.Tag(ctx, name, key)
	if err != nil {
		return "", m.translate(err)
	}
	return val, nil
}

func (m *Termsvc) Kill(ctx context.Context, name string) error {
	if !Valid(name) {
		return invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return err
	}
	defer c.Close()
	err = m.translate(c.Kill(ctx, name))
	if errors.Is(err, ErrNoSession) {
		return nil
	}
	return err
}

func (m *Termsvc) AttachCommand(name string) string {
	return "termctl attach " + name
}

// URLs lists the URLs on the session's screen. The service joins a URL the screen wrapped over
// several lines, so what comes back is the whole link.
func (m *Termsvc) URLs(ctx context.Context, name string) ([]string, error) {
	if !Valid(name) {
		return nil, invalidName(name)
	}
	c, err := m.dial()
	if err != nil {
		return nil, err
	}
	defer c.Close()
	found, err := c.URLs(ctx, name)
	if err != nil {
		return nil, m.translate(err)
	}
	out := make([]string, 0, len(found))
	for _, u := range found {
		out = append(out, u.URL)
	}
	return out, nil
}
