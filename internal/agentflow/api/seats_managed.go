package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/runner/mux"
	"cmd184psu/unified-webapp/internal/agentflow/runner/seat"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type SeatManager struct {
	Store   *store.Store
	Mux     func(ctx context.Context) (mux.Multiplexer, error)
	Clock   func() time.Time
	Backoff time.Duration
	Actor   string

	// SyncLanes registers the lanes of backends the manager creates, so a new
	// seat is usable without a restart (UNIFIED-136). Nil skips it.
	SyncLanes func(ctx context.Context) error

	// QueueDir holds the queue files of new seats. Empty keeps the old empty-profile behaviour.
	QueueDir string

	// PeerKeyFunc returns the outbound peer key for a paired peer, used to read
	// that peer's seat list. Nil disables peer checks. It may be
	// func(string) (string, error), func(context.Context, string) (string, error),
	// func(string) string, or func(context.Context, string) string.
	PeerKeyFunc any
}

type ManagedSeat struct {
	store.Seat
	State          string `json:"state"`
	Status         string `json:"status"`
	NeedsAttention bool   `json:"needs_attention"`
	Terminal       string `json:"terminal"`
	TerminalLink   string `json:"terminal_link"`
	TerminalURL    string `json:"terminal_url"`
	Attach         string `json:"attach"`
	CurrentStage   int64  `json:"current_stage,omitempty"`
	Current        string `json:"current,omitempty"`
	Task           string `json:"task,omitempty"`
	Stage          int64  `json:"stage,omitempty"`
	Effort         int64  `json:"effort,omitempty"`
	Role           string `json:"role,omitempty"`
	Started        int64  `json:"started,omitempty"`
	// AccountEmail and AccountName say who the seat is signed in as, read from the login file in
	// the seat's home; empty when that home has no login. The token is never read.
	AccountEmail string `json:"account_email"`
	AccountName  string `json:"account_name"`
}

func (m *SeatManager) clock() time.Time {
	if m.Clock != nil {
		return m.Clock()
	}
	return time.Now()
}

func (m *SeatManager) actor() string {
	if strings.TrimSpace(m.Actor) != "" {
		return m.Actor
	}
	return "system"
}

func (m *SeatManager) nodeDefault(node string) string {
	node = strings.TrimSpace(node)
	if node == "" {
		return "local"
	}
	return node
}

func (m *SeatManager) mux(ctx context.Context) (mux.Multiplexer, error) {
	if m.Mux == nil {
		return nil, fmt.Errorf("no multiplexer configured")
	}
	return m.Mux(ctx)
}

func (m *SeatManager) profileFor(ctx context.Context, name string) seat.Profile {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "freebuff"
	}
	if m.Store == nil {
		if name == "freebuff" {
			return seat.Freebuff()
		}
		return seat.Profile{}
	}
	set, err := m.Store.GetSettings(ctx)
	if err == nil && set.SeatProfiles != "" {
		var raw map[string]json.RawMessage
		if json.Unmarshal([]byte(set.SeatProfiles), &raw) == nil {
			if r, ok := raw[name]; ok {
				var p seat.Profile
				if json.Unmarshal(r, &p) == nil {
					if p.TmuxSession != "" {
						return p
					}
					if len(p.Command) == 0 && name == "freebuff" {
						base := seat.Freebuff()
						_ = json.Unmarshal(r, &base)
						return base
					}
					return p
				}
			}
		}
	}
	if name == "freebuff" {
		return seat.Freebuff()
	}
	return seat.Profile{}
}

// homeNameValid reports whether h is one safe path component: letters, digits, dash,
// underscore and dot only, with no slash and no "..".
func homeNameValid(h string) bool {
	if h == "" || h == "." || h == ".." || len(h) > 200 || strings.Contains(h, "..") {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

// homeFor is the seat's home directory name: its profile's home when set and safe, its
// callsign otherwise. Several seats may name the same home to share one login.
func (m *SeatManager) homeFor(ctx context.Context, callsign string) string {
	callsign = strings.TrimSpace(callsign)
	if m.Store != nil && callsign != "" {
		if s, err := m.Store.GetSeat(ctx, callsign); err == nil {
			if h := strings.TrimSpace(m.profileFor(ctx, s.Profile).Home); homeNameValid(h) {
				return h
			}
		}
	}
	return callsign
}

func seatHaltText(prof seat.Profile, screen string) string {
	for _, t := range prof.HaltTexts {
		if t != "" && strings.Contains(screen, t) {
			return t
		}
	}
	return ""
}

func (m *SeatManager) seatState(ctx context.Context, s store.Seat, mx mux.Multiplexer) ManagedSeat {
	ms := ManagedSeat{Seat: s}
	ms.AccountEmail, ms.AccountName = m.seatAccount(ctx, s.Callsign)
	desired := strings.TrimSpace(s.DesiredState)
	if desired == "" {
		desired = "stopped"
	}
	session := strings.TrimSpace(s.Session)
	exists := false
	if mx != nil && session != "" {
		if ok, err := mx.Has(ctx, session); err == nil {
			exists = ok
		}
	}
	switch desired {
	case "running":
		if !exists {
			ms.State = "stopped"
			ms.Status = ms.State
			ms.NeedsAttention = false
		} else {
			ms.State = "running"
			ms.Status = ms.State
			if mx != nil {
				// The session's screen may not be populated the instant the
				// process starts; retry briefly so a login/halt prompt is not
				// missed.
				var screen string
				var err error
				for attempt := 0; attempt < 10; attempt++ {
					screen, err = mx.Capture(ctx, session, 200)
					if err != nil {
						break
					}
					prof := m.profileFor(ctx, s.Profile)
					if seatHaltText(prof, screen) != "" {
						break
					}
					if strings.TrimSpace(screen) != "" {
						break
					}
					time.Sleep(10 * time.Millisecond)
				}
				if err == nil {
					prof := m.profileFor(ctx, s.Profile)
					if seatHaltText(prof, screen) != "" {
						ms.State = "needs_attention"
						ms.Status = ms.State
						ms.NeedsAttention = true
					}
				}
			}
		}
	case "stopped":
		ms.State = "stopped"
		ms.Status = ms.State
	default:
		ms.State = desired
		ms.Status = desired
	}
	if mx != nil && session != "" {
		ms.Terminal = mx.AttachCommand(session)
	} else {
		ms.Terminal = "tmux attach -t " + session
	}
	ms.TerminalLink = ms.Terminal
	ms.TerminalURL = ms.Terminal
	ms.Attach = ms.Terminal
	if m.Store != nil {
		stageID, task, effort, role, started := m.currentSeatStage(ctx, s)
		ms.CurrentStage = stageID
		ms.Stage = stageID
		if task != "" {
			ms.Current = task
			ms.Task = task
		}
		ms.Effort = effort
		ms.Role = role
		ms.Started = started
		// A seat whose backend/model is resting reports it on the Seats page.
		if rests, err := m.Store.SeatRests(ctx); err == nil {
			nowMs := m.clock().UnixMilli()
			for _, r := range rests {
				if strings.TrimSpace(r.Backend) == strings.TrimSpace(s.Backend) &&
					strings.TrimSpace(r.Model) == strings.TrimSpace(s.Profile) {
					if r.Until > nowMs {
						ms.State = fmt.Sprintf("resting, strike %d", r.Strike)
						ms.Status = ms.State
						ms.NeedsAttention = false
					}
					break
				}
			}
		}
	}
	return ms
}

func (m *SeatManager) currentSeatStage(ctx context.Context, s store.Seat) (int64, string, int64, string, int64) {
	if m.Store == nil {
		return 0, "", 0, "", 0
	}
	// Open stage on the seat's backend takes precedence.
	if backend := strings.TrimSpace(s.Backend); backend != "" {
		if stages, err := m.Store.OpenStages(ctx); err == nil {
			for _, st := range stages {
				if st.State == "done" {
					continue
				}
				if strings.TrimSpace(st.Backend) != backend {
					continue
				}
				task := ""
				if st.Attempt != 0 {
					if att, err := m.Store.GetAttempt(ctx, st.Attempt); err == nil {
						if t, err := m.Store.GetTask(ctx, att.Task); err == nil {
							task = strings.TrimSpace(t.Key)
						}
					}
				}
				if task == "" && st.Effort != 0 {
					task = fmt.Sprintf("effort %d", st.Effort)
				}
				if task == "" {
					task = strings.TrimSpace(st.Role)
				}
				return st.ID, task, st.Effort, strings.TrimSpace(st.Role), st.Started
			}
		}
	}
	// Otherwise a fed seat task names this seat.
	if tasks, err := m.Store.ListSeatTasks(ctx, "fed", ""); err == nil {
		for _, t := range tasks {
			if strings.TrimSpace(t.FedTo) != strings.TrimSpace(s.Callsign) {
				continue
			}
			return t.ID, strings.TrimSpace(t.Title), 0, "", 0
		}
	}
	return 0, "", 0, "", 0
}

func (m *SeatManager) Create(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	node := "local"
	var s store.Seat
	for _, a := range args {
		switch v := a.(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				node = strings.TrimSpace(v)
			}
		case store.Seat:
			s = v
		}
	}
	node = m.nodeDefault(node)
	s.Node = node
	if strings.TrimSpace(s.Provider) == "" {
		s.Provider = "freebuff"
	}
	if strings.TrimSpace(s.Profile) == "" {
		s.Profile = s.Callsign
	}
	if strings.TrimSpace(s.Backend) == "" {
		s.Backend = s.Callsign
	}
	if strings.TrimSpace(s.Workdir) == "" {
		s.Workdir = "/"
	}
	if strings.TrimSpace(s.Session) == "" {
		s.Session = s.Callsign
	}
	if len(s.Command) == 0 {
		s.Command = []string{}
		if strings.TrimSpace(s.Provider) == "freebuff" {
			s.Command = []string{"freebuff"}
		}
	}
	if strings.TrimSpace(s.DesiredState) == "" {
		s.DesiredState = "stopped"
	}
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	backend := store.Backend{
		Name:    s.Backend,
		APIType: "freebuff_seat",
		Slots:   1,
		Models:  []store.BackendModel{{Model: s.Profile}},
	}
	_ = m.Store.CreateBackend(ctx, m.actor(), backend)
	if m.SyncLanes != nil {
		_ = m.SyncLanes(ctx)
	}
	m.ensureProfile(ctx, s.Profile, s.Session, s.Callsign)
	if err := m.Store.CreateSeat(ctx, m.actor(), s); err != nil {
		return ManagedSeat{}, err
	}
	got, err := m.Store.GetSeat(ctx, s.Callsign)
	if err != nil {
		got = s
	}
	mx, _ := m.mux(ctx)
	if strings.TrimSpace(got.DesiredState) == "running" && mx != nil {
		_ = m.startSession(ctx, got, mx)
	}
	return m.seatState(ctx, got, mx), nil
}

func (m *SeatManager) ensureProfile(ctx context.Context, name, session, callsign string) {
	if m.Store == nil {
		return
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	profiles := map[string]json.RawMessage{}
	if strings.TrimSpace(set.SeatProfiles) != "" {
		_ = json.Unmarshal([]byte(set.SeatProfiles), &profiles)
	}
	if _, ok := profiles[name]; !ok {
		if m.QueueDir == "" {
			profiles[name] = json.RawMessage(`{}`)
		} else {
			_ = os.MkdirAll(m.QueueDir, 0o700)
			b, err := json.Marshal(defaultQueueProfile(session, filepath.Join(m.QueueDir, callsign+".md")))
			if err != nil {
				return
			}
			profiles[name] = b
		}
	}
	b, err := json.Marshal(profiles)
	if err != nil {
		return
	}
	_ = m.Store.UpdateSettings(ctx, m.actor(), map[string]string{"seat_profiles": string(b)})
}

func (m *SeatManager) Get(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	strs := []string{}
	for _, a := range args {
		if v, ok := a.(string); ok {
			strs = append(strs, v)
		}
	}
	node := "local"
	callsign := ""
	if len(strs) == 1 {
		callsign = strs[0]
	} else if len(strs) >= 2 {
		if strings.TrimSpace(strs[0]) != "" {
			node = strings.TrimSpace(strs[0])
		}
		callsign = strs[1]
	}
	node = m.nodeDefault(node)
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return ManagedSeat{}, err
	}
	mx, _ := m.mux(ctx)
	return m.seatState(ctx, s, mx), nil
}

func (m *SeatManager) List(ctx context.Context, args ...interface{}) ([]ManagedSeat, error) {
	node := "local"
	for _, a := range args {
		if v, ok := a.(string); ok && strings.TrimSpace(v) != "" {
			node = strings.TrimSpace(v)
		}
	}
	node = m.nodeDefault(node)
	if m.Store == nil {
		return []ManagedSeat{}, nil
	}
	seats, err := m.Store.ListSeats(ctx)
	if err != nil {
		return nil, err
	}
	mx, _ := m.mux(ctx)
	out := []ManagedSeat{}
	for _, s := range seats {
		if node != "" && s.Node != "" && s.Node != node {
			continue
		}
		out = append(out, m.seatState(ctx, s, mx))
	}
	return out, nil
}

func (m *SeatManager) Update(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	node := "local"
	var s store.Seat
	for _, a := range args {
		switch v := a.(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				node = strings.TrimSpace(v)
			}
		case store.Seat:
			s = v
		}
	}
	node = m.nodeDefault(node)
	if m.Store != nil {
		if existing, err := m.Store.GetSeat(ctx, strings.TrimSpace(s.Callsign)); err == nil {
			if strings.TrimSpace(s.Node) == "" {
				s.Node = existing.Node
			}
			if strings.TrimSpace(s.Provider) == "" {
				s.Provider = existing.Provider
			}
			if s.Command == nil {
				s.Command = existing.Command
			}
			if strings.TrimSpace(s.Workdir) == "" {
				s.Workdir = existing.Workdir
			}
			if strings.TrimSpace(s.Backend) == "" {
				s.Backend = existing.Backend
			}
			if strings.TrimSpace(s.Profile) == "" {
				s.Profile = existing.Profile
			}
			if strings.TrimSpace(s.Session) == "" {
				s.Session = existing.Session
			}
			if strings.TrimSpace(s.DesiredState) == "" {
				s.DesiredState = existing.DesiredState
			}
		}
	}
	if strings.TrimSpace(s.Node) == "" {
		s.Node = node
	}
	if strings.TrimSpace(s.Provider) == "" {
		s.Provider = "freebuff"
	}
	if strings.TrimSpace(s.Profile) == "" {
		s.Profile = "freebuff"
	}
	if strings.TrimSpace(s.Backend) == "" {
		s.Backend = s.Callsign
	}
	if strings.TrimSpace(s.Workdir) == "" {
		s.Workdir = "/"
	}
	if strings.TrimSpace(s.Session) == "" {
		s.Session = s.Callsign
	}
	if s.Command == nil {
		s.Command = []string{}
	}
	if strings.TrimSpace(s.DesiredState) == "" {
		s.DesiredState = "stopped"
	}
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	if err := m.Store.UpdateSeat(ctx, m.actor(), s); err != nil {
		return ManagedSeat{}, err
	}
	got, err := m.Store.GetSeat(ctx, s.Callsign)
	if err != nil {
		got = s
	}
	mx, _ := m.mux(ctx)
	return m.seatState(ctx, got, mx), nil
}

func (m *SeatManager) Delete(ctx context.Context, args ...interface{}) error {
	strs := []string{}
	for _, a := range args {
		if v, ok := a.(string); ok {
			strs = append(strs, v)
		}
	}
	node := "local"
	callsign := ""
	if len(strs) == 1 {
		callsign = strs[0]
	} else if len(strs) >= 2 {
		if strings.TrimSpace(strs[0]) != "" {
			node = strings.TrimSpace(strs[0])
		}
		callsign = strs[1]
	}
	node = m.nodeDefault(node)
	_ = node
	if m.Store == nil {
		return fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return err
	}
	if err := m.Store.DeleteSeat(ctx, m.actor(), callsign); err != nil {
		return err
	}
	if mx, err := m.mux(ctx); err == nil && strings.TrimSpace(s.Session) != "" {
		_ = mx.Kill(ctx, s.Session)
	}
	m.removeProfile(ctx, s.Profile)
	_ = m.Store.RetireBackend(ctx, m.actor(), s.Backend)
	_ = m.Store.DeleteBackend(ctx, m.actor(), s.Backend)
	return nil
}

func (m *SeatManager) removeProfile(ctx context.Context, name string) {
	if m.Store == nil {
		return
	}
	set, err := m.Store.GetSettings(ctx)
	if err != nil {
		return
	}
	profiles := map[string]json.RawMessage{}
	if strings.TrimSpace(set.SeatProfiles) != "" {
		_ = json.Unmarshal([]byte(set.SeatProfiles), &profiles)
	}
	delete(profiles, name)
	b, err := json.Marshal(profiles)
	if err != nil {
		return
	}
	_ = m.Store.UpdateSettings(ctx, m.actor(), map[string]string{"seat_profiles": string(b)})
}

func (m *SeatManager) Start(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	node, callsign, force := m.parseStartArgs(args)
	node = m.nodeDefault(node)
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return ManagedSeat{}, err
	}
	// Acquire the multiplexer once before the duplicate guard and reuse it for
	// the local liveness check, the commandless-session check, UpdateSeat and
	// startSession.
	mx, err := m.seatMux(ctx)
	if err != nil {
		return ManagedSeat{}, err
	}
	// Guard: refuse to start a seat whose account is already live elsewhere.
	email, _ := m.seatAccount(ctx, callsign)
	if strings.TrimSpace(email) != "" {
		// Local: another seat on this node with the same account and a live session.
		seats, err := m.Store.ListSeats(ctx)
		if err != nil {
			return ManagedSeat{}, fmt.Errorf("cannot list seats: %w", err)
		}
		for _, other := range seats {
			if other.Callsign == callsign {
				continue
			}
			if m.nodeDefault(other.Node) != node {
				continue
			}
			otherEmail, _ := m.seatAccount(ctx, other.Callsign)
			if !strings.EqualFold(strings.TrimSpace(otherEmail), email) {
				continue
			}
			session := strings.TrimSpace(other.Session)
			if session == "" {
				continue
			}
			live, hasErr := mx.Has(ctx, session)
			if hasErr != nil {
				return ManagedSeat{}, fmt.Errorf("cannot check whether seat %s is live: %w", other.Callsign, hasErr)
			}
			if live {
				return ManagedSeat{}, fmt.Errorf("your paid account is in use elsewhere: seat %s on node %s holds it", other.Callsign, m.nodeDefault(other.Node))
			}
		}
		// Peers: a paired peer holding the same account. Skip entirely when PeerKeyFunc is nil.
		if m.PeerKeyFunc != nil {
			peers, err := m.Store.ListPeers(ctx)
			if err != nil {
				return ManagedSeat{}, fmt.Errorf("cannot list peers: %w", err)
			}
			for _, p := range peers {
				if !p.Enabled {
					continue
				}
				key, kerr := m.peerKey(p.Name, ctx)
				if kerr != nil {
					// A key-function configuration error is not force-bypassable;
					// only network unreachability is.
					return ManagedSeat{}, fmt.Errorf("your paid account is in use elsewhere: peer %s unreachable", p.Name)
				}
				client := newPeerClient(p, 15*time.Second)
				var out peerSeatListResponse
				url := peerURL(p, "/api/peer/seats")
				if err := client.Do(ctx, http.MethodGet, url, key, p.HostHeader, nil, &out); err != nil {
					if !force {
						return ManagedSeat{}, fmt.Errorf("your paid account is in use elsewhere: peer %s unreachable", p.Name)
					}
					continue
				}
				for _, ps := range out.Seats {
					if strings.EqualFold(strings.TrimSpace(ps.AccountEmail), email) && ps.Running {
						return ManagedSeat{}, fmt.Errorf("your paid account is in use elsewhere: seat %s on node %s holds it", ps.Callsign, p.Name)
					}
				}
			}
		}
	}

	s.Node = node
	// A seat with no launch command cannot be started when its session is
	// missing; refuse before touching the session so the API reports 400.
	if len(s.Command) == 0 {
		session := strings.TrimSpace(s.Session)
		if session == "" {
			return ManagedSeat{}, store.Invalid("command", "no launch command")
		}
		live, hasErr := mx.Has(ctx, session)
		if hasErr != nil {
			return ManagedSeat{}, fmt.Errorf("cannot check whether the session is live: %w", hasErr)
		}
		if !live {
			return ManagedSeat{}, store.Invalid("command", "no launch command")
		}
	}
	s.DesiredState = "running"
	if err := m.Store.UpdateSeat(ctx, m.actor(), s); err != nil {
		return ManagedSeat{}, err
	}
	got, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return ManagedSeat{}, err
	}
	if got.Callsign == "" {
		got = s
	}
	if err := m.startSession(ctx, got, mx); err != nil {
		// Do not leave the seat marked running when its session cannot be created.
		s.DesiredState = "stopped"
		_ = m.Store.UpdateSeat(ctx, m.actor(), s)
		return ManagedSeat{}, err
	}
	return m.seatState(ctx, got, mx), nil
}

// seatMux returns the multiplexer for this node. It fails closed: a missing
// multiplexer or a failed acquisition must not fall through to a start.
func (m *SeatManager) seatMux(ctx context.Context) (mux.Multiplexer, error) {
	mx, err := m.mux(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot get the seat multiplexer: %w", err)
	}
	if mx == nil {
		return nil, fmt.Errorf("cannot get the seat multiplexer: it returned no sessions")
	}
	return mx, nil
}

func (m *SeatManager) parseStartArgs(args []interface{}) (string, string, bool) {
	node := ""
	callsign := ""
	strs := []string{}
	force := false
	for _, a := range args {
		switch v := a.(type) {
		case bool:
			if v {
				force = true
			}
		case string:
			s := strings.TrimSpace(v)
			if strings.EqualFold(s, "force") {
				force = true
			} else {
				strs = append(strs, v)
			}
		}
	}
	if len(strs) == 1 {
		callsign = strs[0]
	} else if len(strs) >= 2 {
		node = strs[0]
		callsign = strs[1]
	}
	node = m.nodeDefault(node)
	return node, callsign, force
}

// newPeerClient builds the outbound peer client used to call a paired peer's
// seat-management API. It is shared so a single construction is used everywhere
// instead of inlining peerclient.Client in each caller.
func newPeerClient(p store.Peer, timeout time.Duration) *peerclient.Client {
	return &peerclient.Client{Peer: p.Name, Timeout: timeout, InsecureSkipVerify: p.InsecureSkipVerify}
}

func (m *SeatManager) peerKey(name string, ctx context.Context) (string, error) {
	fv := reflect.ValueOf(m.PeerKeyFunc)
	if fv.Kind() != reflect.Func || fv.IsNil() {
		return "", fmt.Errorf("invalid PeerKeyFunc")
	}
	ft := fv.Type()
	stringType := reflect.TypeOf((*string)(nil)).Elem()
	errorType := reflect.TypeOf((*error)(nil)).Elem()
	ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
	switch {
	case ft.NumIn() == 1 && ft.In(0) == stringType && ft.NumOut() == 2 && ft.Out(0) == stringType && ft.Out(1) == errorType:
		// func(string) (string, error)
		out := fv.Call([]reflect.Value{reflect.ValueOf(name)})
		if e := out[1].Interface(); e == nil {
			return out[0].String(), nil
		}
		return out[0].String(), out[1].Interface().(error)
	case ft.NumIn() == 2 && ft.In(0) == ctxType && ft.In(1) == stringType && ft.NumOut() == 2 && ft.Out(0) == stringType && ft.Out(1) == errorType:
		// func(context.Context, string) (string, error)
		out := fv.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(name)})
		if e := out[1].Interface(); e == nil {
			return out[0].String(), nil
		}
		return out[0].String(), out[1].Interface().(error)
	case ft.NumIn() == 1 && ft.In(0) == stringType && ft.NumOut() == 1 && ft.Out(0) == stringType:
		// func(string) string
		out := fv.Call([]reflect.Value{reflect.ValueOf(name)})
		return out[0].String(), nil
	case ft.NumIn() == 2 && ft.In(0) == ctxType && ft.In(1) == stringType && ft.NumOut() == 1 && ft.Out(0) == stringType:
		// func(context.Context, string) string
		out := fv.Call([]reflect.Value{reflect.ValueOf(ctx), reflect.ValueOf(name)})
		return out[0].String(), nil
	default:
		return "", fmt.Errorf("invalid PeerKeyFunc")
	}
}
func (m *SeatManager) Stop(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	node, callsign := m.parseNodeCall(args)
	node = m.nodeDefault(node)
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return ManagedSeat{}, err
	}
	s.Node = node
	s.DesiredState = "stopped"
	if err := m.Store.UpdateSeat(ctx, m.actor(), s); err != nil {
		return ManagedSeat{}, err
	}
	got, _ := m.Store.GetSeat(ctx, callsign)
	if got.Callsign == "" {
		got = s
	}
	mx, _ := m.mux(ctx)
	if mx != nil && strings.TrimSpace(got.Session) != "" {
		_ = mx.Kill(ctx, got.Session)
	}
	return m.seatState(ctx, got, mx), nil
}

func (m *SeatManager) Restart(ctx context.Context, args ...interface{}) (ManagedSeat, error) {
	node, callsign := m.parseNodeCall(args)
	node = m.nodeDefault(node)
	if m.Store == nil {
		return ManagedSeat{}, fmt.Errorf("no store configured")
	}
	s, err := m.Store.GetSeat(ctx, callsign)
	if err != nil {
		return ManagedSeat{}, err
	}
	// Refuse before killing/relaunching when there is no launch command.
	if len(s.Command) == 0 {
		return ManagedSeat{}, store.Invalid("command", "no launch command")
	}
	s.Node = node
	s.DesiredState = "running"
	if err := m.Store.UpdateSeat(ctx, m.actor(), s); err != nil {
		return ManagedSeat{}, err
	}
	got, _ := m.Store.GetSeat(ctx, callsign)
	if got.Callsign == "" {
		got = s
	}
	mx, err := m.mux(ctx)
	if err != nil {
		return m.seatState(ctx, got, nil), err
	}
	if strings.TrimSpace(got.Session) != "" {
		_ = mx.Kill(ctx, got.Session)
	}
	_ = m.startSession(ctx, got, mx)
	return m.seatState(ctx, got, mx), nil
}

func (m *SeatManager) startSession(ctx context.Context, s store.Seat, mx mux.Multiplexer) error {
	if mx == nil || strings.TrimSpace(s.Session) == "" {
		return fmt.Errorf("missing session")
	}
	if ok, _ := mx.Has(ctx, s.Session); ok {
		return nil
	}
	if len(s.Command) == 0 {
		return fmt.Errorf("no launch command")
	}
	env := m.allowlistedEnv()
	return mx.Create(ctx, mux.Spec{
		Name: s.Session,
		Dir:  s.Workdir,
		Argv: s.Command,
		Env:  env,
		Home: m.homeFor(ctx, s.Callsign),
	})
}

func (m *SeatManager) allowlistedEnv() []string {
	var out []string
	for _, k := range []string{"PATH", "HOME", "LANG", "TERM", "COLORTERM"} {
		if v := os.Getenv(k); v != "" {
			out = append(out, k+"="+v)
		}
	}
	hasTerm := false
	for _, e := range out {
		if strings.HasPrefix(e, "TERM=") {
			hasTerm = true
		}
	}
	if !hasTerm {
		out = append(out, "TERM=xterm-256color")
	}
	sort.Strings(out)
	return out
}

func (m *SeatManager) parseNodeCall(args []interface{}) (string, string) {
	node := ""
	callsign := ""
	strs := []string{}
	for _, a := range args {
		if v, ok := a.(string); ok {
			strs = append(strs, v)
		}
	}
	if len(strs) == 1 {
		callsign = strs[0]
	} else if len(strs) >= 2 {
		node = strs[0]
		callsign = strs[1]
	}
	node = m.nodeDefault(node)
	return node, callsign
}

func (m *SeatManager) AdoptExisting(ctx context.Context, args ...interface{}) error {
	node := "local"
	for _, a := range args {
		if v, ok := a.(string); ok && strings.TrimSpace(v) != "" {
			node = strings.TrimSpace(v)
		}
	}
	node = m.nodeDefault(node)
	if m.Store == nil {
		return fmt.Errorf("no store configured")
	}
	set, _ := m.Store.GetSettings(ctx)
	backends, err := m.Store.ListBackends(ctx)
	if err != nil {
		return err
	}
	for _, b := range backends {
		if b.APIType != "freebuff_seat" {
			continue
		}
		for _, model := range b.Models {
			prof := m.profileFromSettings(set, model.Model)
			if strings.TrimSpace(prof.TmuxSession) == "" {
				continue
			}
			if _, err := m.Store.GetSeat(ctx, b.Name); err == nil {
				continue
			}
			s := store.Seat{
				Callsign:     b.Name,
				Node:         node,
				Provider:     "freebuff",
				Command:      []string{},
				Workdir:      "/",
				Backend:      b.Name,
				Profile:      model.Model,
				Session:      prof.TmuxSession,
				DesiredState: "running",
			}
			_ = m.Store.CreateSeat(ctx, m.actor(), s)
		}
	}
	return nil
}

func (m *SeatManager) profileFromSettings(set store.Settings, name string) seat.Profile {
	if strings.TrimSpace(set.SeatProfiles) == "" {
		return seat.Profile{}
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(set.SeatProfiles), &raw) != nil {
		return seat.Profile{}
	}
	r, ok := raw[name]
	if !ok {
		return seat.Profile{}
	}
	var p seat.Profile
	_ = json.Unmarshal(r, &p)
	return p
}

func (m *SeatManager) Reconcile(ctx context.Context, args ...interface{}) error {
	node := "local"
	for _, a := range args {
		if v, ok := a.(string); ok && strings.TrimSpace(v) != "" {
			node = strings.TrimSpace(v)
		}
	}
	node = m.nodeDefault(node)
	if m.Store == nil {
		return fmt.Errorf("no store configured")
	}
	seats, err := m.Store.ListSeats(ctx)
	if err != nil {
		return err
	}
	mx, err := m.mux(ctx)
	if err != nil {
		return err
	}
	for _, s := range seats {
		if node != "" && s.Node != "" && s.Node != node {
			continue
		}
		if strings.TrimSpace(s.DesiredState) != "running" {
			continue
		}
		session := strings.TrimSpace(s.Session)
		if session == "" {
			continue
		}
		exists, _ := mx.Has(ctx, session)
		if !exists {
			if m.Backoff > 0 {
				time.Sleep(m.Backoff)
			}
			if len(s.Command) > 0 {
				_ = m.startSession(ctx, s, mx)
				_ = m.Store.WithTx(ctx, func(tx *sql.Tx) error {
					_, err := store.AppendEvent(tx, m.actor(), "seat.session_restarted", "seat", s.Callsign, map[string]any{"callsign": s.Callsign, "session": session})
					return err
				})
			} else {
				// Command-less (adopted) seat cannot be relaunched; record a
				// backoff event once so the ticker does not spam.
				evs, _ := m.Store.ListEvents(ctx, "seat", s.Callsign, 100)
				already := false
				for _, e := range evs {
					if e.Action == "seat.session_missing" {
						already = true
						break
					}
				}
				if !already {
					_ = m.Store.WithTx(ctx, func(tx *sql.Tx) error {
						_, err := store.AppendEvent(tx, m.actor(), "seat.session_missing", "seat", s.Callsign, map[string]any{"callsign": s.Callsign, "session": session})
						return err
					})
				}
			}
		}
	}
	return nil
}
