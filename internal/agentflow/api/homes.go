package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/cluster"
	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The Seats page. A home is one account's sign-in with the seats that share it (H1): it is switched on and
// off, signed in and rested as a whole.

// HomeState is what a home can do now.
type HomeState string

const (
	HomeReady     HomeState = "ready"
	HomeOff       HomeState = "off"
	HomeSignedOut HomeState = "signed_out"
	HomeResting   HomeState = "resting"
	HomeLeaving   HomeState = "leaving" // it belongs on another node, and its last jobs run here
	HomeAway      HomeState = "away"    // another node uses it
)

// Home is one account with its seats.
type Home struct {
	Name     string           `json:"name"`
	Title    string           `json:"title"`
	Provider string           `json:"provider,omitempty"`
	Account  string           `json:"account"`   // the account that belongs to it
	SignedIn string           `json:"signed_in"` // the account it is signed in with, empty for none
	State    HomeState        `json:"state"`
	There    HomeState        `json:"there,omitempty"` // for a home that is away: what it can do there
	Until    int64            `json:"until,omitempty"` // when a resting home comes back, Unix ms
	Strikes  int              `json:"strikes,omitempty"`
	Fast     bool             `json:"fast,omitempty"`  // its seats work on the fast form of their model
	Node     string           `json:"node,omitempty"`  // where a home that is leaving or away belongs
	Place    *HomePlace       `json:"place,omitempty"` // where a Freebuff home is and where it works
	UsedUp   []HomeUsedUpItem `json:"used_up,omitempty"`
	Seats    []HomeSeat       `json:"seats"`
}

// HomeUsedUpItem is one model a home is used up on, until Until (Unix ms).
type HomeUsedUpItem struct {
	Model string `json:"model"`
	Until int64  `json:"until"`
}

// HomeSeat is one terminal of a home, with the work it is doing.
type HomeSeat struct {
	Callsign string          `json:"callsign"`
	Model    string          `json:"model,omitempty"` // the one model of a Freebuff seat
	Open     bool            `json:"open"`            // its terminal exists
	Peer     string          `json:"peer,omitempty"`  // the paired node its terminal is on, empty for this one
	Job      *engine.SeatJob `json:"job,omitempty"`
	// Until is when a seat whose account is used up has hours again, Unix ms; zero for a seat that can work.
	Until int64 `json:"until,omitempty"`
	// Stuck says why a seat with a terminal cannot work now, empty for one that can.
	Stuck   string `json:"stuck,omitempty"`
	backend string
	away    store.SeatState
}

// HomesView is everything the Seats page shows.
type HomesView struct {
	Homes []Home `json:"homes"`
	// Providers are the accounts that work without terminals.
	Providers []Provider `json:"providers"`
	// Terminals are the owner's own, which AF gives no work.
	Terminals []HomeSeat `json:"terminals"`
	// Checks are what the computers test now, those of the other nodes included.
	Checks []NodeCheck `json:"checks"`
	// Nodes are the names of the nodes whose provider sign-in lines the page shows: this one first,
	// then each enabled paired node.
	Nodes []string `json:"nodes,omitempty"`
	// Computers are all nodes, so that a home or an account can be given to one.
	Computers []Computer `json:"computers,omitempty"`
}

// NodeCheck is a check that runs on a node.
type NodeCheck struct {
	Node string `json:"node"`
	engine.RunningCheck
}

func (a *API) registerHomes(mux muxer) {
	mux.HandleFunc("GET /api/homes", a.getHomes)
	mux.HandleFunc("PUT /api/homes/{name}", a.putHome)
	mux.HandleFunc("POST /api/homes/{name}/used-up/clear", a.clearHomeUsedUp)
	mux.HandleFunc("POST /api/peer/homes", a.receiveHomesAsked)
	mux.HandleFunc("POST /api/peer/home-switch", a.receiveHomeSwitch)
}

func (a *API) getHomes(w http.ResponseWriter, r *http.Request) {
	view, err := a.homes(r.Context())
	if err == nil {
		err = a.addHomesElsewhere(r.Context(), &view)
	}
	if err == nil {
		err = a.markFastHomes(r.Context(), &view)
	}
	if err == nil {
		var local []Provider
		local, err = a.providers(r.Context())
		view.Providers = append(local, view.Providers...)
	}
	if err == nil {
		err = a.addPlaces(r.Context(), &view)
	}
	if err == nil {
		view.Nodes, err = a.providerLoginNodes(r.Context())
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// putHome switches a home on or off, says which account belongs to it, or puts it on the fast model or off it.
// Switching it off puts the work of its seats back in the queue (H20).
func (a *API) putHome(w http.ResponseWriter, r *http.Request) {
	var body struct {
		On      *bool   `json:"on"`
		Account *string `json:"account"`
		Fast    *bool   `json:"fast"`
		Node    string  `json:"node"` // the computer whose Grok or Codex home is meant, empty for this one
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.Fast != nil {
		a.putHomeFast(w, r, *body.Fast)
		return
	}
	if body.On != nil && body.Node != "" && body.Node != a.nodeName() {
		if err := a.askNode(r.Context(), body.Node, "home-switch", homeSwitch{Name: r.PathValue("name"), Provider: homeProviderQuery(r), On: *body.On}, &struct{}{}); err != nil {
			writeErr(w, err)
			return
		}
		a.getHomes(w, r)
		return
	}
	home, err := a.homeNamed(r.Context(), r.PathValue("name"), homeProviderQuery(r))
	if err == nil && body.On != nil && home.Node != "" {
		err = store.Invalid("on", home.Title+" belongs on "+home.Node+" now; move it back first")
	}
	if err == nil && body.On != nil {
		err = a.switchHome(r.Context(), actorOf(r), home, *body.On)
	}
	if err == nil && body.Account != nil {
		err = a.setHomeAccount(r.Context(), actorOf(r), home.Provider, home.Name, *body.Account)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.emit("state.changed", nil)
	a.getHomes(w, r)
}

func (a *API) homeNamed(ctx context.Context, name, provider string) (Home, error) {
	view, err := a.homes(ctx)
	if err != nil {
		return Home{}, err
	}
	for _, h := range view.Homes {
		if homeMatches(h, name, provider) {
			return h, nil
		}
	}
	return Home{}, fmt.Errorf("home %s: %w", name, store.ErrNotFound)
}

// homeMatches says whether h is the home of the name and provider; an empty provider matches any.
func homeMatches(h Home, name, provider string) bool {
	return h.Name == name && (provider == "" || h.Provider == provider)
}

// homeProviderQuery is the provider that names one of two homes with the same name, empty when none does.
func homeProviderQuery(r *http.Request) string {
	return strings.TrimSpace(r.URL.Query().Get("provider"))
}

func (a *API) setHomeAccount(ctx context.Context, actor, provider, home, account string) error {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	key, text := set.WithHomeAccount(provider, home, account)
	return a.deps.Store.UpdateSettings(ctx, actor, map[string]string{key: text})
}

func (a *API) switchHome(ctx context.Context, actor string, home Home, on bool) error {
	for _, seat := range home.Seats {
		if on {
			if err := a.deps.Store.SeatRuns(ctx, seat.backend); err != nil {
				return err
			}
		}
		b, err := a.deps.Store.GetBackend(ctx, seat.backend)
		if err != nil {
			return err
		}
		if b.Retired != on {
			continue // it is that way already
		}
		if on {
			err = a.deps.Engine.EnableBackend(ctx, actor, seat.backend)
		} else {
			_, err = a.deps.Engine.RetireBackend(ctx, actor, seat.backend, engine.RetireOptions{CancelRunning: true})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// homes reads the seats and puts each with its home of the same provider, in the order of their names.
func (a *API) homes(ctx context.Context) (HomesView, error) {
	view := HomesView{Homes: []Home{}, Providers: []Provider{}, Terminals: []HomeSeat{}, Checks: []NodeCheck{}}
	for _, c := range a.deps.Engine.RunningChecks() {
		view.Checks = append(view.Checks, NodeCheck{Node: a.nodeName(), RunningCheck: c})
	}
	sm := a.managedSeatManager()
	if sm == nil {
		return view, nil
	}
	seats, err := sm.List(ctx, "local")
	if err != nil {
		return view, err
	}
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return view, err
	}
	jobs, err := a.deps.Engine.SeatJobs(ctx)
	if err != nil {
		return view, err
	}
	away, err := a.deps.Store.SeatsAway(ctx)
	if err != nil {
		return view, err
	}
	usedUp, err := a.usedUpUntil(ctx)
	if err != nil {
		return view, err
	}
	byKey := map[homeKey]*Home{}
	for _, s := range seats {
		seat := HomeSeat{Callsign: s.Callsign, Open: hasTerminal(s), Stuck: stuckWord(s.Halt), Until: usedUp[s.Backend], backend: s.Backend, away: away[s.Backend]}
		if job, ok := jobs[s.Backend]; ok {
			seat.Job = &job
		}
		if isFreebuffSeat(s.Seat) {
			seat.Model = store.FixedSeatModel(s.Backend, slices.Contains(set.FastHomes, sm.homeFor(ctx, s.Callsign)))
		}
		if !isTerminalSeat(s.Seat) {
			view.Terminals = append(view.Terminals, seat)
			continue
		}
		name := sm.homeFor(ctx, s.Callsign)
		key := homeKey{name: name, provider: s.Provider}
		if byKey[key] == nil {
			byKey[key] = &Home{Name: name, Title: homeTitle(name), Provider: s.Provider, Account: cmp.Or(set.HomeAccount(s.Provider, name), s.AccountEmail), SignedIn: s.AccountEmail}
		}
		byKey[key].Seats = append(byKey[key].Seats, seat)
	}
	for _, h := range byKey {
		if err := a.homeGrokSignedIn(ctx, sm, h); err != nil {
			return view, err
		}
		if err := a.homeState(ctx, h); err != nil {
			return view, err
		}
		view.Homes = append(view.Homes, *h)
	}
	slices.SortFunc(view.Homes, byHomeName)
	for i := range view.Homes {
		slices.SortFunc(view.Homes[i].Seats, bySeatName)
	}
	return view, nil
}

// homeGrokSignedIn sets who a Grok home is signed in as from its own login file. A signed-in Grok home's
// account is its sign-in, since its seats carry no account.
func (a *API) homeGrokSignedIn(ctx context.Context, sm *SeatManager, h *Home) error {
	if h.Provider != "grok" {
		return nil
	}
	login, err := sm.ProviderLoginState(ctx, "grok", h.Name)
	if err != nil {
		return err
	}
	h.SignedIn = login.Email
	if login.Email != "" {
		h.Account = login.Email
	}
	return nil
}

// usedUpUntil is when each used-up provider is tried again, by its name.
func (a *API) usedUpUntil(ctx context.Context) (map[string]int64, error) {
	rests, err := a.deps.Store.ModelRests(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	until := map[string]int64{}
	for _, r := range rests {
		if r.Reason == store.RestUsedUp && r.Until > now {
			until[r.Backend] = max(until[r.Backend], r.Until)
		}
	}
	return until, nil
}

// homeKey names one home: its name and its provider, since two providers may use the same home names.
type homeKey struct{ name, provider string }

// bySeatName puts the seats a to d of a home before those with a longer name: beam, then solar.
func bySeatName(a, b HomeSeat) int {
	return cmp.Or(cmp.Compare(len(a.Callsign), len(b.Callsign)), cmp.Compare(a.Callsign, b.Callsign))
}

func byHomeName(x, y Home) int {
	if c := cmp.Compare(x.Name, y.Name); c != 0 {
		return c
	}
	return cmp.Compare(x.Provider, y.Provider)
}

// homeTitle is a home's name as a person reads it: "home-2" is Home 2.
func homeTitle(name string) string {
	words := strings.ReplaceAll(name, "-", " ")
	return strings.ToUpper(words[:1]) + words[1:]
}

// homeState finds out whether a home is on, signed in and rested.
func (a *API) homeState(ctx context.Context, h *Home) error {
	if gone, err := a.homeGone(ctx, h); gone || err != nil {
		return err
	}
	h.State = HomeOff
	for _, seat := range h.Seats {
		b, err := a.deps.Store.GetBackend(ctx, seat.backend)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil && !b.Retired {
			h.State = HomeReady
		}
	}
	if h.State == HomeOff {
		return nil
	}
	if h.SignedIn == "" {
		h.State = HomeSignedOut
		return nil
	}
	return a.homeRest(ctx, h)
}

// homeGone marks a home that belongs on another node.
func (a *API) homeGone(ctx context.Context, h *Home) (bool, error) {
	for _, seat := range h.Seats {
		if seat.away == store.SeatLeaving {
			h.State = HomeLeaving
		} else if seat.away == store.SeatAway && h.State == "" {
			h.State = HomeAway
		}
	}
	if h.State == "" {
		return false, nil
	}
	homes, _, err := a.deps.Store.ClusterSelf(ctx)
	known, _ := cluster.HomeNamed(homes, h.Name)
	h.Node = known.Node
	return true, err
}

// homeRest marks a home that was refused work: one seat's refusal counts for the whole account.
func (a *API) homeRest(ctx context.Context, h *Home) error {
	rests, err := a.deps.Store.SeatRests(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	for _, rest := range rests {
		if rest.Until <= now || strings.HasPrefix(rest.Reason, "in use") || !slices.ContainsFunc(h.Seats, seatOf(rest.Backend).is) {
			continue
		}
		h.State = HomeResting
		h.Until = max(h.Until, rest.Until)
		h.Strikes = max(h.Strikes, rest.Strike)
	}
	return a.homeRestUsedUp(ctx, h, now)
}

// homeRestUsedUp lists the models that a home has no hours left for, and rests the seats with them. The whole home
// rests when that is all of them.
func (a *API) homeRestUsedUp(ctx context.Context, h *Home, now int64) error {
	if !isFreebuffHome(*h) {
		return nil
	}
	list, err := a.deps.Store.ActiveHomeUsedUp(ctx, h.Name, time.UnixMilli(now))
	if err != nil || len(list) == 0 {
		return err
	}
	resting, first := 0, int64(0)
	for _, r := range list {
		h.UsedUp = append(h.UsedUp, HomeUsedUpItem{Model: r.Model, Until: r.Until})
		for i := range h.Seats {
			if store.HomeModelMatches(r.Model, h.Seats[i].Model) && h.Seats[i].Until < r.Until {
				h.Seats[i].Until = r.Until
			}
		}
	}
	for _, s := range h.Seats {
		if s.Until > now {
			resting++
			first = min(cmp.Or(first, s.Until), s.Until)
		}
	}
	if resting > 0 && resting == len(h.Seats) {
		h.State, h.Until = HomeResting, first
	}
	return nil
}

// clearHomeUsedUp ends a home's used-up record for one model early, so its seats go back to it.
func (a *API) clearHomeUsedUp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model string `json:"model"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	model := strings.TrimSpace(body.Model)
	if model == "" {
		badRequest(w, "model", "model is required")
		return
	}
	ctx := r.Context()
	name := r.PathValue("name")
	provider := homeProviderQuery(r)
	view, err := a.homes(ctx)
	if err == nil {
		err = a.addHomesElsewhere(ctx, &view)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	if !slices.ContainsFunc(view.Homes, func(h Home) bool { return homeMatches(h, name, provider) }) {
		writeErr(w, fmt.Errorf("home %s: %w", name, store.ErrNotFound))
		return
	}
	if _, err := a.deps.Store.ClearHomeUsedUp(ctx, name, model); err != nil {
		writeErr(w, err)
		return
	}
	if a.deps.Engine != nil {
		a.deps.Engine.Wake()
	}
	a.tellSoon()
	a.emit("state.changed", nil)
	a.getHomes(w, r)
}

// seatOf names a backend, to find its seat in a list.
type seatOf string

func (b seatOf) is(s HomeSeat) bool { return s.backend == string(b) }

// homeNeeds are the homes that are switched on and wait for the owner to sign in (U16).
func (a *API) homeNeeds(ctx context.Context) ([]engine.Need, error) {
	view, err := a.homes(ctx)
	if err != nil {
		return nil, err
	}
	var out []engine.Need
	for _, h := range view.Homes {
		if h.State == HomeSignedOut {
			out = append(out, engine.Need{Kind: engine.NeedSeat, Message: h.Title + " needs you to sign in."})
		}
	}
	return out, nil
}
