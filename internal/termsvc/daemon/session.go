package daemon

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/termsvc/proto"

	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
)

// Session is one terminal session backed by a PTY. Detaching or dropping an
// attached client never ends the session; only the child exiting or Kill does.
type Session struct {
	Name string
	Spec proto.Spec
	Ring *Ring
	VT   *vt.Emulator
	// URLs holds the URLs seen on the screen; scanURLs fills it once output goes quiet.
	URLs    *URLTracker
	Started time.Time

	mu          sync.Mutex
	tags        map[string]string
	dead        bool
	cmd         *exec.Cmd
	pty         *os.File
	writeMu     sync.Mutex
	lastWrite   time.Time // when the last write of SendText or SendKeys ended; guarded by writeMu
	clients     map[*attachClient]struct{}
	urlTimer    *time.Timer
	urlMaxTimer *time.Timer
	size        sizeChange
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
		VT:      newEmulator(int(cols), int(rows)),
		URLs:    NewURLTracker(0),
		Started: time.Now(),
		tags:    tags,
		cmd:     cmd,
		pty:     f,
		clients: map[*attachClient]struct{}{},
	}
	go s.readLoop()
	go s.replyLoop()
	go s.waitLoop()
	return s, nil
}

// Dead reports whether the child process has exited or been killed.
func (s *Session) Dead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dead
}

// Info returns the session's command, dead state, screen size and start time.
func (s *Session) Info() proto.SessionInfo {
	info := proto.SessionInfo{
		Command: s.Spec.Argv,
		Dead:    s.Dead(),
		Started: s.Started.UnixMilli(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VT != nil {
		info.Cols = s.VT.Width()
		info.Rows = s.VT.Height()
	}
	return info
}

// Tag returns the value stored under key, or "" when absent.
func (s *Session) Tag(key string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tags[key]
}

// Capture returns the visible screen plus up to history scrollback lines as
// plain text.
func (s *Session) Capture(history int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.VT == nil {
		return ""
	}
	var lines []string
	if history > 0 {
		sb := s.VT.Scrollback()
		if sb != nil {
			sbLines := sb.Lines()
			n := history
			if n > len(sbLines) {
				n = len(sbLines)
			}
			if n > 0 {
				tail := sbLines[len(sbLines)-n:]
				for _, l := range tail {
					lines = append(lines, strings.TrimRight(l.String(), "\r"))
				}
			}
		}
	}
	for _, rawLine := range strings.Split(s.VT.String(), "\n") {
		lines = append(lines, strings.TrimRight(rawLine, "\r"))
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// Kill terminates the child process. It does not wait; waitLoop marks the
// session dead.
func (s *Session) Kill() error {
	s.mu.Lock()
	cmd := s.cmd
	dead := s.dead
	s.stopURLTimersLocked()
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
	replay := stripQueries(s.Ring.Read())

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
		if input := stripFocusReports(buf[:n]); len(input) > 0 {
			s.writeMu.Lock()
			_, writeErr := s.pty.Write(input)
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
	// Ending the emulator ends replyLoop; the screen stays readable.
	defer s.VT.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := s.pty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			s.mu.Lock()
			s.Ring.Append(chunk)
			s.VT.Write(chunk)
			s.armURLTimersLocked()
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
			s.mu.Lock()
			s.stopURLTimersLocked()
			text, width := s.VT.String(), s.VT.Width()
			s.mu.Unlock()
			s.URLs.Observe(text, width, time.Now())
			return
		}
	}
}

// replyLoop carries what the emulator answers to a terminal query (colours, cursor position,
// device attributes) back to the program, as a real terminal does. The emulator writes those
// answers to a pipe that blocks until someone reads it; unread, its Write would hold the
// session lock for ever and freeze every capture, status and send. Answers queue on a
// bounded channel and are dropped when the program is not reading its input, so the emulator
// is never made to wait for the program. While a client is attached its own terminal (a
// browser's xterm, the user's terminal under termctl attach) answers the same queries; the
// emulator then stays quiet, or the program would get every answer twice and the second one
// would arrive as typed input.
func (s *Session) replyLoop() {
	replies := make(chan []byte, 64)
	go func() {
		for r := range replies {
			if s.hasClients() {
				continue
			}
			s.writeMu.Lock()
			_, _ = s.pty.Write(r)
			s.writeMu.Unlock()
		}
	}()
	defer close(replies)
	buf := make([]byte, 4<<10)
	for {
		n, err := s.VT.Read(buf)
		if n > 0 {
			select {
			case replies <- append([]byte(nil), buf[:n]...):
			default:
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) hasClients() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients) > 0
}

func (s *Session) waitLoop() {
	_ = s.cmd.Wait()
	s.mu.Lock()
	s.stopURLTimersLocked()
	s.dead = true
	s.mu.Unlock()
}

// urlQuiet is how long a session's output must stand still before its screen is scanned
// for URLs, so a URL still arriving in pieces is never recorded half way.
var urlQuiet = 150 * time.Millisecond

// urlMax is the longest a session may keep producing output before its screen is
// scanned for URLs, so continuous output cannot starve URL detection.
var urlMax = 1 * time.Second

// armURLTimersLocked schedules the quiet and (if not already pending) max scans.
// Caller must hold s.mu.
func (s *Session) armURLTimersLocked() {
	if s.urlTimer == nil {
		s.urlTimer = time.AfterFunc(urlQuiet, s.scanURLs)
	} else {
		s.urlTimer.Reset(urlQuiet)
	}
	if s.urlMaxTimer == nil {
		s.urlMaxTimer = time.AfterFunc(urlMax, s.scanURLs)
	}
}

// stopURLTimersLocked cancels any pending scans. Caller must hold s.mu.
func (s *Session) stopURLTimersLocked() {
	if s.urlTimer != nil {
		s.urlTimer.Stop()
		s.urlTimer = nil
	}
	if s.urlMaxTimer != nil {
		s.urlMaxTimer.Stop()
		s.urlMaxTimer = nil
	}
}

// scanURLs records the URLs on the screen. It reads the emulator and never writes to it or
// to the session's byte stream. It clears pending timers without re-arming; readLoop
// re-arms them when more output arrives.
func (s *Session) scanURLs() {
	s.mu.Lock()
	text, width := s.VT.String(), s.VT.Width()
	s.stopURLTimersLocked()
	s.mu.Unlock()
	s.URLs.Observe(text, width, time.Now())
}

// newEmulator is a screen emulator whose scrollback is capped at
// DefaultScrollbackLines.
func newEmulator(cols, rows int) *vt.Emulator {
	e := vt.NewEmulator(cols, rows)
	e.SetScrollbackSize(DefaultScrollbackLines)
	return e
}
