package api

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// Two nodes are paired with a code: one invites, the other accepts and sends the key that both use from then on.
// The owner does that once for a new node. The nodes that it then hears of are introduced to it by the one that
// knows both (acquaint.go).

// invitationTime is how long a code can be used.
const invitationTime = 10 * time.Minute

// invitation makes a code with which a node can pair with this one under a name. The status goes with the error.
func (a *API) invitation(ctx context.Context, name string) (string, int, error) {
	if !validPeerName(name) {
		return "", http.StatusBadRequest, errors.New("a node's name has letters, digits, dots and dashes")
	}
	_, known := a.deps.Store.GetPeer(ctx, name)
	_, hasKey := a.deps.Store.InboundKeyHash(ctx, name)
	if known == nil || hasKey == nil {
		return "", http.StatusForbidden, fmt.Errorf("this node already knows one called %s", name)
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", http.StatusInternalServerError, err
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	if err := a.deps.Store.CreatePairingCode(ctx, name, sha256Hex(code), time.Now().Add(invitationTime).Unix()); err != nil {
		return "", http.StatusInternalServerError, err
	}
	return code, http.StatusOK, nil
}

// pairing is what this node needs to accept an invitation, and how the other one reaches it.
type pairing struct {
	Address string `json:"a_url"`
	Host    string `json:"a_host"` // the Host header for the address, when it is not the address's own
	Code    string `json:"code"`
	Name    string `json:"name"`
	OwnURL  string `json:"b_url"`
	OwnHost string `json:"host_header"`
	Build   string `json:"build"`
}

// peersAccept has this node join another one. One that has others already does not: it would drag them along.
func (a *API) peersAccept(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peers disabled"})
		return
	}
	ip := r.RemoteAddr
	if !peerLimiter.allow(ip) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "too many attempts; wait ten minutes"})
		return
	}
	var p pairing
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	if a.clusterOn(r.Context()) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "this node already works with others: get a code here and type it in on the new one"})
		return
	}
	if strings.TrimSpace(p.OwnURL) == "" {
		p.OwnURL = ownURL(r)
	}
	if strings.TrimSpace(p.OwnHost) == "" {
		p.OwnHost = r.Host
	}
	status, err := a.pairWith(r.Context(), p)
	if err == nil {
		status, err = http.StatusInternalServerError, a.joins(r.Context())
	}
	if err != nil {
		if status == http.StatusForbidden || status == http.StatusConflict {
			peerLimiter.recordFailure(ip)
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	peerLimiter.reset(ip)
	a.tellSoon()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// pairWith uses a code. The status goes with the error.
func (a *API) pairWith(ctx context.Context, p pairing) (int, error) {
	p.Name, p.Address, p.Code = strings.TrimSpace(p.Name), strings.TrimRight(strings.TrimSpace(p.Address), "/"), strings.TrimSpace(p.Code)
	if p.Address == "" || p.Code == "" || !validPeerName(p.Name) {
		return http.StatusBadRequest, errors.New("missing or invalid fields")
	}
	if _, err := a.deps.Store.GetPeer(ctx, p.Name); err == nil {
		return http.StatusForbidden, fmt.Errorf("this node already knows one called %s", p.Name)
	}
	key, err := genKey()
	if err != nil {
		return http.StatusInternalServerError, err
	}
	// The other node presents this key when it calls, and this one when it calls the other.
	if err := a.deps.Store.StoreInboundKey(ctx, p.Name, sha256Hex(key)); err != nil {
		return http.StatusInternalServerError, err
	}
	status, err := a.finishPairing(ctx, p, key)
	if err != nil {
		_ = a.deps.Store.DeleteInboundKey(ctx, p.Name)
		_ = a.forgetPeerKey(p.Name)
		_ = a.deletePeerKey(p.Name)
	}
	return status, err
}

func (a *API) finishPairing(ctx context.Context, p pairing, key string) (int, error) {
	if err := a.mirrorPeerKey(p.Name, key); err != nil {
		return http.StatusInternalServerError, err
	}
	host, status, err := a.offerKey(ctx, &p, key)
	if err != nil {
		return status, err
	}
	if err := a.writePeerKey(p.Name, key); err != nil {
		return http.StatusInternalServerError, err
	}
	err = a.deps.Store.UpsertPeer(ctx, store.Peer{Name: p.Name, BaseURL: p.Address, HostHeader: host, Enabled: true,
		Protocol: protocolVersion, RemoteBuild: p.Build, PairedAt: time.Now().Unix(), Delegable: []string{}})
	if err != nil {
		return http.StatusInternalServerError, err
	}
	return http.StatusOK, nil
}

// offerKey sends the code and the key to the node that invited, and returns the Host header it wants to be called
// with. Its answer never holds a key.
func (a *API) offerKey(ctx context.Context, p *pairing, key string) (string, int, error) {
	if p.Build == "" {
		p.Build = "dev"
	}
	var resp struct {
		OK         bool   `json:"ok"`
		Protocol   int    `json:"protocol"`
		HostHeader string `json:"host_header"`
	}
	body := map[string]any{"code": p.Code, "node_name": a.nodeName(), "base_url": strings.TrimSpace(p.OwnURL),
		"host_header": strings.TrimSpace(p.OwnHost), "key": key, "protocol": protocolVersion, "build": p.Build}
	client := &peerclient.Client{Peer: "pair:" + p.Name, Timeout: 30 * time.Second}
	if err := client.Do(ctx, http.MethodPost, p.Address+"/api/peer/pair", "", p.Host, body, &resp); err != nil || !resp.OK {
		return "", http.StatusForbidden, errors.New("the other node did not answer or did not take the code; a code works once, for ten minutes")
	}
	// A node that speaks another protocol gets no pair: an old one puts a live key in its answer.
	if resp.Protocol != protocolVersion {
		return "", http.StatusConflict, fmt.Errorf("peer speaks protocol %d; this node speaks %d, upgrade the older node", resp.Protocol, protocolVersion)
	}
	host := strings.TrimSpace(resp.HostHeader)
	if u, err := url.Parse(p.Address); err == nil && host == "" {
		host = u.Host
	}
	return host, http.StatusOK, nil
}
