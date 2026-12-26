package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// providerAskFor is how long a page waits for another node's provider sign-in state or poll.
const providerAskDefault = 2 * time.Second

// providerStartAskFor is how long a page waits for another node's provider sign-in start.
const providerStartAskDefault = 20 * time.Second

const (
	providerLoginStatePath = "provider-logins/state"
	providerLoginStartPath = "provider-logins/start"
	providerLoginPollPath  = "provider-logins/poll"
)

type providerLoginAsk struct {
	Program string `json:"program"`
	Home    string `json:"home"`
	Node    string `json:"node,omitempty"`
}

func (a *API) registerProviderLogins(mux muxer) {
	mux.HandleFunc("GET /api/provider-logins/{program}/{home}", a.getProviderLoginState)
	mux.HandleFunc("POST /api/provider-logins/{program}/{home}/start", a.startProviderLogin)
	mux.HandleFunc("GET /api/provider-logins/{program}/{home}/poll", a.pollProviderLogin)
	mux.HandleFunc("POST /api/peer/provider-logins/state", a.receiveProviderLoginState)
	mux.HandleFunc("POST /api/peer/provider-logins/start", a.receiveProviderLoginStart)
	mux.HandleFunc("POST /api/peer/provider-logins/poll", a.receiveProviderLoginPoll)
}

func (a *API) getProviderLoginState(w http.ResponseWriter, r *http.Request) {
	ask := providerLoginAsk{
		Program: r.PathValue("program"),
		Home:    r.PathValue("home"),
		Node:    r.URL.Query().Get("node"),
	}
	wait := providerLoginWait(a.providerAskFor, providerAskDefault)
	a.serveProviderLogin(w, r, ask, providerLoginStatePath, wait)
}

func (a *API) startProviderLogin(w http.ResponseWriter, r *http.Request) {
	var ask providerLoginAsk
	if !decodeBody(w, r, &ask, true) {
		return
	}
	ask.Program = r.PathValue("program")
	ask.Home = r.PathValue("home")
	if ask.Node == "" {
		ask.Node = r.URL.Query().Get("node")
	}
	wait := providerLoginWait(a.providerStartAskFor, providerStartAskDefault)
	a.serveProviderLogin(w, r, ask, providerLoginStartPath, wait)
}

func (a *API) pollProviderLogin(w http.ResponseWriter, r *http.Request) {
	ask := providerLoginAsk{
		Program: r.PathValue("program"),
		Home:    r.PathValue("home"),
		Node:    r.URL.Query().Get("node"),
	}
	wait := providerLoginWait(a.providerAskFor, providerAskDefault)
	a.serveProviderLogin(w, r, ask, providerLoginPollPath, wait)
}

func (a *API) receiveProviderLoginState(w http.ResponseWriter, r *http.Request) {
	a.receiveProviderLogin(w, r, providerLoginStatePath)
}

func (a *API) receiveProviderLoginStart(w http.ResponseWriter, r *http.Request) {
	a.receiveProviderLogin(w, r, providerLoginStartPath)
}

func (a *API) receiveProviderLoginPoll(w http.ResponseWriter, r *http.Request) {
	a.receiveProviderLogin(w, r, providerLoginPollPath)
}

// providerLoginWait is how long a forwarded call waits: the set value, or the default when it is not set.
func providerLoginWait(set, fallback time.Duration) time.Duration {
	if set > 0 {
		return set
	}
	return fallback
}

// serveProviderLogin answers a page call on this node or passes it on to the paired node named in ask.
func (a *API) serveProviderLogin(w http.ResponseWriter, r *http.Request, ask providerLoginAsk, path string, wait time.Duration) {
	peer, local, err := a.providerNode(r.Context(), ask.Node)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !local {
		writeJSON(w, http.StatusOK, a.askProviderLogin(r.Context(), peer, path, ask, wait))
		return
	}
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	out, err := providerLoginLocal(r.Context(), sm, path, ask)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// receiveProviderLogin answers another node's provider sign-in call for this node.
func (a *API) receiveProviderLogin(w http.ResponseWriter, r *http.Request, path string) {
	if _, ok := a.clusterPeer(w, r); !ok {
		return
	}
	var ask providerLoginAsk
	if !decodeBody(w, r, &ask, false) {
		return
	}
	sm := a.managedSeatManager()
	if sm == nil {
		writeErr(w, errors.New("no seat manager configured"))
		return
	}
	out, err := providerLoginLocal(r.Context(), sm, path, ask)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// providerLoginLocal calls the seat manager for this node.
func providerLoginLocal(ctx context.Context, sm *SeatManager, path string, ask providerLoginAsk) (ProviderLogin, error) {
	switch path {
	case providerLoginStatePath:
		return sm.ProviderLoginState(ctx, ask.Program, ask.Home)
	case providerLoginStartPath:
		return sm.ProviderLoginStart(ctx, ask.Program, ask.Home)
	case providerLoginPollPath:
		return sm.ProviderLoginPoll(ctx, ask.Program, ask.Home)
	}
	return ProviderLogin{}, fmt.Errorf("unknown provider login call %q", path)
}

// providerNode says whether node is this node and, when it is not, which paired node it is.
func (a *API) providerNode(ctx context.Context, node string) (peer string, local bool, err error) {
	node = strings.TrimSpace(node)
	if node == "" || node == a.nodeName() {
		return "", true, nil
	}
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return "", false, err
	}
	for _, p := range peers {
		if !p.Enabled {
			continue
		}
		name, err := a.deps.Store.ClusterNodeName(ctx, p.Name)
		if err != nil {
			return "", false, err
		}
		if name == node {
			return p.Name, false, nil
		}
	}
	return "", false, store.Invalid("node", "no node named "+node)
}

// providerLoginNodes lists the nodes whose sign-in lines the Seats page shows: this one first, then enabled peers.
func (a *API) providerLoginNodes(ctx context.Context) ([]string, error) {
	self := a.nodeName()
	out := []string{self}
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(peers, func(x, y store.Peer) int { return strings.Compare(x.Name, y.Name) })
	seen := map[string]bool{self: true}
	for _, p := range peers {
		if !p.Enabled {
			continue
		}
		name, err := a.deps.Store.ClusterNodeName(ctx, p.Name)
		if err != nil {
			return nil, err
		}
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, nil
}

// askProviderLogin passes a provider sign-in call to a paired node; a node that does not answer is not answering.
func (a *API) askProviderLogin(ctx context.Context, peer, path string, ask providerLoginAsk, wait time.Duration) ProviderLogin {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var out ProviderLogin
	if err := a.moveCall(ctx, peer, path, ask, &out); err != nil {
		return ProviderLogin{State: "not_answering"}
	}
	return out
}
