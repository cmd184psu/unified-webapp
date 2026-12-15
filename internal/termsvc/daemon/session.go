package daemon

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"

	"cmd184psu/unified-webapp/internal/termsvc/proto"

	"github.com/creack/pty"
)

// Session is one terminal session backed by a PTY. Detaching or dropping an
// attached client never ends the session; only the child exiting or Kill does.
type Session struct {
	Name string
	Spec proto.Spec
	Ring *Ring

	mu      sync.Mutex
	tags    map[string]string
	dead    bool
	cmd     *exec.Cmd
	pty     *os.File
	writeMu sync.Mutex
	clients map[*attachClient]struct{}
}

type attachClient struct {
	mu    sync.Mutex
	w     io.Writer
	ready bool
}

// Start launches spec.Argv in a PTY with spec.Env as the whole environment and
// a ring buffer of ringBytes (zero uses DefaultRingSize).
func Start(spec proto.Spec, ringBytes int) (*Session, error) {
	if len(spec.Argv) == 0 {
		return nil, errors.New("termsvc: spec.argv is required")
	}
	if !Valid(spec.Name) {
		return nil, proto.ErrInvalidName
	}

	cmd := exec.Command(spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	cmd.Env = make([]string, len(spec.Env))
	copy(cmd.Env, spec.Env)

	cols, rows := uint16(spec.Cols), uint16(spec.Rows)
	if cols == 0 {
		cols = 80
	}
	if rows == 0 {
		rows = 24
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}

	tags := make(map[string]string, len(spec.Tags))
	for k, v := range spec.Tags {
		tags[k] = v
	}

	s := &Session{
		Name:    spec.Name,
		Spec:    spec,
		Ring:    NewRing(ringBytes),
		tags:    tags,
		cmd:     cmd,
		pty:     f,
		clients: map[*attachClient]struct{}{},
	}
	go s.readLoop()
	go s.waitLoop()
	return s, nil
}

// Dead reports whether the child process has exited or been killed.
func (s *Session) Dead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dead
}

// Tag returns the value stored under key, or "" when absent.
func (s *Session) Tag(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tags[key]
}

// Kill terminates the child process. It does not wait; waitLoop marks the
// session dead.
func (s *Session) Kill() error {
	s.mu.Lock()
	cmd := s.cmd
	dead := s.dead
	s.mu.Unlock()
	if dead || cmd == nil || cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

// Attach replays the ring buffer to client, then streams bytes both ways until
// client disconnects. The session stays alive after Attach returns.
func (s *Session) Attach(client io.ReadWriteCloser) error {
	if client == nil {
		return errors.New("termsvc: nil attach client")
	}
	c := &attachClient{w: client}

	// Hold s.mu across registration, the ring snapshot, the replay write, and
	// setting ready so readLoop cannot Append+broadcast in between.
	s.mu.Lock()
	s.clients[c] = struct{}{}
	replay := s.Ring.Read()

	c.mu.Lock()
	_, err := c.w.Write(replay)
	if err == nil {
		c.ready = true
	}
	c.mu.Unlock()

	if err != nil {
		delete(s.clients, c)
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()

	buf := make([]byte, 32<<10)
	for {
		n, readErr := client.Read(buf)
		if n > 0 {
			s.writeMu.Lock()
			_, writeErr := s.pty.Write(buf[:n])
			s.writeMu.Unlock()
			if writeErr != nil {
				s.detach(c)
				return writeErr
			}
		}
		if readErr != nil {
			s.detach(c)
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func (s *Session) detach(c *attachClient) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
}

func (s *Session) readLoop() {
	defer s.pty.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			s.mu.Lock()
			s.Ring.Append(chunk)
			clients := make([]*attachClient, 0, len(s.clients))
			for c := range s.clients {
				clients = append(clients, c)
			}
			for _, c := range clients {
				c.mu.Lock()
				if c.ready {
					if _, writeErr := c.w.Write(chunk); writeErr != nil {
						delete(s.clients, c)
					}
				}
				c.mu.Unlock()
			}
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop() {
	_ = s.cmd.Wait()
	s.mu.Lock()
	s.dead = true
	s.mu.Unlock()
}
