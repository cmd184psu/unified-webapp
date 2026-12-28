package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The Seats page shows the homes of all nodes, each with what its seats do there; a seat's terminal opens from
// any node (M8). A node says what the homes it uses are doing whenever another one shows the page.

// askNodeFor is how long a page waits for another node.
const askNodeFor = 2 * time.Second

// grokRestSyncMost is the longest wait between two copies of the peers' Grok rests.
const grokRestSyncMost = 5 * time.Second

// grokCopiedRestsSetting keeps the peer-to-home map of copied Grok rests across a restart.
const grokCopiedRestsSetting = "grok_copied_rests"

// RestGrokHome marks a Grok home used up until a time.
func (a *API) RestGrokHome(ctx context.Context, home, reason string, until time.Time) error {
	backends, err := a.grokHomeBackends(ctx, home)
	if err != nil {
		return err
	}
	now := time.Now()
	for _, backend := range backends {
		b, err := a.deps.Store.GetBackend(ctx, backend)
		if err != nil {
			return err
		}
		if err := a.deps.Store.RestBackendUntil(ctx, backend, reason, until, now); err != nil {
			return err
		}
		for _, m := range b.Models {
			if _, err := a.deps.Store.RestSeat(ctx, backend, m.Model, reason, 1, now, until); err != nil {
				return err
			}
		}
	}
	return a.forgetGrokCopiedHome(ctx, home)
}

// ClearGrokHomeRest ends a Grok home's rest.
func (a *API) ClearGrokHomeRest(ctx context.Context, home string) error {
	backends, err := a.grokHomeBackends(ctx, home)
	if err != nil {
		return err
	}
	for _, backend := range backends {
		b, err := a.deps.Store.GetBackend(ctx, backend)
		if err != nil {
			return err
		}
		for _, m := range b.Models {
			if _, err := a.deps.Store.ClearSeatRest(ctx, backend, m.Model); err != nil {
				return err
			}
			if _, err := a.deps.Store.ClearModelRest(ctx, backend, m.Model); err != nil {
				return err
			}
		}
	}
	return nil
}

// grokHomeRestUntil is the recorded until (milliseconds) for home's copied Grok rest, read from this computer's
// store. Zero means the home is not rested, or its rests do not agree, or they could not be read.
func (a *API) grokHomeRestUntil(ctx context.Context, home string) int64 {
	backends, err := a.grokHomeBackends(ctx, home)
	if err != nil {
		return 0
	}
	want := map[string]bool{}
	for _, b := range backends {
		want[b] = true
	}
	modelUntil := map[string]int64{}
	rests, err := a.deps.Store.ModelRests(ctx)
	if err != nil {
		return 0
	}
	for _, r := range rests {
		if want[r.Backend] && r.Reason == store.RestUsedUp {
			modelUntil[r.Backend] = max(modelUntil[r.Backend], r.Until)
		}
	}
	seatUntil := map[string]int64{}
	seatRests, err := a.deps.Store.SeatRests(ctx)
	if err != nil {
		return 0
	}
	for _, r := range seatRests {
		if want[r.Backend] && r.Reason == store.RestUsedUp {
			seatUntil[r.Backend] = max(seatUntil[r.Backend], r.Until)
		}
	}
	var until int64
	for _, b := range backends {
		if modelUntil[b] == 0 || modelUntil[b] != seatUntil[b] {
			return 0
		}
		until = modelUntil[b]
	}
	if len(backends) == 0 {
		return 0
	}
	return until
}

// grokHomeBackends are the backends of the seats of a Grok home on this computer.
func (a *API) grokHomeBackends(ctx context.Context, home string) ([]string, error) {
	view, err := a.homes(ctx)
	if err != nil {
		return nil, err
	}
	for _, h := range view.Homes {
		if h.Name != home || h.Provider != "grok" {
			continue
		}
		var out []string
		for _, seat := range h.Seats {
			if seat.backend != "" && !slices.Contains(out, seat.backend) {
				out = append(out, seat.backend)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("grok home %s: %w", home, store.ErrNotFound)
}

// ensureGrokCopiedRests loads the copied-rest record from the store the first time it is needed.
func (a *API) ensureGrokCopiedRests(ctx context.Context) error {
	a.mu.Lock()
	loaded := a.grokCopiedRests != nil
	a.mu.Unlock()
	if loaded {
		return nil
	}
	raw, err := a.deps.Store.Setting(ctx, grokCopiedRestsSetting)
	if err != nil {
		return fmt.Errorf("read copied Grok rests: %w", err)
	}
	parsed := map[string]map[string]bool{}
	if strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			return fmt.Errorf("parse copied Grok rests: %w", err)
		}
	}
	for peer, homes := range parsed {
		if len(homes) == 0 {
			delete(parsed, peer)
		}
	}
	a.mu.Lock()
	if a.grokCopiedRests == nil {
		a.grokCopiedRests = parsed
	}
	a.mu.Unlock()
	return nil
}

// recordGrokCopiedRest notes that the rest of home was copied from peer and saves it.
func (a *API) recordGrokCopiedRest(ctx context.Context, peer, home string) error {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	if a.grokCopiedRests[peer] == nil {
		a.grokCopiedRests[peer] = map[string]bool{}
	}
	a.grokCopiedRests[peer][home] = true
	raw, err := json.Marshal(a.grokCopiedRests)
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save copied Grok rests: %w", err)
	}
	return a.deps.Store.SetRawSetting(ctx, grokCopiedRestsSetting, string(raw))
}

// forgetGrokCopiedRest removes the record of home as copied from peer.
func (a *API) forgetGrokCopiedRest(ctx context.Context, peer, home string) error {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	changed := false
	if homes := a.grokCopiedRests[peer]; homes != nil {
		if homes[home] {
			delete(homes, home)
			changed = true
		}
		if len(homes) == 0 {
			delete(a.grokCopiedRests, peer)
		}
	}
	raw, err := json.Marshal(a.grokCopiedRests)
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save copied Grok rests: %w", err)
	}
	if !changed {
		return nil
	}
	return a.deps.Store.SetRawSetting(ctx, grokCopiedRestsSetting, string(raw))
}

// forgetGrokCopiedHome removes the records of home as copied from any peer.
func (a *API) forgetGrokCopiedHome(ctx context.Context, home string) error {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return err
	}
	a.mu.Lock()
	changed := false
	for peer, homes := range a.grokCopiedRests {
		if !homes[home] {
			continue
		}
		delete(homes, home)
		changed = true
		if len(homes) == 0 {
			delete(a.grokCopiedRests, peer)
		}
	}
	raw, err := json.Marshal(a.grokCopiedRests)
	a.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save copied Grok rests: %w", err)
	}
	if !changed {
		return nil
	}
	return a.deps.Store.SetRawSetting(ctx, grokCopiedRestsSetting, string(raw))
}

// copiedGrokHomeNames are the Grok homes whose rest this computer copied from a peer.
func (a *API) copiedGrokHomeNames(ctx context.Context) (map[string]bool, error) {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]bool{}
	for _, homes := range a.grokCopiedRests {
		for home := range homes {
			out[home] = true
		}
	}
	return out, nil
}

// grokCopiedRestRecords is a copy of the copied-rest record, peer by peer.
func (a *API) grokCopiedRestRecords(ctx context.Context) (map[string][]string, error) {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string][]string{}
	for peer, homes := range a.grokCopiedRests {
		for home := range homes {
			out[peer] = append(out[peer], home)
		}
		slices.Sort(out[peer])
	}
	return out, nil
}

// receiveHomesAsked tells another node about the homes used here.
func (a *API) receiveHomesAsked(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	view, err := a.homes(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	view.Homes = slices.DeleteFunc(view.Homes, isAway)
	view.Providers, err = a.providers(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	copied, err := a.copiedGrokHomeNames(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	for i := range view.Homes {
		h := &view.Homes[i]
		if h.Provider != "grok" || h.State != HomeResting || !copied[h.Name] {
			continue
		}
		h.State, h.Until, h.Strikes = HomeReady, 0, 0
		for j := range h.Seats {
			h.Seats[j].Until = 0
		}
	}
	writeJSON(w, http.StatusOK, view)
}

func isAway(h Home) bool { return h.State == HomeAway }

// addHomesElsewhere puts the homes and terminals of the other nodes in the view. A node that does not answer adds
// nothing: a home that has gone there is then shown without its seats' work.
func (a *API) addHomesElsewhere(ctx context.Context, view *HomesView) error {
	nodes, err := a.nodesToAsk(ctx)
	if err != nil {
		return err
	}
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return err
	}
	asked := map[string]HomesView{}
	for _, n := range nodes {
		there, err := a.askHomes(ctx, n.peer.Name)
		if err != nil {
			continue
		}
		asked[n.peer.Name] = there
		for _, h := range there.Homes {
			view.Homes = withHomeElsewhere(view.Homes, h, n.name, n.peer.Name)
		}
		view.Terminals = append(view.Terminals, seatsAt(there.Terminals, n.peer.Name)...)
		view.Checks = append(view.Checks, there.Checks...)
		for _, p := range there.Providers {
			p.Node = n.name
			view.Providers = append(view.Providers, p)
		}
	}
	if err := a.syncGrokRestsWithPeers(ctx, *view, asked); err != nil {
		return err
	}
	if err := a.refreshLocalGrokHomes(ctx, view); err != nil {
		return err
	}
	slices.SortFunc(view.Homes, byHomeName)
	return nil
}

// syncGrokRestsWithPeers copies the rests of the Grok homes that the enabled peers report, and clears copied rests
// that a peer that answered no longer reports. view holds this computer's homes, with Node set on those of other
// nodes. asked holds the views the page already fetched, by peer name; nil asks every enabled peer.
func (a *API) syncGrokRestsWithPeers(ctx context.Context, view HomesView, asked map[string]HomesView) error {
	if err := a.ensureGrokCopiedRests(ctx); err != nil {
		return err
	}
	copiedBefore, err := a.copiedGrokHomeNames(ctx)
	if err != nil {
		return err
	}
	localGrok := map[string]bool{}
	originResting := map[string]bool{}
	for _, h := range view.Homes {
		if h.Provider != "grok" || h.Node != "" {
			continue
		}
		localGrok[h.Name] = true
		if h.State == HomeResting && !copiedBefore[h.Name] {
			originResting[h.Name] = true
		}
	}
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	reports := map[string]map[string]int64{}
	answered := map[string]bool{}
	for _, p := range peers {
		if !p.Enabled {
			continue
		}
		there, ok := asked[p.Name]
		if !ok {
			there, err = a.askHomes(ctx, p.Name)
			if err != nil {
				continue
			}
		}
		answered[p.Name] = true
		collectGrokReports(there, p.Name, localGrok, originResting, now, reports)
	}
	return a.syncGrokRestsFromPeers(ctx, reports, answered)
}

// RunGrokRestSync copies the Grok rests of the enabled peers until ctx ends, so a limit found on one computer
// blocks the home on all of them without a page load, and clears when the home is back.
func (a *API) RunGrokRestSync(ctx context.Context) {
	for ctx.Err() == nil {
		local, err := a.homes(ctx)
		if err == nil {
			err = a.syncGrokRestsWithPeers(ctx, local, nil)
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("agentflow: sync Grok rests: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(a.grokRestSyncWait(ctx)):
		}
	}
}

// grokRestSyncWait is the wait between two copies of the peers' Grok rests: the peer poll interval, at most
// grokRestSyncMost, so a rest spreads soon.
func (a *API) grokRestSyncWait(ctx context.Context) time.Duration {
	set, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return grokRestSyncMost
	}
	return min(cmp.Or(time.Duration(set.PeerPollSeconds)*time.Second, grokRestSyncMost), grokRestSyncMost)
}

// collectGrokReports notes the rests of a peer's Grok homes that this computer's accounts do not already rest on.
func collectGrokReports(there HomesView, peer string, localGrok, originResting map[string]bool, now int64, reports map[string]map[string]int64) {
	for _, h := range there.Homes {
		if h.Provider != "grok" || h.State != HomeResting || h.Until <= now || !localGrok[h.Name] || originResting[h.Name] {
			continue
		}
		if reports[peer] == nil {
			reports[peer] = map[string]int64{}
		}
		reports[peer][h.Name] = max(reports[peer][h.Name], h.Until)
	}
}

// syncGrokRestsFromPeers clears copied rests that their peer answered without reporting, or whose recorded until
// has passed, keeps the rest otherwise, and copies the rests the peers report.
func (a *API) syncGrokRestsFromPeers(ctx context.Context, reports map[string]map[string]int64, answered map[string]bool) error {
	records, err := a.grokCopiedRestRecords(ctx)
	if err != nil {
		return err
	}
	peers := make([]string, 0, len(records))
	for peer := range records {
		peers = append(peers, peer)
	}
	slices.Sort(peers)
	for _, peer := range peers {
		for _, home := range records[peer] {
			if _, ok := reports[peer][home]; ok {
				continue
			}
			// Keep the copied rest while the peer did not answer and its recorded until has not passed.
			if !answered[peer] {
				until := a.grokHomeRestUntil(ctx, home)
				if until == 0 || until > time.Now().UnixMilli() {
					continue
				}
			}
			if err := a.ClearGrokHomeRest(ctx, home); err != nil {
				return err
			}
			if err := a.forgetGrokCopiedRest(ctx, peer, home); err != nil {
				return err
			}
		}
	}
	copied, err := a.copiedGrokHomeNames(ctx)
	if err != nil {
		return err
	}
	peers = peers[:0]
	for peer := range reports {
		peers = append(peers, peer)
	}
	slices.Sort(peers)
	for _, peer := range peers {
		homes := make([]string, 0, len(reports[peer]))
		for home := range reports[peer] {
			homes = append(homes, home)
		}
		slices.Sort(homes)
		for _, home := range homes {
			if copied[home] {
				continue
			}
			if err := a.RestGrokHome(ctx, home, store.RestUsedUp, time.UnixMilli(reports[peer][home])); err != nil {
				return err
			}
			if err := a.recordGrokCopiedRest(ctx, peer, home); err != nil {
				return err
			}
			copied[home] = true
		}
	}
	return nil
}

// refreshLocalGrokHomes replaces this computer's Grok homes with their state after copied rests changed.
func (a *API) refreshLocalGrokHomes(ctx context.Context, view *HomesView) error {
	needs := false
	for _, h := range view.Homes {
		if h.Provider == "grok" && h.Node == "" {
			needs = true
			break
		}
	}
	if !needs {
		return nil
	}
	fresh, err := a.homes(ctx)
	if err != nil {
		return err
	}
	byKey := map[homeKey]Home{}
	for _, h := range fresh.Homes {
		if h.Provider == "grok" {
			byKey[homeKey{name: h.Name, provider: h.Provider}] = h
		}
	}
	for i := range view.Homes {
		h := view.Homes[i]
		if h.Provider != "grok" || h.Node != "" {
			continue
		}
		if f, ok := byKey[homeKey{name: h.Name, provider: h.Provider}]; ok {
			view.Homes[i] = f
		}
	}
	return nil
}

// askHomes is another node's view of the homes it uses.
func (a *API) askHomes(ctx context.Context, peer string) (HomesView, error) {
	ctx, cancel := context.WithTimeout(ctx, askNodeFor)
	defer cancel()
	var view HomesView
	err := a.moveCall(ctx, peer, "homes", struct{}{}, &view)
	return view, err
}

// withHomeElsewhere puts in a home as the node that uses it sees it. A home that is in use here stays as it is.
// A Grok home is used by every computer at once: it is grouped under its computer and not marked away, and each
// computer's Grok home is kept apart from the local one of the same name.
func withHomeElsewhere(homes []Home, h Home, node, peer string) []Home {
	if h.Provider == "grok" {
		h.Node = node
		h.Seats = seatsAt(h.Seats, peer)
		for i := range homes {
			if homes[i].Name != h.Name || homes[i].Provider != h.Provider {
				continue
			}
			if homes[i].Node == node {
				homes[i] = h
				return homes
			}
		}
		return append(homes, h)
	}
	h.There, h.State, h.Node = h.State, HomeAway, node
	h.Seats = seatsAt(h.Seats, peer)
	for i := range homes {
		if homes[i].Name != h.Name || homes[i].Provider != h.Provider {
			continue
		}
		if isAway(homes[i]) {
			homes[i] = h
		}
		return homes
	}
	return append(homes, h)
}

func seatsAt(seats []HomeSeat, peer string) []HomeSeat {
	for i := range seats {
		seats[i].Peer = peer
	}
	return seats
}
