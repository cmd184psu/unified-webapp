// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerclient"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

type peerRateLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

var peerLimiter = &peerRateLimiter{failures: map[string][]time.Time{}}

func (r *peerRateLimiter) allow(ip string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-10 * time.Minute)
	var recent []time.Time
	for _, t := range r.failures[ip] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	r.failures[ip] = recent
	return len(recent) < 5
}

func (r *peerRateLimiter) recordFailure(ip string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failures[ip] = append(r.failures[ip], time.Now())
}

func (r *peerRateLimiter) reset(ip string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.failures, ip)
}

// peerNameRE is the only accepted peer name: it becomes a file name and a
// config key suffix, so a separator or a dot-only name never gets through.
var peerNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func validPeerName(name string) bool { return peerNameRE.MatchString(name) }

// protocolVersion is the only peer protocol this build speaks; the number lives
// with the client so the two halves of a handshake cannot drift apart.
const protocolVersion = peerclient.ProtocolVersion

func (a *API) registerPeers(mux muxer) {
	// Management (platform gate, module agentflow).
	mux.HandleFunc("PUT /api/peers/{name}/projects/{slug}/transfer", a.transferAccess)
	mux.HandleFunc("POST /api/peer/delegate/request", a.requestedMove)
	mux.HandleFunc("POST /api/peers/{name}/delegate", a.moveWork)
	mux.HandleFunc("POST /api/peer/delegate", a.receiveMove)
	a.registerPeerCancel(mux)
	mux.HandleFunc("POST /api/peer/delegate/placement", a.receivePlacement)
	mux.HandleFunc("POST /api/peer/delegate/preflight", a.transferPreflight)
	mux.HandleFunc("GET /api/peers", a.peersList)
	mux.HandleFunc("POST /api/peers/invite", a.peersInvite)
	mux.HandleFunc("POST /api/peers/accept", a.peersAccept)
	mux.HandleFunc("GET /api/peers/{name}/status", a.peerTest)
	mux.HandleFunc("POST /api/peers/{name}/rotate", a.peersRotate)
	mux.HandleFunc("DELETE /api/peers/{name}", a.peersRevoke)
	mux.HandleFunc("POST /api/peers/{name}/backends/sync", a.peerBackendsSyncToPeer)
	// Peer routes: pair is the only one allow-listed at the gate; unpair,
	// rotate and status require the presenting peer's inbound key, which is
	// also mirrored into auth.api_keys so the gate accepts it.
	mux.HandleFunc("POST /api/peer/pair", a.peerPair)
	mux.HandleFunc("POST /api/peer/unpair", a.peerUnpair)
	mux.HandleFunc("POST /api/peer/rotate", a.peerRotate)
	mux.HandleFunc("GET /api/peer/status", a.peerStatus)
	mux.HandleFunc("POST /api/peer/backends/sync", a.peerBackendsSync)
}

func (a *API) peersEnabled() bool {
	if a.deps.Store == nil {
		return false
	}
	s, err := a.deps.Store.GetSettings(context.Background())
	if err != nil {
		return false
	}
	return s.PeersEnabled
}

func (a *API) nodeName() string {
	if a.deps.Store != nil {
		if s, err := a.deps.Store.GetSettings(context.Background()); err == nil && s.NodeName != "" {
			return s.NodeName
		}
	}
	h, _ := os.Hostname()
	return h
}

func (a *API) dataDir() string {
	if a.deps.DataDir != "" {
		return a.deps.DataDir
	}
	if a.deps.Store != nil {
		return a.deps.Store.DataDir()
	}
	return ""
}

func (a *API) peerKeyPath(name string) string {
	// validPeerName already rules out separators; Base is belt and braces.
	return filepath.Join(a.dataDir(), "peers", filepath.Base(name)+".key")
}

func (a *API) writePeerKey(name, key string) error {
	if !validPeerName(name) {
		return os.ErrInvalid
	}
	dir := filepath.Join(a.dataDir(), "peers")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := a.peerKeyPath(name)
	f, err := os.CreateTemp(dir, ".peer-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(key); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (a *API) readPeerKey(name string) (string, error) {
	b, err := os.ReadFile(a.peerKeyPath(name))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func (a *API) deletePeerKey(name string) error {
	err := os.Remove(a.peerKeyPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// mirrorPeerKey records an inbound key hash in auth.api_keys so the platform
// gate accepts it. The local peer_inbound table remains the authority; a nil
// sink (tests, an unprotected deployment) just skips the mirror.
func (a *API) mirrorPeerKey(name, key string) error {
	if a.deps.PeerKeySink == nil {
		return nil
	}
	return a.deps.PeerKeySink(name, "sha256:"+sha256Hex(key))
}

func (a *API) forgetPeerKey(name string) error {
	if a.deps.PeerKeyDelete != nil {
		return a.deps.PeerKeyDelete(name)
	}
	return nil
}

var errPeerCredentialsChanged = errors.New("peer credentials changed")

func (a *API) revokeLocalPeer(ctx context.Context, name, presented string) error {
	a.peerCredentialMu.Lock()
	defer a.peerCredentialMu.Unlock()
	if presented != "" {
		old, err := a.deps.Store.InboundKeyHash(ctx, name)
		if err != nil {
			return err
		}
		if sha256Hex(presented) != old {
			return errPeerCredentialsChanged
		}
	}
	// Invalidate the native verifier even if a file or the platform mirror is
	// unavailable. Management can repeat this cleanup by name.
	if err := a.deps.Store.RevokePeer(ctx, name); err != nil {
		return err
	}
	a.forgetPeerBoard(name)
	return errors.Join(a.deletePeerKey(name), a.forgetPeerKey(name))
}

func (a *API) replacePeerKeys(ctx context.Context, name, expectedIn, expectedOut, newIn, newOut string) error {
	a.peerCredentialMu.Lock()
	defer a.peerCredentialMu.Unlock()
	oldIn, err := a.deps.Store.InboundKeyHash(ctx, name)
	if err != nil {
		return err
	}
	oldOut, err := a.readPeerKey(name)
	if err != nil {
		return err
	}
	if expectedIn != "" && sha256Hex(expectedIn) != oldIn || expectedOut != "" && expectedOut != oldOut {
		return errPeerCredentialsChanged
	}
	if err := a.writePeerKey(name, newOut); err != nil {
		return err
	}
	if err := a.deps.Store.StoreInboundKey(ctx, name, sha256Hex(newIn)); err != nil {
		return errors.Join(err, a.writePeerKey(name, oldOut))
	}
	if err := a.mirrorPeerKey(name, newIn); err != nil {
		dbErr := a.deps.Store.StoreInboundKey(ctx, name, oldIn)
		fileErr := a.writePeerKey(name, oldOut)
		mirrorErr := a.deps.PeerKeySink(name, "sha256:"+oldIn)
		return errors.Join(err, dbErr, fileErr, mirrorErr)
	}
	return nil
}

func (a *API) peersList(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peers disabled"})
		return
	}
	peers, err := a.deps.Store.ListPeers(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// Never key material.
	out := []map[string]any{}
	for _, p := range peers {
		pairingID := ""
		if h, err := a.deps.Store.InboundKeyHash(r.Context(), p.Name); err == nil {
			pairingID = seatPairingID(h)
		}
		out = append(out, map[string]any{
			"name":                 p.Name,
			"base_url":             p.BaseURL,
			"host_header":          p.HostHeader,
			"enabled":              p.Enabled,
			"protocol":             p.Protocol,
			"remote_build":         p.RemoteBuild,
			"paired_at":            p.PairedAt,
			"last_seen":            p.LastSeen,
			"last_ok":              p.LastOK,
			"last_error":           p.LastError,
			"insecure_skip_verify": p.InsecureSkipVerify,
			"delegable":            p.Delegable,
			"seat_pairing_id":      pairingID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"peers": out})
}

func (a *API) peersInvite(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peers disabled"})
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name required"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if !validPeerName(name) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid name"})
		return
	}
	if _, err := a.deps.Store.GetPeer(r.Context(), name); err == nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if _, err := a.deps.Store.InboundKeyHash(r.Context(), name); err == nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}
	code := base64.RawURLEncoding.EncodeToString(buf)
	expires := time.Now().Add(10 * time.Minute).Unix()
	if err := a.deps.Store.CreatePairingCode(r.Context(), name, sha256Hex(code), expires); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	aURL := scheme + "://" + r.Host
	writeJSON(w, http.StatusOK, map[string]any{"code": code, "a_url": aURL})
}

func (a *API) peersAccept(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "peers disabled"})
		return
	}
	ip := r.RemoteAddr
	if !peerLimiter.allow(ip) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	var req struct {
		AURL     string `json:"a_url"`
		Code     string `json:"code"`
		Name     string `json:"name"`
		BURL     string `json:"b_url"`
		HostHdr  string `json:"host_header"`
		Build    string `json:"build"`
		NodeName string `json:"node_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	localName := strings.TrimSpace(req.Name)
	if strings.TrimSpace(req.AURL) == "" || strings.TrimSpace(req.Code) == "" || !validPeerName(localName) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing or invalid fields"})
		return
	}
	if _, err := a.deps.Store.GetPeer(r.Context(), localName); err == nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		peerLimiter.recordFailure(ip)
		return
	}
	bURL := strings.TrimSpace(req.BURL)
	if bURL == "" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		bURL = scheme + "://" + r.Host
	}
	// B's inbound key: A presents K_B when it calls B.
	kb, err := genKey()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}
	if err := a.deps.Store.StoreInboundKey(r.Context(), localName, sha256Hex(kb)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	cleanup := func() {
		_ = a.deps.Store.DeleteInboundKey(r.Context(), localName)
		a.forgetPeerKey(localName)
	}
	if err := a.mirrorPeerKey(localName, kb); err != nil {
		cleanup()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	hostHeader := strings.TrimSpace(req.HostHdr)
	if hostHeader == "" {
		hostHeader = r.Host
	}
	build := req.Build
	if build == "" {
		build = "dev"
	}
	// A stores B's host header from this body; it was omitted before, so A
	// could never reach B through a proxy.
	client := &peerclient.Client{Peer: "pair:" + localName, Timeout: 30 * time.Second}
	var resp struct {
		OK         bool   `json:"ok"`
		Node       string `json:"node"`
		BaseURL    string `json:"base_url"`
		Protocol   int    `json:"protocol"`
		HostHeader string `json:"host_header"`
	}
	body := map[string]any{
		"code":        req.Code,
		"node_name":   a.nodeName(),
		"base_url":    bURL,
		"host_header": hostHeader,
		"key":         kb,
		"protocol":    protocolVersion,
		"build":       build,
	}
	pairURL := strings.TrimRight(req.AURL, "/") + "/api/peer/pair"
	if err := client.Do(r.Context(), http.MethodPost, pairURL, "", "", body, &resp); err != nil {
		cleanup()
		peerLimiter.recordFailure(ip)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if !resp.OK {
		cleanup()
		peerLimiter.recordFailure(ip)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	// The answer must speak this protocol: a node that still speaks 1 puts a
	// live key in this body, so the pair is dropped rather than trusted. The
	// keys minted here go with it.
	if resp.Protocol != protocolVersion {
		cleanup()
		peerLimiter.recordFailure(ip)
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "peer speaks protocol " + strconv.Itoa(resp.Protocol) + "; this node speaks " + strconv.Itoa(protocolVersion) + ", upgrade the older node",
		})
		return
	}
	// A never sends a key back. B's outbound key for A is the same key B
	// minted and sent, which A stored as its inbound hash.
	if err := a.writePeerKey(localName, kb); err != nil {
		cleanup()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// B's row for A carries the Host header B must send to A, which A returns
	// in the pair response. Older peers omit it, so fall back to the A URL.
	aHostHeader := strings.TrimSpace(resp.HostHeader)
	if aHostHeader == "" {
		if u, err := url.Parse(req.AURL); err == nil {
			aHostHeader = u.Host
		}
	}
	now := time.Now().Unix()
	peer := store.Peer{
		Name:        localName,
		BaseURL:     strings.TrimRight(req.AURL, "/"),
		HostHeader:  aHostHeader,
		Enabled:     true,
		Protocol:    protocolVersion,
		RemoteBuild: build,
		PairedAt:    now,
		Delegable:   []string{},
	}
	if err := a.deps.Store.UpsertPeer(r.Context(), peer); err != nil {
		cleanup()
		a.deletePeerKey(localName)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	peerLimiter.reset(ip)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *API) peerPair(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	ip := r.RemoteAddr
	if !peerLimiter.allow(ip) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	var req struct {
		Code     string `json:"code"`
		NodeName string `json:"node_name"`
		BaseURL  string `json:"base_url"`
		HostHdr  string `json:"host_header"`
		Key      string `json:"key"`
		Protocol int    `json:"protocol"`
		Build    string `json:"build"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	if strings.TrimSpace(req.Code) == "" || strings.TrimSpace(req.Key) == "" || strings.TrimSpace(req.BaseURL) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing fields"})
		return
	}
	// Checked before the code is consumed, so a refused handshake does not burn
	// the invite. A node that does not say 2 gets no pair: it would expect a key
	// back in the answer, and this node never sends one.
	if req.Protocol != protocolVersion {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "peer speaks protocol " + strconv.Itoa(req.Protocol) + "; this node speaks " + strconv.Itoa(protocolVersion) + ", upgrade the older node",
		})
		return
	}
	name, err := a.deps.Store.ConsumePairingCode(r.Context(), sha256Hex(req.Code))
	if err != nil {
		peerLimiter.recordFailure(ip)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if !validPeerName(name) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if _, err := a.deps.Store.GetPeer(r.Context(), name); err == nil {
		peerLimiter.recordFailure(ip)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden"})
		return
	}
	if err := a.writePeerKey(name, req.Key); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// One key per pair, both directions: the key B sent in this request is the
	// key it presents, so A stores that key's hash as the inbound key and
	// never has to hand a key back in the response (S3).
	if err := a.deps.Store.StoreInboundKey(r.Context(), name, sha256Hex(req.Key)); err != nil {
		a.deletePeerKey(name)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := a.mirrorPeerKey(name, req.Key); err != nil {
		a.deletePeerKey(name)
		_ = a.deps.Store.DeleteInboundKey(r.Context(), name)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	now := time.Now().Unix()
	peer := store.Peer{
		Name:        name,
		BaseURL:     strings.TrimRight(req.BaseURL, "/"),
		HostHeader:  req.HostHdr,
		Enabled:     true,
		Protocol:    protocolVersion,
		RemoteBuild: req.Build,
		PairedAt:    now,
		Delegable:   []string{},
	}
	if err := a.deps.Store.UpsertPeer(r.Context(), peer); err != nil {
		a.deletePeerKey(name)
		_ = a.deps.Store.DeleteInboundKey(r.Context(), name)
		a.forgetPeerKey(name)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	peerLimiter.reset(ip)
	// No key in the answer: B already holds the only key of this pair, the one
	// it sent, and A stored that same key's hash. The response confirms who A
	// is and nothing more.
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"node":        a.nodeName(),
		"base_url":    scheme + "://" + r.Host,
		"protocol":    protocolVersion,
		"host_header": r.Host,
	})
}

// peerUnpair is authenticated by the presenting peer key; it never matches by
// base_url (an unauthenticated caller could otherwise remove a peer).
func (a *API) peerUnpair(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	presented := extractBearer(r)
	name, ok := a.deps.Store.ValidateInboundKey(r.Context(), presented)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if err := a.revokeLocalPeer(r.Context(), name, presented); err != nil {
		if errors.Is(err, errPeerCredentialsChanged) || errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "local peer revocation incomplete; retry using peer management"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// peerRotate swaps both halves with the peer. The caller (the peer) presents
// its current outbound key; this side stores the new inbound hash for that key
// and the new outbound key it should use for the caller. No key is echoed.
func (a *API) peerRotate(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	name, ok := a.deps.Store.ValidateInboundKey(r.Context(), extractBearer(r))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var req struct {
		Inbound  string `json:"inbound_key"`
		Outbound string `json:"outbound_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	if strings.TrimSpace(req.Inbound) == "" || strings.TrimSpace(req.Outbound) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing fields"})
		return
	}
	if err := a.replacePeerKeys(r.Context(), name, extractBearer(r), "", req.Inbound, req.Outbound); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "local peer rotation failed; verify the pair before retrying"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *API) peersRevoke(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	name := r.PathValue("name")
	if name == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) > 0 {
			name = parts[len(parts)-1]
		}
	}
	if !validPeerName(name) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	// Tell the other side best-effort. Its unpair validates the key we send.
	if p, err := a.deps.Store.GetPeer(r.Context(), name); err == nil {
		client := &peerclient.Client{Peer: name, Timeout: 10 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}
		url := strings.TrimRight(p.BaseURL, "/") + "/api/peer/unpair"
		key, _ := a.readPeerKey(name)
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		body := map[string]any{"base_url": scheme + "://" + r.Host}
		_ = client.Do(r.Context(), http.MethodPost, url, key, p.HostHeader, body, nil)
	}
	if err := a.revokeLocalPeer(r.Context(), name, ""); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "local peer revocation incomplete; retry using peer management"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// peersRotate is the management rotate: both halves change, the peer is
// notified, and the response carries no key.
func (a *API) peersRotate(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	name := r.PathValue("name")
	if name == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) > 0 {
			name = parts[len(parts)-1]
		}
	}
	if !validPeerName(name) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	p, err := a.deps.Store.GetPeer(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	oldOut, err := a.readPeerKey(name)
	if err != nil || oldOut == "" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "no outbound key for peer"})
		return
	}
	newOut, err := genKey()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}
	newIn, err := genKey()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal"})
		return
	}
	client := &peerclient.Client{Peer: name, Timeout: 15 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify}
	url := strings.TrimRight(p.BaseURL, "/") + "/api/peer/rotate"
	body := map[string]any{"inbound_key": newOut, "outbound_key": newIn}
	if err := client.Do(r.Context(), http.MethodPost, url, oldOut, p.HostHeader, body, nil); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "peer did not accept the rotation: " + err.Error()})
		return
	}
	if err := a.replacePeerKeys(r.Context(), name, "", oldOut, newIn, newOut); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "peer accepted rotation but local rotation failed; re-pair both nodes"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *API) peerTest(w http.ResponseWriter, r *http.Request) {
	if !a.peersEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	name := r.PathValue("name")
	if name == "" {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		if len(parts) >= 2 {
			name = parts[len(parts)-2]
		}
	}
	p, err := a.deps.Store.GetPeer(r.Context(), name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	st, err := a.fetchPeerStatus(r.Context(), p)
	if err != nil {
		issue, _ := peerVisibilityIssue(err)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": issue})
		return
	}
	if st.Protocol != protocolVersion {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "error": "peer speaks protocol " + strconv.Itoa(st.Protocol) + "; upgrade the older node",
		})
		return
	}
	if st.Visibility == nil || st.Visibility.Version != peerclient.VisibilityVersion {
		st.Projects, st.Delegable, st.Visibility = nil, nil, nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": st})
}

func (a *API) fetchPeerStatus(ctx context.Context, p store.Peer) (peerclient.PeerStatus, error) {
	var st peerclient.PeerStatus
	key, err := a.readPeerKey(p.Name)
	if err != nil || key == "" {
		return st, &peerclient.HTTPError{StatusCode: http.StatusUnauthorized}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := &peerclient.Client{Peer: p.Name, Timeout: 10 * time.Second, InsecureSkipVerify: p.InsecureSkipVerify, StatusReadLimit: 4 << 20}
	url := strings.TrimRight(p.BaseURL, "/") + "/api/peer/status"
	err = client.Do(ctx, http.MethodGet, url, key, p.HostHeader, nil, &st)
	return st, err
}

// PollPeersOnce refreshes contact and snapshots for each enabled peer.
func (a *API) PollPeersOnce(ctx context.Context) {
	if !a.peersEnabled() {
		a.peerMu.Lock()
		a.peerBoardCache = nil
		a.peerMu.Unlock()
		return
	}
	a.recoverMoves(ctx)
	peers, err := a.deps.Store.ListPeers(ctx)
	if err != nil {
		return
	}
	for _, p := range peers {
		if !p.Enabled {
			a.forgetPeerBoard(p.Name)
			continue
		}
		st, err := a.fetchPeerStatus(ctx, p)
		now := time.Now().Unix()
		if err != nil {
			issue, retain := peerVisibilityIssue(err)
			delegable := p.Delegable
			if !retain {
				delegable = nil
			}
			_ = a.deps.Store.UpdatePeerStatus(ctx, p.Name, now, p.LastOK, issue, p.RemoteBuild, p.Protocol, delegable)
			a.rememberPeerBoard(p, nil, issue, retain)
			continue
		}
		if st.Protocol != protocolVersion {
			issue := "peer speaks protocol " + strconv.Itoa(st.Protocol) + "; upgrade the older node"
			_ = a.deps.Store.UpdatePeerStatus(ctx, p.Name, now, p.LastOK, issue, st.Build, st.Protocol, nil)
			a.rememberPeerBoard(p, nil, issue, false)
			continue
		}
		if st.Visibility == nil || st.Visibility.Version != peerclient.VisibilityVersion {
			issue := "Upgrade peer to see its scoped project board"
			_ = a.deps.Store.UpdatePeerStatus(ctx, p.Name, now, now, "", st.Build, st.Protocol, nil)
			a.rememberPeerBoard(p, nil, issue, false)
			continue
		}
		_ = a.deps.Store.UpdatePeerStatus(ctx, p.Name, now, now, "", st.Build, st.Protocol, st.Delegable)
		a.rememberPeerBoard(p, &st, "", false)
	}
}

// RunPeerPoller polls peers at the configured interval until ctx ends. It
// re-reads the interval every few seconds, so a changed setting applies at once
// instead of after the old interval has run out.
func (a *API) RunPeerPoller(ctx context.Context) {
	last := time.Now()
	for {
		secs := 60
		if a.deps.Store != nil {
			if s, err := a.deps.Store.GetSettings(ctx); err == nil && s.PeerPollSeconds > 0 {
				secs = s.PeerPollSeconds
			}
		}
		wait := time.Duration(secs) * time.Second
		if wait > 5*time.Second {
			wait = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
			if time.Since(last) < time.Duration(secs)*time.Second {
				continue
			}
			last = time.Now()
			a.PollPeersOnce(ctx)
			a.PollPeerResults(ctx)
			a.retryCancelNotices(ctx)
		}
	}
}

func (a *API) peerStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	name, ok := a.deps.Store.ValidateInboundKey(ctx, extractBearer(r))
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: "unauthorized"})
		return
	}
	p, err := a.deps.Store.GetPeer(ctx, name)
	if !a.peersEnabled() || err != nil || !p.Enabled {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "peer is disabled"})
		return
	}
	visibility, err := a.localVisibility(ctx)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "peer status unavailable"})
		return
	}
	projects, err := a.deps.Store.PeerProjects(ctx, name)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "peer status unavailable"})
		return
	}
	legacy := []map[string]any{}
	for _, slug := range projects {
		p, err := a.visibilityProject(ctx, slug)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "peer status unavailable"})
			return
		}
		allowed, err := a.deps.Store.PeerProjectAllowed(ctx, name, slug)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "peer status unavailable"})
			return
		}
		if !allowed {
			continue
		}
		visibility.Projects = append(visibility.Projects, p)
		legacy = append(legacy, legacyPeerProject(p))
	}
	delegable := make([]string, 0, len(visibility.Projects))
	for _, project := range visibility.Projects {
		delegable = append(delegable, project.Slug)
	}
	legacyLoad, legacyDisk := 0.0, 0.0
	if visibility.Host.Load1m != nil {
		legacyLoad = *visibility.Host.Load1m
	}
	if visibility.Host.DiskFree != nil {
		legacyDisk = float64(*visibility.Host.DiskFree) / (1 << 30)
	}
	st := map[string]any{
		"protocol":  protocolVersion,
		"node":      a.nodeName(),
		"build":     "dev",
		"schema":    schemaVersion(a.deps.Store),
		"time":      time.Now().Unix(),
		"accepting": visibility.Blocker == "",
		"load": map[string]any{
			"1m":      legacyLoad,
			"cores":   visibility.Host.Cores,
			"free_gb": legacyDisk,
		},
		"backends":   visibility.Capacity,
		"projects":   legacy,
		"delegable":  delegable,
		"visibility": visibility,
	}
	// rest_until maps "backend\x00model" to the rest end so a peer's 429 does not
	// burn the other node's tries (AF-25).
	restUntil := map[string]int64{}
	if rs, err := a.deps.Store.ModelRests(r.Context()); err == nil {
		now := time.Now().UnixMilli()
		for _, mr := range rs {
			if mr.Until > now {
				restUntil[mr.Backend+"\x00"+mr.Model] = mr.Until
			}
		}
	}
	st["rest_until"] = restUntil
	writeJSON(w, http.StatusOK, st)
}

// peerBackendStatus counts running stages per backend and lists rest ends.
func (a *API) peerBackendStatus(ctx context.Context) (map[string]int, map[string][]int64, *int) {
	running := map[string]int{}
	rest := map[string][]int64{}
	var executing *int
	db := a.deps.Store.DB()
	if db == nil {
		return running, rest, executing
	}
	if rows, err := db.QueryContext(ctx, `SELECT backend, COUNT(*) FROM stages WHERE state = 'running' GROUP BY backend`); err == nil {
		count, valid := 0, true
		for rows.Next() {
			var name string
			var n int
			if err := rows.Scan(&name, &n); err != nil {
				valid = false
				break
			}
			running[name] = n
			count += n
		}
		if valid && rows.Err() == nil {
			executing = &count
		}
		rows.Close()
	}
	if rows, err := db.QueryContext(ctx, `SELECT backend, until FROM model_rest WHERE until > ? ORDER BY until`, time.Now().UnixMilli()); err == nil {
		defer rows.Close()
		for rows.Next() {
			var name string
			var until int64
			if rows.Scan(&name, &until) == nil {
				rest[name] = append(rest[name], until)
			}
		}
	}
	return running, rest, executing
}

// legacyPeerProject retains the PEER-1 status shape for scoped callers.
func legacyPeerProject(project peerclient.VisibilityProject) map[string]any {
	state := model.RunStopped
	openEfforts, openTasks, running := 0, 0, 0
	for _, effort := range project.Efforts {
		if !model.IsActiveEffortStatus(effort.Status) {
			continue
		}
		openEfforts++
		state = effort.RunState
		openTasks += effort.Progress["total"] - effort.Progress["passed"] - effort.Progress["overridden"]
		running += effort.Progress["running"]
	}
	return map[string]any{
		"slug": project.Slug, "run_state": state, "running_stages": running,
		"open_efforts": openEfforts, "open_tasks": openTasks,
	}
}

func extractBearer(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if strings.HasPrefix(auth, prefix) {
		return strings.TrimPrefix(auth, prefix)
	}
	return r.Header.Get("X-API-Key")
}

func genKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func schemaVersion(s *store.Store) int {
	if s == nil {
		return 0
	}
	var v int
	_ = s.DB().QueryRow(`SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&v)
	return v
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// seatPairingID derives a stable, one-way id from a pairing's key hash.
func seatPairingID(keyHash string) string {
	return sha256Hex(keyHash)
}
