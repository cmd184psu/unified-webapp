package api

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// SeatLogin is where a seat's sign-in stands: "waiting" (the URL to open is in URL), "signed_in"
// (Email says as whom), "in_use" (Node uses that account already, so the seats here are closed), "failed" (the login program ended without signing in) or "none" (no
// login is in progress).
type SeatLogin struct {
	State string `json:"state"`
	URL   string `json:"url,omitempty"`
	Email string `json:"email,omitempty"`
	Node  string `json:"node,omitempty"`
}

// loginSession is the name of the terminal session that runs a seat's login.
func loginSession(callsign string) string { return "login-" + mux.Clean(callsign) }

// isFreebuffSeat says the seat runs the Freebuff program, the only one with a login of this kind.
func isFreebuffSeat(s store.Seat) bool {
	if strings.EqualFold(strings.TrimSpace(s.Provider), "freebuff") {
		return true
	}
	return len(s.Command) > 0 && filepath.Base(s.Command[0]) == "freebuff"
}

// isGrokSeat says the seat runs the Grok program.
func isGrokSeat(s store.Seat) bool {
	if strings.EqualFold(strings.TrimSpace(s.Provider), "grok") {
		return true
	}
	return len(s.Command) > 0 && filepath.Base(s.Command[0]) == "grok"
}

// isTerminalSeat says the seat runs a program whose seats share a home.
func isTerminalSeat(s store.Seat) bool { return isFreebuffSeat(s) || isGrokSeat(s) }

// Login signs a Freebuff seat in. It runs the program's own login command in the seat's home
// (its profile's home, shared with other seats of the same account, or its callsign) in a
// terminal session of its own, and
// hands back the URL the program prints for the person to open. With poll set it only reports on
// a login already in progress: "signed_in" once the program says so (the session is then ended),
// and never starts one. The program is the one that stores the token; AgentFlow reads the URL
// from the screen and the email from the login file, nothing more.
func (m *SeatManager) Login(ctx context.Context, callsign string, poll bool) (SeatLogin, error) {
	if m.Store == nil {
		return SeatLogin{}, fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return SeatLogin{}, err
	}
	if !isFreebuffSeat(s) && !isGrokSeat(s) {
		return SeatLogin{}, store.Invalid("provider", fmt.Sprintf("a login is for Freebuff or Grok seats; seat %s runs %q", s.Callsign, s.Provider))
	}
	mx, err := m.mux(ctx)
	if err != nil {
		return SeatLogin{}, err
	}
	name := loginSession(s.Callsign)
	exists, _ := mx.Has(ctx, name)
	if !exists {
		if poll {
			return SeatLogin{State: "none"}, nil
		}
		if len(s.Command) == 0 {
			return SeatLogin{}, store.Invalid("command", "no launch command")
		}
		argv := append(append([]string{}, s.Command...), "login")
		if err := mx.Create(ctx, mux.Spec{Name: name, Dir: s.Workdir, Argv: argv, Env: m.allowlistedEnv(), Home: m.homeFor(ctx, s.Callsign)}); err != nil {
			return SeatLogin{}, err
		}
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		screen, _ := mx.Capture(ctx, name, 50)
		if strings.Contains(screen, "Logged in as") {
			_ = mx.Kill(ctx, name)
			return m.signedIn(ctx, s.Callsign)
		}
		if dead, _ := mx.Dead(ctx, name); dead {
			_ = mx.Kill(ctx, name)
			return SeatLogin{State: "failed"}, nil
		}
		if u, ok := mx.(mux.URLer); ok {
			if urls, _ := u.URLs(ctx, name); len(urls) > 0 {
				return SeatLogin{State: "waiting", URL: urls[0]}, nil
			}
		}
		if poll || time.Now().After(deadline) || ctx.Err() != nil {
			return SeatLogin{State: "waiting"}, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
}
