package api

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
	"cmd184psu/unified-webapp/internal/platform/config"
)

type peerBoardNode struct {
	Peer       string                 `json:"peer,omitempty"`
	Name       string                 `json:"name"`
	LastOK     int64                  `json:"last_ok,omitempty"`
	Stale      bool                   `json:"stale"`
	Issue      string                 `json:"issue,omitempty"`
	Visibility *peerclient.Visibility `json:"visibility,omitempty"`
}

type peerBoardView struct {
	Local peerBoardNode   `json:"local"`
	Peers []peerBoardNode `json:"peers"`
}

// peerRouteMux keeps a paired transport key out of operator routes. The
// server's platform gate still authenticates operator and peer requests.
type peerRouteMux struct {
	muxer
	api *API
}

func (m peerRouteMux) HandleFunc(pattern string, next func(http.ResponseWriter, *http.Request)) {
	_, path, _ := strings.Cut(pattern, " ")
	if strings.HasPrefix(path, "/api/peer/") {
		m.muxer.HandleFunc(pattern, next)
		return
	}
	m.muxer.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if p, ok := auth.PrincipalFromContext(r.Context()); ok && p.Method == "apikey" && config.EffectiveKeyPurpose(p.Subject, p.APIKeyPurpose) != config.APIKeyOperator {
			writeJSON(w, http.StatusForbidden, errorBody{Error: "peer keys are limited to peer routes"})
			return
		}
		s := m.api.deps.Store
		if s != nil && extractBearer(r) != "" {
			if _, ok := s.ValidateInboundKey(r.Context(), extractBearer(r)); ok {
				writeJSON(w, http.StatusForbidden, errorBody{Error: "peer keys are limited to peer routes"})
				return
			}
		}
		next(w, r)
	})
}

func (a *API) registerPeerVisibility(mux muxer) {
	mux.HandleFunc("GET /api/peer-board", a.peerBoard)
	mux.HandleFunc("GET /api/peers/{name}/projects", a.peerProjectGrants)
	mux.HandleFunc("PUT /api/peers/{name}/projects/{slug}", a.putPeerProjectGrant)
}

func (a *API) peerProjectGrants(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return
	}
	name := r.PathValue("name")
	if _, err := a.deps.Store.GetPeer(r.Context(), name); err != nil {
		writeErr(w, err)
		return
	}
	projects, err := a.deps.Store.PeerProjects(r.Context(), name)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"projects": projects})
}

func (a *API) putPeerProjectGrant(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return
	}
	var body struct {
		Allowed *bool `json:"allowed"`
	}
	if !decodeBody(w, r, &body, false) {
		return
	}
	if body.Allowed == nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "required", Field: "allowed"})
		return
	}
	if err := a.deps.Store.SetPeerProjectAccess(r.Context(), actorOf(r), r.PathValue("name"), r.PathValue("slug"), *body.Allowed); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// peerBoard serves the last snapshots from the existing peer poller. Browser
// refreshes do not call the remote hosts and cannot carry a peer credential.
func (a *API) peerBoard(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	settings, err := a.deps.Store.GetSettings(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !settings.PeersEnabled {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "peers disabled"})
		return
	}
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	local, err := a.localVisibility(ctx)
	if err != nil {
		writeErr(w, err)
		return
	}
	view := peerBoardView{
		Local: peerBoardNode{Name: a.nodeName(), Visibility: &local},
		Peers: []peerBoardNode{},
	}
	a.peerMu.Lock()
	for _, p := range peers {
		node, seen := a.peerBoardCache[p.Name]
		if !p.Enabled {
			delete(a.peerBoardCache, p.Name)
			continue
		}
		if !seen {
			node = peerBoardNode{Peer: p.Name, Name: p.Name, Stale: true, Issue: "Awaiting contact"}
		}
		grace := max(15*time.Second, 3*time.Duration(settings.PeerPollSeconds)*time.Second)
		if !node.Stale && node.LastOK > 0 && time.Since(time.Unix(node.LastOK, 0)) > grace {
			node.Stale, node.Issue = true, "No recent peer contact"
		}
		view.Peers = append(view.Peers, node)
	}
	a.peerMu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

// Both local boards and authenticated status share a sample for one node.
func (a *API) localVisibility(ctx context.Context) (peerclient.Visibility, error) {
	a.peerSampleMu.Lock()
	defer a.peerSampleMu.Unlock()
	if at := a.peerSample.Host.SampledAt; at > 0 && time.Since(time.UnixMilli(at)) < 5*time.Second {
		return a.peerSample, nil
	}
	v := peerclient.Visibility{
		Version:      peerclient.VisibilityVersion,
		Platform:     runtime.GOOS,
		Architecture: runtime.GOARCH,
		Capabilities: []string{"Read-only project board"},
		Capacity:     []peerclient.VisibilityBackend{},
		Projects:     []peerclient.VisibilityProject{},
	}
	hold, err := a.deps.Store.ServiceHold(ctx)
	if err != nil {
		return v, err
	}
	switch {
	case hold.Active:
		v.Blocker = "Service held. Check service controls on this host."
	case a.deps.Engine != nil && a.deps.Engine.DiskLow(ctx):
		v.Blocker = "Disk space below the dispatch threshold."
	}
	running, rest, executing := a.peerBackendStatus(ctx)
	backends, err := a.deps.Store.ListBackends(ctx)
	if err != nil {
		return v, err
	}
	for _, b := range backends {
		if !b.Retired {
			var active *int
			if executing != nil {
				n := running[b.Name]
				active = &n
			}
			v.Capacity = append(v.Capacity, peerclient.VisibilityBackend{Name: b.Name, Slots: b.Slots, Running: active, RestUntil: append([]int64{}, rest[b.Name]...)})
		}
	}
	v.Host = a.samplePeerCapacity(ctx, executing)
	a.peerSample = v
	return v, nil
}

func (a *API) visibilityProject(ctx context.Context, slug string) (peerclient.VisibilityProject, error) {
	p := peerclient.VisibilityProject{Slug: slug, Efforts: []peerclient.VisibilityEffort{}}
	efforts, err := a.deps.Store.PeerBoardEfforts(ctx, slug)
	if err != nil {
		return p, err
	}
	for _, ef := range efforts {
		data := peerclient.VisibilityEffort{
			ID: ef.ID, Title: ef.Title, Status: ef.Status, RunState: ef.RunState,
			Progress: map[string]int{}, Blockers: []peerclient.VisibilityBlock{},
		}
		if a.deps.Engine != nil {
			if ef.Status == model.EffortRunning || ef.Status == model.EffortPaused {
				data.RunState = a.deps.Engine.Runs().State(slug)
			}
			status, err := a.deps.Engine.TaskStatuses(ctx, slug, ef.ID)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return p, err
			}
			data.Progress["total"] = len(status)
			for key, state := range status {
				data.Progress[string(state)]++
				if state.Halted() {
					data.Blockers = append(data.Blockers, peerclient.VisibilityBlock{Task: key, Kind: string(state)})
				}
			}
			waiting, err := a.deps.Store.PeerWaitingTasks(ctx, ef.ID)
			if err != nil {
				return p, err
			}
			for _, key := range waiting {
				state := status[key]
				if state == model.StatusReady || state == model.StatusRepair {
					data.Blockers = append(data.Blockers, peerclient.VisibilityBlock{Task: key, Kind: "waiting"})
				}
			}
			pending, err := a.deps.Store.PendingPeerDependencies(ctx, ef.ID)
			if err != nil {
				return p, err
			}
			for key := range pending {
				if status[key] == model.StatusBlocked {
					data.Blockers = append(data.Blockers, peerclient.VisibilityBlock{Task: key, Kind: "awaiting_peer_result"})
				}
			}
			sort.Slice(data.Blockers, func(i, j int) bool { return data.Blockers[i].Task < data.Blockers[j].Task })
			if len(data.Blockers) > 20 {
				data.Blockers = data.Blockers[:20]
			}
		}
		switch ef.Status {
		case model.EffortDraft, model.EffortPlanReady, model.EffortQueueDraft, model.EffortPaused:
			data.Blockers = append(data.Blockers, peerclient.VisibilityBlock{Kind: ef.Status})
		}
		result, err := a.deps.Store.EffortPeerResult(ctx, ef.ID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return p, err
		}
		if err == nil {
			data.ResultState = result.State
			if result.Blocker != "" {
				data.Blockers = append(data.Blockers, peerclient.VisibilityBlock{Kind: result.Blocker})
			}
		}
		p.Efforts = append(p.Efforts, data)
	}
	return p, nil
}

func (a *API) rememberPeerBoard(p store.Peer, st *peerclient.PeerStatus, issue string, retain bool) {
	a.peerMu.Lock()
	if a.peerBoardCache == nil {
		a.peerBoardCache = map[string]peerBoardNode{}
	}
	node := peerBoardNode{Peer: p.Name, Name: p.Name, Stale: true, Issue: issue}
	if retain {
		if previous, ok := a.peerBoardCache[p.Name]; ok {
			node.Name, node.LastOK, node.Visibility = previous.Name, previous.LastOK, previous.Visibility
		}
	}
	if st != nil {
		node.Name, node.LastOK, node.Visibility = st.Node, time.Now().Unix(), st.Visibility
		node.Stale = false
	}
	a.peerBoardCache[p.Name] = node
	a.peerMu.Unlock()
	a.emit("peer_visibility.update", nil)
}

func peerVisibilityIssue(err error) (issue string, retain bool) {
	var response *peerclient.HTTPError
	if errors.As(err, &response) {
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return "Peer no longer authorizes this connection", false
		}
	}
	return "Peer is unreachable or its status is unavailable", true
}

func (a *API) forgetPeerBoard(name string) {
	a.peerMu.Lock()
	delete(a.peerBoardCache, name)
	a.peerMu.Unlock()
}
