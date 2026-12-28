package coord

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Screens is what the watcher needs from AF-11's seat runner: the screen, the profile rules
// and the nudge (seat.Adapter implements it).
type Screens interface {
	Capture(ctx context.Context, session string, lines int) (string, error)
	Nudge(ctx context.Context, session string, prof seat.Profile) error
	ProfileNamed(ctx context.Context, name string) (seat.Profile, error)
	// SetModel claims the seat for an approved model family and reports the result.
	SetModel(ctx context.Context, session string, prof seat.Profile, family string) (seat.EnsureResult, error)
	// CurrentModel reads the banner and approved family from a capture only; it types nothing.
	CurrentModel(ctx context.Context, session string, prof seat.Profile) (banner, family string, err error)
}

// SeatState is what the watcher knows about one hand-run seat.
type SeatState struct {
	Callsign string    `json:"callsign"`
	Session  string    `json:"session"`
	Running  bool      `json:"running"`
	Since    time.Time `json:"since"` // the screen has looked the same since
	Halt     string    `json:"halt,omitempty"`
	Dead     bool      `json:"dead,omitempty"`
	Ready    bool      `json:"ready"`
	// LastNote is when the seat was last nudged or the owner told; LastAction says which.
	LastNote   time.Time `json:"last_note,omitempty"`
	LastAction string    `json:"last_action,omitempty"`
	hash       string
	nudgesSent int
}

// Watcher replaces seatwatch.sh: every minute it compares each seat's screen (without its
// profile's quiet lines) and, when it has stood still for IdleAfter at the input box, types the
// profile's nudge text (Enter, wait, Enter), never while a halt text shows. A dead session, a
// halt screen or a seat that may not be nudged notifies the owner instead.
type Watcher struct {
	Cfg     *Config
	Screens Screens
	Notify  func(ctx context.Context, text string)
	Now     func() time.Time
	// Busy reports whether agentflow has a stage or job running on the session.
	Busy func(session string) bool
	// Store, when set, resolves a seat from agentflow's seats table before the
	// coordinator's configured seats.
	Store *store.Store

	mu    sync.Mutex
	seats map[string]*SeatState
}

const defaultDeadText = `(?i)session.*(ended|expired|dead)|free session|disconnected`

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

// Seats is the watcher's view of every configured seat.
func (w *Watcher) Seats() []SeatState {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []SeatState
	for _, s := range w.Cfg.Seats {
		if st, ok := w.seats[s.Callsign]; ok {
			out = append(out, *st)
		} else {
			out = append(out, SeatState{Callsign: s.Callsign, Session: s.Session})
		}
	}
	return out
}

func (w *Watcher) profile(ctx context.Context, s Seat) seat.Profile {
	if s.Profile != "" {
		if p, err := w.Screens.ProfileNamed(ctx, s.Profile); err == nil {
			return p
		}
	}
	return DefaultSeatProfile()
}

// nudgeProfile is the profile with the reminder to type, naming the seat's queue file.
func (w *Watcher) nudgeProfile(prof seat.Profile, s Seat, sent int) seat.Profile {
	prof = seat.QueueNudge(prof, sent)
	prof.NudgeText = strings.ReplaceAll(prof.NudgeText, "{queue}", filepath.Join(w.Cfg.QueueDir, s.Callsign+".md"))
	return prof
}

// DefaultSeatProfile is seatwatch.sh's rules as a seat profile: the freebuff halt texts plus
// seatwatch's login and take-over screens, the box-drawn lines (ads, the input box) ignored,
// and the built-in queue reminder.
func DefaultSeatProfile() seat.Profile {
	p := seat.Freebuff()
	p.HaltTexts = append(p.HaltTexts, "take over", "Take over", "press enter to login", "log in to", "Log in to", "sign in", "Sign in")
	p.QuietLines = append(p.QuietLines, `[╭╮╰╯│]`, `^\s*$`)
	return p
}

// Pass looks at every seat once. dry decides without typing or notifying.
func (w *Watcher) Pass(ctx context.Context, dry bool) []Decision {
	dry = dry || w.Cfg.DryRun
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.seats == nil {
		w.seats = map[string]*SeatState{}
	}
	idle, renotify := w.Cfg.IdleAfter.or(10*time.Minute), w.Cfg.RenotifyAfter.or(30*time.Minute)
	dead := regexp.MustCompile(defaultDeadText)
	if w.Cfg.DeadText != "" {
		if re, err := regexp.Compile(w.Cfg.DeadText); err == nil {
			dead = re
		}
	}
	now := w.now()
	var out []Decision
	for _, s := range w.Cfg.Seats {
		if s.Session == "" {
			continue
		}
		st := w.seats[s.Callsign]
		if st == nil {
			st = &SeatState{Callsign: s.Callsign, Session: s.Session, Since: now}
			w.seats[s.Callsign] = st
		}
		screen, err := w.Screens.Capture(ctx, s.Session, 200)
		st.Running = err == nil
		if err != nil {
			continue // no session: the owner has not started it; nothing to watch
		}
		prof := w.profile(ctx, s)
		body := seat.StillView(prof, screen)
		sum := sha256.Sum256([]byte(body))
		if h := hex.EncodeToString(sum[:8]); h != st.hash {
			st.hash, st.Since, st.LastNote, st.LastAction = h, now, time.Time{}, ""
		}
		st.Halt = seat.Halted(prof, lastLines(screen, 12))
		st.Dead = seat.ProgramMatches(prof, screen, dead)
		st.Ready = len(s.Ready) == 0 || containsAny(screen, s.Ready)
		reason := ""
		switch {
		case st.Dead:
			reason = "session ended"
		case now.Sub(st.Since) >= idle:
			reason = "idle " + now.Sub(st.Since).Round(time.Minute).String()
		}
		if reason == "" || (!st.LastNote.IsZero() && now.Sub(st.LastNote) < renotify) {
			continue
		}
		busy := strings.Contains(screen, "working...")
		if s.Nudge && !st.Dead && st.Halt == "" && !busy && st.Ready {
			out = append(out, Decision{Kind: "nudge", Seat: s.Callsign, Detail: reason})
			if !dry {
				if err := w.Screens.Nudge(ctx, s.Session, w.nudgeProfile(prof, s, st.nudgesSent)); err != nil {
					if errors.Is(err, seat.ErrHalted) {
						st.Halt = "halt text"
					}
					out = append(out, Decision{Kind: "alert", Seat: s.Callsign, Detail: "nudge failed: " + err.Error()})
				} else {
					st.nudgesSent++
				}
			}
			st.LastNote, st.LastAction = now, "nudged"
			continue
		}
		why := reason
		if st.Halt != "" {
			why += "; the screen shows " + st.Halt
		}
		out = append(out, Decision{Kind: "notify", Seat: s.Callsign, Detail: why})
		if !dry && w.Notify != nil {
			w.Notify(ctx, s.Callsign+" needs a kick ("+why+")")
		}
		st.LastNote, st.LastAction = now, "notified"
	}
	return out
}

// NudgeNow nudges one seat at once (the API's button), unless a halt text shows.
func (w *Watcher) NudgeNow(ctx context.Context, callsign string) error {
	_, err := w.NudgeNowResult(ctx, callsign)
	return err
}

// NudgeNowResult nudges one seat and reports the delivery boundary. The
// terminal adapter can say whether the text was typed and whether Enter was
// submitted; other Screens implementations fall back to success or failure.
func (w *Watcher) NudgeNowResult(ctx context.Context, callsign string) (seat.NudgeResult, error) {
	s, ok := w.Cfg.seat(callsign)
	if !ok || s.Session == "" {
		return seat.NudgeResult{}, ErrUnknownSeat
	}
	w.mu.Lock()
	if w.seats == nil {
		w.seats = map[string]*SeatState{}
	}
	st := w.seats[callsign]
	if st == nil {
		st = &SeatState{Callsign: callsign, Session: s.Session, Since: w.now()}
		w.seats[callsign] = st
	}
	sent := st.nudgesSent
	w.mu.Unlock()
	prof := w.nudgeProfile(w.profile(ctx, s), s, sent)
	type detailedNudger interface {
		NudgeResult(context.Context, string, seat.Profile) (seat.NudgeResult, error)
	}
	var result seat.NudgeResult
	var err error
	if d, ok := w.Screens.(detailedNudger); ok {
		result, err = d.NudgeResult(ctx, s.Session, prof)
	} else {
		err = w.Screens.Nudge(ctx, s.Session, prof)
		result.Submitted = err == nil
		result.Typed = err == nil
	}
	if err != nil && !result.Typed {
		return result, err
	}
	w.mu.Lock()
	if st := w.seats[callsign]; st != nil {
		st.nudgesSent++
		st.LastNote, st.LastAction = w.now(), "nudged by hand"
	}
	w.mu.Unlock()
	return result, err
}

// ErrUnknownSeat: no configured seat has that callsign (or it has no session).
var ErrUnknownSeat = errors.New("coord: no such seat")

// ErrNoScreens: the watcher has no terminal screen access for the seat.
var ErrNoScreens = errors.New("coord: no seat terminal runner")

// ErrSeatBusy: the seat has a task in its queue file; it must not be flipped mid-stage (R6).
var ErrSeatBusy = errors.New("coord: the seat has a task in its queue file")

// ModelResult is what Watcher.SetModel did: the seat, the approved family, the banner after
// the flip, and the steps and attempts it took.
type ModelResult struct {
	Callsign string `json:"callsign"`
	Family   string `json:"family"`
	Banner   string `json:"banner"`
	Steps    int    `json:"steps"`
	Attempts int    `json:"attempts"`
}

// lookupSeat resolves callsign from agentflow's seats table first, then the coordinator's
// configured seats. managed reports a row from the seats table; backend is that seat's backend.
func (w *Watcher) lookupSeat(ctx context.Context, callsign string) (s Seat, backend string, managed bool) {
	if w.Store != nil {
		if st, err := w.Store.GetSeat(ctx, callsign); err == nil && strings.TrimSpace(st.Session) != "" {
			return Seat{Callsign: st.Callsign, Session: st.Session, Profile: st.Profile}, strings.TrimSpace(st.Backend), true
		}
	}
	if w.Cfg != nil {
		if s, ok := w.Cfg.seat(callsign); ok {
			return s, "", false
		}
	}
	return Seat{}, "", false
}

// Managed reports whether callsign is one of agentflow's own seats, from the seats table.
func (w *Watcher) Managed(ctx context.Context, callsign string) bool {
	_, _, managed := w.lookupSeat(ctx, callsign)
	return managed
}

// seatBusy reports whether the seat has a task: agentflow is running a stage or job on it, or
// its queue file holds a CURRENT TASK section.
func (w *Watcher) seatBusy(ctx context.Context, callsign string, s Seat, backend string, managed bool, prof seat.Profile) bool {
	if w.Busy != nil && w.Busy(s.Session) {
		return true
	}
	if managed && w.Store != nil {
		if backend != "" {
			if stages, err := w.Store.OpenStages(ctx); err == nil {
				for _, st := range stages {
					if strings.TrimSpace(st.Backend) == backend {
						return true
					}
				}
			}
		}
		if tasks, err := w.Store.ListSeatTasks(ctx, "fed", ""); err == nil {
			for _, t := range tasks {
				if strings.TrimSpace(t.FedTo) == callsign {
					return true
				}
			}
		}
		if rows, err := w.Store.ListJobRows(ctx, 1000); err == nil && backend != "" {
			for _, r := range rows {
				var job struct {
					Backend string `json:"backend"`
				}
				if r.State == "running" && json.Unmarshal(r.Body, &job) == nil && strings.TrimSpace(job.Backend) == backend {
					return true
				}
			}
		}
	}
	if strings.TrimSpace(prof.QueueFile) != "" {
		if b, err := os.ReadFile(prof.QueueFile); err == nil && strings.Contains(string(b), "## CURRENT TASK:") {
			return true
		}
	}
	if w.Cfg == nil || strings.TrimSpace(w.Cfg.QueueDir) == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(w.Cfg.QueueDir, callsign+".md"))
	return err == nil && strings.Contains(string(b), "## CURRENT TASK:")
}

// labelSeatBackend records family on the seat backend's model, so the backend carries the
// model family the seat was switched to.
func (w *Watcher) labelSeatBackend(ctx context.Context, backendName, model, family string) error {
	b, err := w.Store.GetBackend(ctx, backendName)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	idx := -1
	for i := range b.Models {
		if b.Models[i].Model == model {
			idx = i
			break
		}
	}
	if idx < 0 && len(b.Models) == 1 {
		idx = 0
	}
	if idx < 0 {
		return nil
	}
	b.Models[idx].Family = family
	if err := w.Store.AddFamily(ctx, "seat", family); err != nil && !errors.Is(err, store.ErrConflict) {
		return err
	}
	return w.Store.UpdateBackend(ctx, "seat", b)
}

// SetModel flips an idle seat to the approved model of family. It resolves the seat from
// agentflow's seats table first, then the coordinator's seat list (ErrUnknownSeat when there is
// none). It returns seat.ErrModelNotApproved when family is not approved, ErrSeatBusy while the
// seat has a stage, job or queue task (R6), and seat.ErrHalted when a halt text shows; nothing
// is typed then. A managed seat's backend gets the new model family label after a switch.
func (w *Watcher) SetModel(ctx context.Context, callsign, family string) (ModelResult, error) {
	s, backend, managed := w.lookupSeat(ctx, callsign)
	if s.Session == "" {
		return ModelResult{}, ErrUnknownSeat
	}
	if w.Screens == nil {
		return ModelResult{}, ErrNoScreens
	}
	prof := w.profile(ctx, s)
	approved := false
	for _, m := range seat.ApprovedModels(prof) {
		if m.Family == family && strings.TrimSpace(m.Entry) != "" {
			approved = true
			break
		}
	}
	if !approved {
		return ModelResult{}, seat.ErrModelNotApproved
	}
	if w.seatBusy(ctx, callsign, s, backend, managed, prof) {
		return ModelResult{}, ErrSeatBusy
	}
	res, err := w.Screens.SetModel(ctx, s.Session, prof, family)
	if err != nil {
		return ModelResult{}, err
	}
	if managed && w.Store != nil && backend != "" {
		if err := w.labelSeatBackend(ctx, backend, s.Profile, family); err != nil {
			return ModelResult{}, err
		}
	}
	return ModelResult{Callsign: callsign, Family: family, Banner: res.Banner, Steps: res.Steps, Attempts: res.Attempts}, nil
}

// CurrentModel reports the seat's banner and the approved family its entry names, from a
// capture only (it types nothing). It resolves the seat from agentflow's seats table first,
// then the coordinator's seat list. ErrUnknownSeat when there is no such seat or session.
func (w *Watcher) CurrentModel(ctx context.Context, callsign string) (banner, family string, err error) {
	s, _, _ := w.lookupSeat(ctx, callsign)
	if s.Session == "" {
		return "", "", ErrUnknownSeat
	}
	if w.Screens == nil {
		return "", "", ErrNoScreens
	}
	return w.Screens.CurrentModel(ctx, s.Session, w.profile(ctx, s))
}

func lastLines(s string, n int) string {
	var kept []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			kept = append(kept, l)
		}
	}
	if len(kept) > n {
		kept = kept[len(kept)-n:]
	}
	return strings.Join(kept, "\n")
}

func containsAny(s string, subs []string) bool {
	for _, x := range subs {
		if x != "" && strings.Contains(s, x) {
			return true
		}
	}
	return false
}
