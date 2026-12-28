package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Provider is an account without terminals on the Seats page: a key, or a program that AF starts for each job (R20).
// Every computer uses it at the same time, and has its own switch for it.
type Provider struct {
	Name    string           `json:"name"`
	Account string           `json:"account,omitempty"` // whose key it is, as the owner named it
	Beam    bool             `json:"beam,omitempty"`    // it is an account for Beam
	On      bool             `json:"on"`                // it may work for this computer
	Models  []string         `json:"models"`            // what it works with; empty while no role is given to it
	Seats   int              `json:"seats"`             // how many jobs it does at once
	Until   int64            `json:"until,omitempty"`   // when a used-up one is asked again, Unix ms
	Jobs    []engine.SeatJob `json:"jobs"`
	Node    string           `json:"node,omitempty"` // which node runs a peer provider
}

// providers are the accounts without terminals that are not retired.
func (a *API) providers(ctx context.Context) ([]Provider, error) {
	snap, err := a.deps.Store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	jobs, err := a.deps.Engine.ProviderJobs(ctx)
	if err != nil {
		return nil, err
	}
	usedUp, err := a.usedUpUntil(ctx)
	if err != nil {
		return nil, err
	}
	out := []Provider{}
	for _, b := range snap.Backends {
		if b.Retired || snap.IsSeat(b.Name) {
			continue
		}
		p := Provider{Name: b.Name, Account: b.Account, Beam: onlyBeam(b), On: !snap.Settings.ProvidersOff[b.Name],
			Models: modelsInUse(snap, b.Name), Seats: b.Slots, Until: usedUp[b.Name], Jobs: jobs[b.Name]}
		if p.Jobs == nil {
			p.Jobs = []engine.SeatJob{}
		}
		out = append(out, p)
	}
	return out, nil
}

// onlyBeam says that a provider has Beam and nothing else.
func onlyBeam(b store.Backend) bool {
	for _, m := range b.Models {
		if !strings.HasPrefix(strings.ToLower(m.Model), "beam") {
			return false
		}
	}
	return len(b.Models) > 0
}

// modelsInUse are the models of a provider that some role, in general or in a project, may be given to.
func modelsInUse(snap store.Snapshot, provider string) []string {
	out := []string{}
	for _, c := range snap.Candidates {
		if c.Backend == provider && !slices.Contains(out, c.Model) {
			out = append(out, c.Model)
		}
	}
	return out
}

// providerSwitch lets a provider work for a computer, or not.
type providerSwitch struct {
	Name string `json:"name"`
	Node string `json:"node"` // empty for this one
	On   bool   `json:"on"`
}

func (a *API) registerProviderSwitch(mux muxer) {
	mux.HandleFunc("PUT /api/providers/{name}/switch", a.putProviderSwitch)
	mux.HandleFunc("POST /api/peer/provider-switch", a.receiveProviderSwitch)
}

func (a *API) putProviderSwitch(w http.ResponseWriter, r *http.Request) {
	var ask providerSwitch
	if !decodeBody(w, r, &ask, false) {
		return
	}
	ask.Name = r.PathValue("name")
	var err error
	if ask.Node == "" || ask.Node == a.nodeName() {
		err = a.switchProviderHere(r.Context(), ask)
	} else {
		err = a.askNode(r.Context(), ask.Node, "provider-switch", ask, &struct{}{})
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	a.getHomes(w, r)
}

func (a *API) receiveProviderSwitch(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var ask providerSwitch
	if !decodeBody(w, r, &ask, false) {
		return
	}
	if err := a.switchProviderHere(r.Context(), ask); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct{}{})
}

// switchProviderHere changes the switch of this computer. Jobs that run already are finished.
func (a *API) switchProviderHere(ctx context.Context, ask providerSwitch) error {
	if _, err := a.deps.Store.GetBackend(ctx, ask.Name); err != nil {
		return err
	}
	if err := a.deps.Store.SwitchProviderHere(ctx, ask.Name, ask.On); err != nil {
		return err
	}
	a.deps.Engine.Wake()
	a.emit("state.changed", nil)
	return nil
}
