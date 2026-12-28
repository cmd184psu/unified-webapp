package api

import (
	"context"
	"slices"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Provider is an account without terminals on the Seats page: a key, or a program that AF starts for each job (R20).
type Provider struct {
	Name   string           `json:"name"`
	Models []string         `json:"models"`          // what it works with; empty while no role is given to it
	Seats  int              `json:"seats"`           // how many jobs it does at once
	Until  int64            `json:"until,omitempty"` // when a used-up one is asked again, Unix ms
	Jobs   []engine.SeatJob `json:"jobs"`
	Node   string           `json:"node,omitempty"` // which node runs a peer provider
}

// providers are the accounts without terminals that are switched on.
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
		p := Provider{Name: b.Name, Models: modelsInUse(snap, b.Name), Seats: b.Slots, Until: usedUp[b.Name], Jobs: jobs[b.Name]}
		if p.Jobs == nil {
			p.Jobs = []engine.SeatJob{}
		}
		out = append(out, p)
	}
	return out, nil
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
