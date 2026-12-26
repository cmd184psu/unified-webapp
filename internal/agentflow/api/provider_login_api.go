package api

import (
	"context"
	"net/http"
	"time"
)

// providerAskFor is how long a page waits for another node's provider sign-in state or poll.
const providerAskDefault = 2 * time.Second

// providerStartAskFor is how long a page waits for another node's provider sign-in start.
const providerStartAskDefault = 20 * time.Second

type providerLoginAsk struct {
	Program string `json:"program"`
	Home    string `json:"home"`
	Node    string `json:"node,omitempty"`
}

func (a *API) registerProviderLogins(mux muxer) {}

func (a *API) getProviderLoginState(w http.ResponseWriter, r *http.Request) {}

func (a *API) startProviderLogin(w http.ResponseWriter, r *http.Request) {}

func (a *API) pollProviderLogin(w http.ResponseWriter, r *http.Request) {}

func (a *API) receiveProviderLoginState(w http.ResponseWriter, r *http.Request) {}

func (a *API) receiveProviderLoginStart(w http.ResponseWriter, r *http.Request) {}

func (a *API) receiveProviderLoginPoll(w http.ResponseWriter, r *http.Request) {}

func (a *API) providerNode(ctx context.Context, node string) (peer string, local bool, err error) {
	return "", true, nil
}

func (a *API) providerLoginNodes(ctx context.Context) ([]string, error) {
	return nil, nil
}

func (a *API) askProviderLogin(ctx context.Context, peer, path string, ask providerLoginAsk, wait time.Duration) ProviderLogin {
	return ProviderLogin{}
}
