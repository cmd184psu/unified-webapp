// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func enablePeers(t *testing.T, e *env) {
	t.Helper()
	err := e.st.UpdateSettings(t.Context(), "test", map[string]string{"peers_enabled": "on"})
	if err != nil {
		t.Fatal(err)
	}
}

func postJSON(url string, v any) (*http.Response, error) {
	b, _ := json.Marshal(v)
	return http.Post(url, "application/json", bytes.NewReader(b))
}

func TestPeersHandshake(t *testing.T) {
	ea := newEnv(t, envOpt{})
	eb := newEnv(t, envOpt{})
	enablePeers(t, ea)
	enablePeers(t, eb)

	srvA := httptest.NewServer(ea.mux)
	defer srvA.Close()
	srvB := httptest.NewServer(eb.mux)
	defer srvB.Close()

	resp, err := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	if inv.Code == "" {
		t.Fatal("no code")
	}

	accBody := map[string]any{"a_url": srvA.URL, "code": inv.Code, "name": "laptop", "b_url": srvB.URL}
	resp2, _ := postJSON(srvB.URL+"/api/peers/accept", accBody)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("accept status %d", resp2.StatusCode)
	}

	keyA, err := ea.api.readPeerKey("builder")
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := eb.api.readPeerKey("laptop")
	if err != nil {
		t.Fatal(err)
	}

	req, _ := http.NewRequest(http.MethodGet, srvB.URL+"/api/peer/status", nil)
	req.Header.Set("Authorization", "Bearer "+keyA)
	r, _ := http.DefaultClient.Do(req)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("A->B status %d", r.StatusCode)
	}

	req2, _ := http.NewRequest(http.MethodGet, srvA.URL+"/api/peer/status", nil)
	req2.Header.Set("Authorization", "Bearer "+keyB)
	r2, _ := http.DefaultClient.Do(req2)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("B->A status %d", r2.StatusCode)
	}
}

func TestPeerCodeSingleUse(t *testing.T) {
	ea := newEnv(t, envOpt{})
	eb := newEnv(t, envOpt{})
	enablePeers(t, ea)
	enablePeers(t, eb)
	srvA := httptest.NewServer(ea.mux)
	defer srvA.Close()
	srvB := httptest.NewServer(eb.mux)
	defer srvB.Close()

	resp, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	resp.Body.Close()

	// first accept ok
	r1, _ := postJSON(srvB.URL+"/api/peers/accept", map[string]any{"a_url": srvA.URL, "code": inv.Code, "name": "laptop", "b_url": srvB.URL})
	r1.Body.Close()

	// second accept with same code should fail
	eb2 := newEnv(t, envOpt{})
	enablePeers(t, eb2)
	srvB2 := httptest.NewServer(eb2.mux)
	defer srvB2.Close()
	r2, _ := postJSON(srvB2.URL+"/api/peers/accept", map[string]any{"a_url": srvA.URL, "code": inv.Code, "name": "laptop2", "b_url": srvB2.URL})
	defer r2.Body.Close()
	if r2.StatusCode == http.StatusOK {
		t.Fatal("expected failure on reused code")
	}
}

func TestPeerRevoke(t *testing.T) {
	ea := newEnv(t, envOpt{})
	eb := newEnv(t, envOpt{})
	enablePeers(t, ea)
	enablePeers(t, eb)
	srvA := httptest.NewServer(ea.mux)
	defer srvA.Close()
	srvB := httptest.NewServer(eb.mux)
	defer srvB.Close()

	resp, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	resp.Body.Close()

	r1, _ := postJSON(srvB.URL+"/api/peers/accept", map[string]any{"a_url": srvA.URL, "code": inv.Code, "name": "laptop", "b_url": srvB.URL})
	r1.Body.Close()

	// revoke on A
	req, _ := http.NewRequest(http.MethodDelete, srvA.URL+"/api/peers/builder", nil)
	r, _ := http.DefaultClient.Do(req)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("revoke status %d", r.StatusCode)
	}

	// peer gone
	if _, err := ea.st.GetPeer(t.Context(), "builder"); err == nil {
		t.Fatal("peer still exists")
	}
	// inbound key gone
	if _, err := ea.st.InboundKeyHash(t.Context(), "builder"); err == nil {
		t.Fatal("inbound key still exists")
	}
	// outbound file gone
	if _, err := ea.api.readPeerKey("builder"); err == nil {
		t.Fatal("key file still exists")
	}
}

// TestNoKeyInOutput guards S3: no response of a peer route, no log line and no
// written file carries a bearer key. It runs the whole surface in one go -
// invite, accept, list, status, pair, delegate, delegate status, result,
// collect, rotate - and scans every body for the keys it minted.
func TestNoKeyInOutput(t *testing.T) {
	// Whatever the peer code logs is scanned too.
	var logs bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(prev) })

	a := flowWithRepo(t)
	approvedEffort(t, a)
	b := newEnv(t, envOpt{fastPoll: true, engineGit: true})
	b.ok("POST", "/api/projects", map[string]any{"slug": "p1", "repo_path": gitRepo(t)}, http.StatusCreated)
	for _, e := range []*env{a.env, b} {
		enablePeers(t, e)
		if err := e.st.UpdateSettings(t.Context(), "test", map[string]string{"load_cap_tenths": "100", "min_free_mem_gb": "0", "min_free_space_gb": "1"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.st.UpdateSettings(t.Context(), "test", map[string]string{"node_name": "laptop"}); err != nil {
		t.Fatal(err)
	}
	if err := b.st.UpdateSettings(t.Context(), "test", map[string]string{"node_name": "builder"}); err != nil {
		t.Fatal(err)
	}
	srvA := httptest.NewServer(a.mux)
	t.Cleanup(srvA.Close)
	srvB := httptest.NewServer(b.mux)
	t.Cleanup(srvB.Close)

	// The handshake: A invites, B accepts. The invitation's one-time code is
	// the handshake secret by design and is not a bearer key, so the scan set
	// is the pair's keys, read after the handshake has written them.
	invite := a.ok("POST", "/api/peers/invite", map[string]any{"name": "builder"}, http.StatusOK)
	var iv struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(invite, &iv); err != nil || iv.Code == "" {
		t.Fatalf("no invite code: %s", invite)
	}
	accept := b.ok("POST", "/api/peers/accept", map[string]any{"a_url": srvA.URL, "code": iv.Code, "name": "laptop", "b_url": srvB.URL}, http.StatusOK)

	keyAtoB, err := a.api.readPeerKey("builder")
	if err != nil {
		t.Fatal(err)
	}
	keyBtoA, err := b.api.readPeerKey("laptop")
	if err != nil {
		t.Fatal(err)
	}
	keys := [][]byte{[]byte(keyAtoB), []byte(keyBtoA)}
	check := func(label string, body []byte) {
		t.Helper()
		for _, k := range keys {
			if bytes.Contains(body, k) {
				t.Errorf("%s leaks a key", label)
			}
		}
	}

	check("invite", invite)
	check("accept", accept)
	check("peers list", a.ok("GET", "/api/peers", nil, http.StatusOK))
	check("rotate", a.ok("POST", "/api/peers/builder/rotate", map[string]any{}, http.StatusOK))
	// rotate replaced both halves, so re-read the keys before the rest.
	keyAtoB, _ = a.api.readPeerKey("builder")
	keyBtoA, _ = b.api.readPeerKey("laptop")
	keys = [][]byte{[]byte(keyAtoB), []byte(keyBtoA)}
	_ = keyBtoA

	// peer-to-peer status, presented with A's outbound key.
	_, statusBody := peerStatus(t, srvB, keyAtoB)
	check("peer status", statusBody)

	// delegation: the request carries the manifest, never a key; the response
	// is a view of the owner's own row.
	delegated := a.ok("POST", "/api/peers/builder/delegate", map[string]any{
		"project": "p1", "effort": a.effort, "tasks": []string{"T001"}, "reason": "laptop at capacity",
	}, http.StatusCreated)
	check("delegate", delegated)
	dv := decode[delegationView](t, delegated)
	check("delegation view", a.ok("GET", "/api/delegations/"+dv.ID, nil, http.StatusOK))

	// peer-side status and result, then the owner collecting.
	peerGet := func(path string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+keyAtoB)
		rec := httptest.NewRecorder()
		b.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	check("peer delegation status", peerGet("/api/peer/delegations/"+dv.ID))
	check("peer result", peerGet("/api/peer/result/"+dv.ID))
	// Give the shadow effort a finished task branch, then collect it.
	in, err := b.st.GetDelegation(t.Context(), dv.ID)
	if err != nil {
		t.Fatal(err)
	}
	repoB, err := b.st.GetProject(t.Context(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	runGit(t, repoB.RepoPath, "branch", "agentflow-task/"+itoa(in.Effort)+"/T001")
	check("collect", a.ok("POST", "/api/delegations/"+dv.ID+"/collect", nil, http.StatusOK))

	// Files the routes wrote: bundles and stored documents, but not the two
	// places keys are meant to live (the 0600 peer key file and the database
	// the gate mirrors the key hash into).
	for _, dir := range []string{a.dataDir, b.dataDir} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			if strings.HasSuffix(path, ".key") || strings.HasSuffix(path, ".db") || strings.Contains(path, "-wal") || strings.Contains(path, "-shm") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			check("file "+path, raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// The pair route is the one place a key used to travel back. Pair a
	// throwaway name directly and assert the answer has no key field and no
	// key material at all.
	probeInvite := a.ok("POST", "/api/peers/invite", map[string]any{"name": "ghost"}, http.StatusOK)
	var pv struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(probeInvite, &pv); err != nil || pv.Code == "" {
		t.Fatalf("no probe invite code: %s", probeInvite)
	}
	probeKey := "probe-" + strings.Repeat("k", 40)
	pairBody := a.ok("POST", "/api/peer/pair", map[string]any{
		"code": pv.Code, "node_name": "ghost", "base_url": "http://ghost.example",
		"key": probeKey, "protocol": protocolVersion,
	}, http.StatusOK)
	var pairFields map[string]json.RawMessage
	if err := json.Unmarshal(pairBody, &pairFields); err != nil {
		t.Fatalf("pair answer: %s", pairBody)
	}
	if _, ok := pairFields["key"]; ok {
		t.Errorf("the pair response carries a key field: %s", pairBody)
	}
	if bytes.Contains(pairBody, []byte(probeKey)) {
		t.Errorf("the pair response echoes the presented key: %s", pairBody)
	}
	check("pair", pairBody)

	check("logs", logs.Bytes())
}

// TestRemoteBodyNeverReachesOwner guards the other half of S3: a peer's
// response body is free text, and neither an error nor an owner-facing
// response may echo it.
func TestRemoteBodyNeverReachesOwner(t *testing.T) {
	const planted = "sk-live-5f4c2a9b7d1e3f60a8b9c0d1"

	// A peer that answers every call with a 500 whose body carries the string.
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("broken: " + planted))
	}))
	defer evil.Close()

	e := newEnv(t, envOpt{fastPoll: true})
	enablePeers(t, e)
	if err := e.st.UpdateSettings(t.Context(), "test", map[string]string{"node_name": "laptop"}); err != nil {
		t.Fatal(err)
	}
	// A peer row pointing at the hostile server, with the key this node uses
	// to call it (the row is the only way to reach peer code without pairing).
	if err := e.api.writePeerKey("hostile", "k-"+strings.Repeat("a", 40)); err != nil {
		t.Fatal(err)
	}
	if err := e.st.UpsertPeer(t.Context(), store.Peer{Name: "hostile", BaseURL: evil.URL, Enabled: true, Protocol: protocolVersion}); err != nil {
		t.Fatal(err)
	}

	// Every owner-facing answer about that peer: the connection test, a
	// delegation attempt, and a delegation row read back.
	body := e.ok("GET", "/api/peers/hostile/status", nil, http.StatusOK)
	if bytes.Contains(body, []byte(planted)) {
		t.Errorf("the connection test echoed the peer's body: %s", body)
	}
	code, out := e.call(nil, "POST", "/api/peers/hostile/delegate", map[string]any{"project": "p1", "effort": 1})
	if code == http.StatusOK || code == http.StatusCreated {
		t.Fatalf("delegate to a hostile peer = %d", code)
	}
	if bytes.Contains(out, []byte(planted)) {
		t.Errorf("the delegation error echoed the peer's body: %s", out)
	}
	if bytes.Contains(out, []byte("broken")) {
		t.Errorf("the delegation error echoed peer text: %s", out)
	}
	if rows, err := e.st.ListDelegations(t.Context(), ""); err == nil {
		for _, row := range rows {
			if strings.Contains(row.Detail, planted) || strings.Contains(row.Detail, "broken") {
				t.Errorf("the delegation row stores peer text: %q", row.Detail)
			}
		}
	}
	vs := e.ok("GET", "/api/delegations", nil, http.StatusOK)
	if bytes.Contains(vs, []byte(planted)) {
		t.Errorf("the delegation list echoed the peer's body: %s", vs)
	}
	if p, err := e.st.GetPeer(t.Context(), "hostile"); err == nil && strings.Contains(p.LastError, planted) {
		t.Errorf("the peer row stores the peer's body: %q", p.LastError)
	}
}

// TestPairRefusesAnOlderProtocol pins the version that made the handshake
// key-free: a peer that does not say 2 expects a key back, so the pair route
// refuses it, and the refusal does not burn the invite.
func TestPairRefusesAnOlderProtocol(t *testing.T) {
	ea := newEnv(t, envOpt{})
	enablePeers(t, ea)
	srvA := httptest.NewServer(ea.mux)
	t.Cleanup(srvA.Close)

	resp, err := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	if err != nil {
		t.Fatal(err)
	}
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	resp.Body.Close()
	if inv.Code == "" {
		t.Fatal("no invite code")
	}

	probe := "pair-probe-" + strings.Repeat("p", 40)
	for _, proto := range []int{1, 0, 3} {
		r, err := postJSON(srvA.URL+"/api/peer/pair", map[string]any{
			"code": inv.Code, "node_name": "ghost", "base_url": "http://ghost.example",
			"key": probe, "protocol": proto,
		})
		if err != nil {
			t.Fatal(err)
		}
		body := readAll(r)
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Fatalf("protocol %d: status %d, want 400: %s", proto, r.StatusCode, body)
		}
		if !bytes.Contains(body, []byte("upgrade the older node")) {
			t.Errorf("protocol %d: refusal does not name the protocol: %s", proto, body)
		}
		if bytes.Contains(body, []byte(probe)) {
			t.Errorf("protocol %d: refusal echoes the key: %s", proto, body)
		}
	}
	if _, err := ea.api.deps.Store.GetPeer(t.Context(), "ghost"); err == nil {
		t.Error("a refused handshake stored a peer")
	}

	// The invite survived the refusals.
	r, err := postJSON(srvA.URL+"/api/peer/pair", map[string]any{
		"code": inv.Code, "node_name": "ghost", "base_url": "http://ghost.example",
		"key": probe, "protocol": protocolVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := readAll(r)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("pair after refusals = %d: %s", r.StatusCode, body)
	}
}

// TestAcceptRefusesAnOldInviterAnswer covers the other half: a node that still
// speaks protocol 1 puts a key in its pair answer, and the accepting side throws
// the pair away instead of trusting whatever it was handed.
func TestAcceptRefusesAnOldInviterAnswer(t *testing.T) {
	eb := newEnv(t, envOpt{})
	enablePeers(t, eb)

	var oldKey string
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Key string `json:"key"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		oldKey = body.Key // what a v1 inviter echoed back
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": true, "node": "old", "base_url": "http://old.example", "protocol": 1,
			"key": "v1-key-" + strings.Repeat("k", 34),
		})
	}))
	t.Cleanup(old.Close)

	srvB := httptest.NewServer(eb.mux)
	t.Cleanup(srvB.Close)
	r, err := postJSON(srvB.URL+"/api/peers/accept", map[string]any{
		"a_url": old.URL, "code": "invite-code", "name": "laptop", "b_url": srvB.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	body := readAll(r)
	r.Body.Close()
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("accept of a v1 inviter = %d, want 409: %s", r.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("upgrade the older node")) {
		t.Errorf("refusal does not name the protocol: %s", body)
	}
	if oldKey != "" && bytes.Contains(body, []byte(oldKey)) {
		t.Errorf("refusal echoes a key: %s", body)
	}
	if _, err := eb.api.deps.Store.GetPeer(t.Context(), "laptop"); err == nil {
		t.Error("a refused pair stored the peer")
	}
	if _, err := eb.api.readPeerKey("laptop"); err == nil {
		t.Error("a refused pair left a key on disk")
	}
	if _, ok := eb.api.deps.Store.ValidateInboundKey(t.Context(), oldKey); ok {
		t.Error("a refused pair kept an inbound key")
	}
}

// TestDelegateRefusesAnOlderPeer stops a delegation from being offered to a
// node that cannot read the allowlisted manifest: a v1 peer would import
// nothing, and the effort would look delegated while it sat nowhere.
func TestDelegateRefusesAnOlderPeer(t *testing.T) {
	ea, eb, srvA, _, _, _ := pairPeers(t)
	_ = eb
	// A row whose stored protocol is 1 and whose host is gone: the refresh in
	// peerSpeaksCurrentProtocol cannot rescue it, so the guard has to answer.
	if err := ea.st.UpsertPeer(t.Context(), store.Peer{
		Name: "builder", BaseURL: "http://127.0.0.1:1", Enabled: true, Protocol: 1,
	}); err != nil {
		t.Fatal(err)
	}
	r, err := postJSON(srvA.URL+"/api/peers/builder/delegate", map[string]any{"project": "x", "effort": 1})
	if err != nil {
		t.Fatal(err)
	}
	body := readAll(r)
	r.Body.Close()
	if r.StatusCode != http.StatusConflict {
		t.Fatalf("delegate to a v1 peer = %d, want 409: %s", r.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("upgrade the older node")) {
		t.Errorf("refusal does not name the protocol: %s", body)
	}
}

// pairPeers runs the invite/accept handshake and returns the two servers and
// the keys each side uses to call the other.
func pairPeers(t *testing.T) (ea, eb *env, srvA, srvB *httptest.Server, keyAtoB, keyBtoA string) {
	t.Helper()
	ea = newEnv(t, envOpt{})
	eb = newEnv(t, envOpt{})
	enablePeers(t, ea)
	enablePeers(t, eb)
	srvA = httptest.NewServer(ea.mux)
	t.Cleanup(srvA.Close)
	srvB = httptest.NewServer(eb.mux)
	t.Cleanup(srvB.Close)
	resp, err := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	if err != nil {
		t.Fatal(err)
	}
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	resp.Body.Close()
	r, err := postJSON(srvB.URL+"/api/peers/accept", map[string]any{
		"a_url": srvA.URL, "code": inv.Code, "name": "laptop", "b_url": srvB.URL, "host_header": "b.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("accept status %d", r.StatusCode)
	}
	keyAtoB, err = ea.api.readPeerKey("builder")
	if err != nil {
		t.Fatal(err)
	}
	keyBtoA, err = eb.api.readPeerKey("laptop")
	if err != nil {
		t.Fatal(err)
	}
	return
}

func peerStatus(t *testing.T, srv *httptest.Server, key string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/peer/status", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b := readAll(r)
	r.Body.Close()
	return r, b
}

func TestPeerRotateBothHalves(t *testing.T) {
	ea, eb, srvA, srvB, keyAtoB, keyBtoA := pairPeers(t)
	oldBtoA := keyBtoA

	r, err := postJSON(srvA.URL+"/api/peers/builder/rotate", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	body := readAll(r)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("rotate status %d: %s", r.StatusCode, body)
	}
	newKeyAtoB, err := ea.api.readPeerKey("builder")
	if err != nil {
		t.Fatal(err)
	}
	newKeyBtoA, err := eb.api.readPeerKey("laptop")
	if err != nil {
		t.Fatal(err)
	}
	if newKeyAtoB == keyAtoB || newKeyBtoA == oldBtoA {
		t.Fatal("rotate kept an old key")
	}
	if bytes.Contains(body, []byte(newKeyAtoB)) || bytes.Contains(body, []byte(newKeyBtoA)) || bytes.Contains(body, []byte(keyAtoB)) {
		t.Fatal("rotate response leaks a key")
	}

	if resp, _ := peerStatus(t, srvB, keyAtoB); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("old A->B key still works: %d", resp.StatusCode)
	}
	if resp, _ := peerStatus(t, srvA, oldBtoA); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("old B->A key still works: %d", resp.StatusCode)
	}
	if resp, body := peerStatus(t, srvB, newKeyAtoB); resp.StatusCode != http.StatusOK {
		t.Errorf("new A->B key rejected: %d %s", resp.StatusCode, body)
	}
	if resp, body := peerStatus(t, srvA, newKeyBtoA); resp.StatusCode != http.StatusOK {
		t.Errorf("new B->A key rejected: %d %s", resp.StatusCode, body)
	}
}

func TestPeerUnpairRequiresKey(t *testing.T) {
	_, eb, srvA, srvB, keyAtoB, _ := pairPeers(t)
	_ = srvA

	r, _ := postJSON(srvB.URL+"/api/peer/unpair", map[string]any{})
	r.Body.Close()
	if r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated unpair status %d, want 401", r.StatusCode)
	}
	if _, err := eb.st.GetPeer(t.Context(), "laptop"); err != nil {
		t.Fatal("peer removed by an unauthenticated unpair")
	}

	req, _ := http.NewRequest(http.MethodPost, srvB.URL+"/api/peer/unpair", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+keyAtoB)
	r2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("authenticated unpair status %d", r2.StatusCode)
	}
	if _, err := eb.st.GetPeer(t.Context(), "laptop"); err == nil {
		t.Fatal("peer still exists after authenticated unpair")
	}
}

func TestPeersAcceptSendsHostHeader(t *testing.T) {
	ea, eb, srvA, _, _, _ := pairPeers(t)
	p, err := ea.st.GetPeer(t.Context(), "builder")
	if err != nil {
		t.Fatal(err)
	}
	if p.HostHeader != "b.example" {
		t.Fatalf("A stored host_header %q, want b.example", p.HostHeader)
	}
	// B's row is for A, so it must carry A's Host header, not the header B
	// sent describing itself.
	bp, err := eb.st.GetPeer(t.Context(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	wantA := strings.TrimPrefix(strings.TrimPrefix(srvA.URL, "https://"), "http://")
	if bp.HostHeader != wantA {
		t.Fatalf("B stored host_header %q for A, want %q", bp.HostHeader, wantA)
	}
}

func TestPeerStatusListsProjectWithoutActiveEffort(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	eb.addProject("solo")
	resp, body := peerStatus(t, srvB, keyAtoB)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var st struct {
		Projects []struct {
			Slug        string `json:"slug"`
			OpenEfforts int    `json:"open_efforts"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Projects) != 1 || st.Projects[0].Slug != "solo" {
		t.Fatalf("projects = %+v, want solo", st.Projects)
	}
	if st.Projects[0].OpenEfforts != 0 {
		t.Fatalf("open_efforts = %d, want 0", st.Projects[0].OpenEfforts)
	}
}

func TestPeerStatusRestUntilIsArray(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	if err := eb.st.CreateBackend(t.Context(), "test", store.Backend{
		Name: "b1", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
	}); err != nil {
		t.Fatal(err)
	}
	_, body := peerStatus(t, srvB, keyAtoB)
	var st struct {
		Backends []struct {
			Name      string          `json:"name"`
			RestUntil json.RawMessage `json:"rest_until"`
		} `json:"backends"`
	}
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	for _, b := range st.Backends {
		if b.Name != "b1" {
			continue
		}
		if string(b.RestUntil) != "[]" {
			t.Fatalf("rest_until = %s, want []", b.RestUntil)
		}
		return
	}
	t.Fatalf("backend b1 missing from status: %+v", st.Backends)
}

func TestPeerStatusReportsRealLoad(t *testing.T) {
	_, _, _, srvB, keyAtoB, _ := pairPeers(t)
	resp, body := peerStatus(t, srvB, keyAtoB)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var st struct {
		Protocol int `json:"protocol"`
		Load     struct {
			OneMinute float64 `json:"1m"`
			Cores     int     `json:"cores"`
			FreeGB    float64 `json:"free_gb"`
		} `json:"load"`
		Backends []map[string]any `json:"backends"`
	}
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if st.Protocol != protocolVersion {
		t.Errorf("protocol = %d, want %d", st.Protocol, protocolVersion)
	}
	if st.Load.Cores <= 0 {
		t.Errorf("cores = %d", st.Load.Cores)
	}
	if st.Load.FreeGB <= 0 {
		t.Errorf("free_gb = %v, want a real reading", st.Load.FreeGB)
	}
	if st.Backends == nil {
		t.Error("backends is null, want a list")
	}
}

func TestPeerInviteRejectsPathName(t *testing.T) {
	ea := newEnv(t, envOpt{})
	enablePeers(t, ea)
	srv := httptest.NewServer(ea.mux)
	defer srv.Close()
	for _, name := range []string{"../escape", "a/b", ".", ""} {
		r, err := postJSON(srv.URL+"/api/peers/invite", map[string]any{"name": name})
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("name %q: status %d, want 400", name, r.StatusCode)
		}
	}
}

func TestPeerKeySinkMirrorsInbound(t *testing.T) {
	ea := newEnv(t, envOpt{})
	eb := newEnv(t, envOpt{})
	enablePeers(t, ea)
	enablePeers(t, eb)
	type call struct{ name, hash string }
	var aCalls, bCalls []call
	ea.api.deps.PeerKeySink = func(name, hash string) error { aCalls = append(aCalls, call{name, hash}); return nil }
	eb.api.deps.PeerKeySink = func(name, hash string) error { bCalls = append(bCalls, call{name, hash}); return nil }

	srvA := httptest.NewServer(ea.mux)
	defer srvA.Close()
	srvB := httptest.NewServer(eb.mux)
	defer srvB.Close()
	resp, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "builder"})
	var inv struct {
		Code string `json:"code"`
	}
	json.NewDecoder(resp.Body).Decode(&inv)
	resp.Body.Close()
	r, _ := postJSON(srvB.URL+"/api/peers/accept", map[string]any{"a_url": srvA.URL, "code": inv.Code, "name": "laptop", "b_url": srvB.URL})
	r.Body.Close()

	for who, calls := range map[string][]call{"A": aCalls, "B": bCalls} {
		if len(calls) != 1 {
			t.Fatalf("%s sink calls = %d, want 1", who, len(calls))
		}
		if calls[0].name == "" || !bytes.HasPrefix([]byte(calls[0].hash), []byte("sha256:")) {
			t.Errorf("%s sink got name=%q hash=%q", who, calls[0].name, calls[0].hash)
		}
	}
}

func TestNoKeyInAnyPeerOutput(t *testing.T) {
	ea, eb, srvA, srvB, keyAtoB, keyBtoA := pairPeers(t)
	keys := [][]byte{[]byte(keyAtoB), []byte(keyBtoA), []byte("kb-pairtest-secret")}

	check := func(label string, body []byte, allow ...[]byte) {
		for _, k := range keys {
			leak := true
			for _, a := range allow {
				if bytes.Equal(k, a) {
					leak = false
				}
			}
			if leak && bytes.Contains(body, k) {
				t.Errorf("%s leaks a key", label)
			}
		}
	}

	// invite response carries a one-time code and a URL, never a key.
	invResp, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "invtest"})
	if invResp.StatusCode < 200 || invResp.StatusCode >= 300 {
		invResp.Body.Close()
		t.Fatalf("invite status %d", invResp.StatusCode)
	}
	invBody := readAll(invResp)
	invResp.Body.Close()
	check("invite", invBody)

	// accept response is an ok acknowledgement; capture it from a real exchange.
	invResp2, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "acctest"})
	if invResp2.StatusCode < 200 || invResp2.StatusCode >= 300 {
		invResp2.Body.Close()
		t.Fatalf("invite status %d", invResp2.StatusCode)
	}
	invBody2 := readAll(invResp2)
	invResp2.Body.Close()
	var inv2 struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(invBody2, &inv2)
	check("invite", invBody2)
	accResp, _ := postJSON(srvB.URL+"/api/peers/accept", map[string]any{
		"a_url": srvA.URL, "code": inv2.Code, "name": "acctest", "b_url": srvB.URL,
	})
	if accResp.StatusCode < 200 || accResp.StatusCode >= 300 {
		b := readAll(accResp)
		accResp.Body.Close()
		t.Fatalf("accept status %d: %s", accResp.StatusCode, b)
	}
	accBody := readAll(accResp)
	accResp.Body.Close()
	// Capture the keys minted by this accept BEFORE scanning its body, so a
	// leak in the accept response is actually observable.
	for _, api := range []*API{ea.api, eb.api} {
		key, err := api.readPeerKey("acctest")
		if err != nil || key == "" {
			t.Fatal("accept fixture did not retain both keys")
		}
		keys = append(keys, []byte(key))
	}
	check("accept", accBody)

	// Protocol 2: the pair answer carries no key at all.
	invResp3, _ := postJSON(srvA.URL+"/api/peers/invite", map[string]any{"name": "pairtest"})
	if invResp3.StatusCode < 200 || invResp3.StatusCode >= 300 {
		invResp3.Body.Close()
		t.Fatalf("invite status %d", invResp3.StatusCode)
	}
	invBody3 := readAll(invResp3)
	invResp3.Body.Close()
	var inv3 struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(invBody3, &inv3)
	check("invite", invBody3)
	pairResp, _ := postJSON(srvA.URL+"/api/peer/pair", map[string]any{
		"code":        inv3.Code,
		"node_name":   "b",
		"base_url":    srvB.URL,
		"host_header": "b.example",
		"key":         "kb-pairtest-secret",
		"protocol":    protocolVersion,
		"build":       "dev",
	})
	if pairResp.StatusCode < 200 || pairResp.StatusCode >= 300 {
		b := readAll(pairResp)
		pairResp.Body.Close()
		t.Fatalf("pair status %d: %s", pairResp.StatusCode, b)
	}
	pairBody := readAll(pairResp)
	pairResp.Body.Close()
	var pairOut map[string]any
	_ = json.Unmarshal(pairBody, &pairOut)
	if _, has := pairOut["key"]; has {
		t.Fatalf("pair answer carries a key field: %s", pairBody)
	}
	check("pair", pairBody)

	respL, _ := http.Get(srvA.URL + "/api/peers")
	check("peers list", readAll(respL))
	respL.Body.Close()
	_, status := peerStatus(t, srvB, keyAtoB)
	check("peer status", status)

	r, err := postJSON(srvA.URL+"/api/peers/builder/rotate", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	rotateBody := readAll(r)
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("rotate status %d", r.StatusCode)
	}

	// Scan both newly issued values as well as all earlier fixture values.
	unpairKey, err := ea.api.readPeerKey("builder")
	if err != nil || unpairKey == "" || unpairKey == keyAtoB {
		t.Fatal("rotate fixture did not replace the outbound key")
	}
	rotatedPeerKey, err := eb.api.readPeerKey("laptop")
	if err != nil || rotatedPeerKey == "" || rotatedPeerKey == keyBtoA {
		t.Fatal("rotate fixture did not replace the inbound key")
	}
	keys = append(keys, []byte(unpairKey), []byte(rotatedPeerKey))
	check("rotate", rotateBody)

	// unpair requires and returns no key.
	reqU, _ := http.NewRequest(http.MethodPost, srvB.URL+"/api/peer/unpair", bytes.NewReader([]byte(`{}`)))
	reqU.Header.Set("Authorization", "Bearer "+unpairKey)
	ru, _ := http.DefaultClient.Do(reqU)
	unpairBody := readAll(ru)
	if ru.StatusCode < 200 || ru.StatusCode >= 300 {
		ru.Body.Close()
		t.Fatalf("unpair status %d: %s", ru.StatusCode, unpairBody)
	}
	check("unpair", unpairBody)
	ru.Body.Close()

	// Revoke's best-effort unpair body comes from A; B's delete response is
	// empty of keys as well.
	req, _ := http.NewRequest(http.MethodDelete, srvA.URL+"/api/peers/builder", nil)
	rd, _ := http.DefaultClient.Do(req)
	check("revoke", readAll(rd))
	rd.Body.Close()

	// The pairing exchange may hand B its key exactly once: the response must
	// carry no other key. The handshake already completed, so this only checks
	// the local stores did not echo anything.
	p, _ := ea.st.GetPeer(t.Context(), "builder")
	if bytes.Contains([]byte(p.LastError), []byte(keyAtoB)) {
		t.Error("peer row leaks a key")
	}
	_ = eb
}

func TestPeerPollerUpdatesLastSeen(t *testing.T) {
	ea, _, _, _, _, _ := pairPeers(t)
	ea.api.PollPeersOnce(t.Context())
	p, err := ea.st.GetPeer(t.Context(), "builder")
	if err != nil {
		t.Fatal(err)
	}
	if p.LastSeen == 0 || p.LastOK == 0 {
		t.Fatalf("poller did not update peer: last_seen=%d last_ok=%d err=%q", p.LastSeen, p.LastOK, p.LastError)
	}
}

func readAll(r *http.Response) []byte {
	b := make([]byte, 0, 4096)
	buf := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buf)
		if n > 0 {
			b = append(b, buf[:n]...)
		}
		if err != nil {
			break
		}
	}
	return b
}
