package daemon

import (
	"time"

	"github.com/creack/pty"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// resizeGap is the least time between two size changes of a session. A window that opens may make its terminal smaller
// and larger again at once. The program then notices only that its size is what it was and draws nothing, while the
// lowest lines are gone from the screen kept here. With time between the changes it draws its screen after each.
var resizeGap = 500 * time.Millisecond

// sizeChange is when a session last changed its size, and the size that waits for the gap to pass.
type sizeChange struct {
	last       time.Time
	cols, rows int
	waiting    bool
}

// resize gives the session a new size, at once or as soon as resizeGap has passed. Of several sizes that wait, the
// newest counts.
func (s *Session) resize(cols, rows int) error {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pty == nil {
		return proto.ErrNoSession
	}
	s.size.cols, s.size.rows = cols, rows
	if s.size.waiting {
		return nil
	}
	if wait := resizeGap - time.Since(s.size.last); wait > 0 {
		s.size.waiting = true
		time.AfterFunc(wait, s.resizeWaiting)
		return nil
	}
	return s.setSize()
}

func (s *Session) resizeWaiting() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.size.waiting = false
	if s.pty != nil && !s.dead {
		_ = s.setSize()
	}
}

// setSize changes the kept screen and the program's terminal together. The caller holds mu.
func (s *Session) setSize() error {
	cols, rows := s.size.cols, s.size.rows
	if s.VT != nil {
		if s.VT.Width() == cols && s.VT.Height() == rows {
			return nil
		}
		s.VT.Resize(cols, rows)
	}
	s.size.last = time.Now()
	return pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
