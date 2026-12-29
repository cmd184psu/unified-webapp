package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// What the owner sets up on one node counts on all of them (M2, M10): the shared settings, and the providers with
// their keys. All of it is one set with one date. Each node says the date of its set, and one that hears of a
// newer set fetches it. Sign-ins, seats and what describes a computer itself are never sent.

type sharedSet struct {
	store.SharedMark
	Settings   map[string]string     `json:"settings"`
	Providers  []peerBackendSyncItem `json:"providers"`
	HomeUsedUp []store.HomeUsedUp    `json:"home_used_up,omitempty"`
}

// joining is the date of a node that has just joined. Any other set is newer, so it takes over what the others
// have. What only it has is added for all, so that no provider is lost.
const joining = 1

// joins marks this node as one that has just joined others.
func (a *API) joins(ctx context.Context) error {
	return a.deps.Store.SetSharedMark(ctx, store.SharedMark{Changed: joining, By: a.nodeName()})
}

// receiveShared answers another node with the set of this one.
func (a *API) receiveShared(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	set, err := a.sharedSet(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, set)
}

// sharedSet is what this node has to share. If the owner has changed something since the last look, it gets a
// new date.
func (a *API) sharedSet(ctx context.Context) (sharedSet, error) {
	a.cluster.sharedMu.Lock()
	defer a.cluster.sharedMu.Unlock()
	return a.datedSet(ctx)
}

func (a *API) datedSet(ctx context.Context) (sharedSet, error) {
	mark, err := a.deps.Store.SharedMark(ctx)
	if err != nil {
		return sharedSet{}, err
	}
	set, err := a.presentSet(ctx)
	if err != nil {
		return set, err
	}
	print := set.print()
	set.SharedMark = mark
	if mark.Changed == joining || mark.Print == print {
		return set, nil
	}
	set.SharedMark = store.SharedMark{Changed: max(mark.Changed+1, time.Now().UnixMilli()), By: a.nodeName(), Print: print}
	return set, a.deps.Store.SetSharedMark(ctx, set.SharedMark)
}

// presentSet reads the settings and providers to share, without a date.
func (a *API) presentSet(ctx context.Context) (sharedSet, error) {
	set := sharedSet{Providers: []peerBackendSyncItem{}}
	var err error
	if set.Settings, err = a.deps.Store.SharedSettings(ctx); err != nil {
		return set, err
	}
	providers, err := a.deps.Store.ListBackends(ctx)
	if err != nil {
		return set, err
	}
	if set.HomeUsedUp, err = a.deps.Store.ListHomeUsedUp(ctx); err != nil {
		return set, err
	}
	for _, b := range providers {
		if ownProvider(b) {
			continue
		}
		key, err := a.deps.Store.BackendKey(ctx, b.Name)
		if err != nil {
			return set, err
		}
		set.Providers = append(set.Providers, sharedProvider(b, key))
	}
	return set, nil
}

func (s sharedSet) print() string {
	raw, _ := json.Marshal([]any{s.Settings, s.Providers, s.HomeUsedUp}) // maps and slices of text and numbers always marshal
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ownProvider says whether a provider belongs to this computer: a seat, or a server that runs on it.
func ownProvider(b store.Backend) bool {
	return strings.Contains(b.APIType, "seat") || loopbackHost(b.Host)
}

// sharedProvider leaves out what a node finds out for itself, and the path of a program on it.
func sharedProvider(b store.Backend, key string) peerBackendSyncItem {
	item := peerBackendSyncItem{APIKey: key, BackendView: BackendView{Name: b.Name, Host: b.Host, APIType: b.APIType,
		Account: b.Account, Hosted: b.Hosted, Paid: b.Paid, Metered: b.Metered, DailyTokenCap: b.DailyTokenCap,
		MonthlyTokenCap: b.MonthlyTokenCap, Slots: b.Slots, MemoryBudgetMB: b.MemoryBudgetMB,
		WindowCapTokens: b.WindowCapTokens, DutyPercent: dutyShown(b.DutyPercent), Retired: b.Retired}}
	for _, m := range b.Models {
		item.Models = append(item.Models, BackendModelView{Model: m.Model, Family: m.Family, Paid: m.Paid,
			MaxConcurrent: m.MaxConcurrent, ContextTokens: m.ContextTokens, Tier: m.Tier})
	}
	return item
}

// newerMark says whether a set of one date is newer than that of another. Of two with the same date the later name
// counts, so that all nodes settle on the same one.
func newerMark(m, than store.SharedMark) bool {
	return cmp.Or(cmp.Compare(m.Changed, than.Changed), cmp.Compare(m.By, than.By)) > 0
}

// heardMark remembers the date of another node's set.
func (a *API) heardMark(peer string, m store.SharedMark) {
	a.cluster.saidMu.Lock()
	defer a.cluster.saidMu.Unlock()
	if a.cluster.marks == nil {
		a.cluster.marks = map[string]store.SharedMark{}
	}
	a.cluster.marks[peer] = m
}

// newestMark is the newest set the others have spoken of, and who has it.
func (a *API) newestMark() (string, store.SharedMark) {
	a.cluster.saidMu.Lock()
	defer a.cluster.saidMu.Unlock()
	var from string
	var newest store.SharedMark
	for peer, m := range a.cluster.marks {
		if newerMark(m, newest) {
			from, newest = peer, m
		}
	}
	return from, newest
}

// takeShared fetches the newest set and takes it over, if it is not this node's own.
func (a *API) takeShared(ctx context.Context) error {
	a.cluster.sharedMu.Lock()
	defer a.cluster.sharedMu.Unlock()
	mine, err := a.datedSet(ctx)
	if err != nil {
		return err
	}
	peer, newest := a.newestMark()
	if !newerMark(newest, mine.SharedMark) {
		return nil
	}
	var theirs sharedSet
	if err := a.moveCall(ctx, peer, "shared", struct{}{}, &theirs); err != nil {
		return err
	}
	if !newerMark(theirs.SharedMark, mine.SharedMark) {
		return nil
	}
	if err := a.useShared(ctx, mine, theirs); err != nil {
		return err
	}
	log.Printf("agentflow: cluster: took over the settings and providers of %s", theirs.By)
	mark := theirs.SharedMark
	if mark.Print = theirs.print(); mine.Changed != joining {
		now, err := a.presentSet(ctx)
		if err != nil {
			return err
		}
		mark.Print = now.print()
	}
	return a.deps.Store.SetSharedMark(ctx, mark)
}

// useShared makes this node's settings and providers those of another one. A node that joins keeps the providers
// that the others lack: its set then differs from theirs, gets a new date, and the others take it over.
func (a *API) useShared(ctx context.Context, mine, theirs sharedSet) error {
	actor := "node " + theirs.By
	var failed []error
	skipped := []peerBackendSyncSkipped{}
	a.ensureFamilies(ctx, actor, peerBackendSyncRequest{Backends: theirs.Providers}, &skipped)
	for _, s := range skipped {
		failed = append(failed, fmt.Errorf("model family %s: %s", s.Name, s.Reason))
	}
	have := map[string]bool{}
	for _, item := range theirs.Providers {
		have[item.Name] = true
		if err := a.useProvider(ctx, actor, item); err != nil {
			failed = append(failed, fmt.Errorf("provider %s: %w", item.Name, err))
		}
	}
	failed = append(failed, a.useSharedSettings(ctx, actor, theirs.Settings))
	if err := a.deps.Store.ReplaceHomeUsedUp(ctx, theirs.HomeUsedUp); err != nil {
		failed = append(failed, fmt.Errorf("home used up: %w", err))
	}
	for _, item := range mine.Providers {
		if !have[item.Name] && mine.Changed != joining {
			failed = append(failed, a.dropProvider(ctx, actor, item.Name))
		}
	}
	a.emit("settings.update", nil)
	a.emit("backend.update", nil)
	a.emit("candidates.update", nil)
	return errors.Join(failed...)
}

// changedSettings are the settings that are not what they were.
func changedSettings(before, now map[string]string) map[string]string {
	out := map[string]string{}
	for key, value := range now {
		if before[key] != value {
			out[key] = value
		}
	}
	return out
}

func (a *API) useSharedSettings(ctx context.Context, actor string, theirs map[string]string) error {
	before, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		return err
	}
	stored, err := a.deps.Store.RawSettings(ctx)
	if err != nil {
		return err
	}
	if _, err := a.deps.Store.SetSharedSettings(ctx, actor, theirs); err != nil {
		return err
	}
	now, err := a.deps.Store.RawSettings(ctx)
	if err != nil {
		return err
	}
	a.applySettings(ctx, changedSettings(stored, now))
	return a.wakeSlowedHomes(ctx, before.FastHomes)
}

// useProvider makes one provider like that of another node. A name that is taken here by one of this computer's
// own stays as it is.
func (a *API) useProvider(ctx context.Context, actor string, item peerBackendSyncItem) error {
	old, err := a.deps.Store.GetBackend(ctx, item.Name)
	isNew := errors.Is(err, store.ErrNotFound)
	if err != nil && !isNew {
		return err
	}
	if !isNew && ownProvider(old) {
		return nil
	}
	b := a.peerBackendFromItem(item)
	if isNew {
		err = a.deps.Engine.AddBackend(ctx, actor, b)
	} else {
		a.preservePeerBackend(&b, old)
		b.Slots, b.CLIPath = item.Slots, old.CLIPath
		err = a.deps.Engine.UpdateBackend(ctx, actor, b)
	}
	if err != nil {
		return err
	}
	if err := a.deps.Store.SetBackendKey(ctx, actor, item.Name, item.APIKey); err != nil {
		return err
	}
	return a.switchProvider(ctx, actor, item.Name, old.Retired, item.Retired)
}

// switchProvider turns a provider on or off if it is not so already. Jobs that run on it finish.
func (a *API) switchProvider(ctx context.Context, actor, name string, isOff, off bool) error {
	if isOff == off {
		return nil
	}
	if !off {
		return a.deps.Engine.EnableBackend(ctx, actor, name)
	}
	_, err := a.deps.Engine.RetireBackend(ctx, actor, name, engine.RetireOptions{})
	return err
}

// dropProvider removes a provider that was removed on another node. One that a project here still names as its only
// choice stays, switched off.
func (a *API) dropProvider(ctx context.Context, actor, name string) error {
	b, err := a.deps.Store.GetBackend(ctx, name)
	if err != nil {
		return err
	}
	if err := a.switchProvider(ctx, actor, name, b.Retired, true); err != nil {
		return err
	}
	if err := a.deps.Engine.DeleteBackend(ctx, actor, name); !errors.Is(err, store.ErrConflict) {
		return err
	}
	return nil
}
