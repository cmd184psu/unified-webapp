// Copyright 2026 FreeSociety3 contributors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/store"
	"cmd184psu/unified-webapp/internal/platform/auth"
)

func TestOperatorPolicyUsesDurablePurpose(t *testing.T) {
	mux := http.NewServeMux()
	peerRouteMux{muxer: mux, api: &API{}}.HandleFunc("GET /api/projects", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	for _, tc := range []struct {
		subject, purpose string
		want             int
	}{
		{"peer:laptop-manual", "operator", 204}, {"peer:former-node", "", 403}, {"ordinary-label", "peer-transport", 403}, {"ordinary-label", "", 204},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Method: "apikey", Subject: tc.subject, APIKeyPurpose: tc.purpose}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s/%s status=%d", tc.subject, tc.purpose, w.Code)
		}
	}
}

func TestPeerCredentialCleanupAndRotationFailure(t *testing.T) {
	ctx := t.Context()
	e := newEnv(t, envOpt{})
	const name = "simulated"
	if err := e.st.UpsertPeer(ctx, store.Peer{Name: name, BaseURL: "https://unused.invalid", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.StoreInboundKey(ctx, name, sha256Hex("in-before")); err != nil {
		t.Fatal(err)
	}
	if err := e.api.writePeerKey(name, "out-before"); err != nil {
		t.Fatal(err)
	}
	mirrorFailure := errors.New("simulated persistence failure")
	calls := 0
	e.api.deps.PeerKeySink = func(_ string, hash string) error {
		calls++
		if calls == 1 {
			return mirrorFailure
		}
		if hash != "sha256:"+sha256Hex("in-before") {
			t.Error("wrong rollback mirror")
		}
		return nil
	}
	if err := e.api.replacePeerKeys(ctx, name, "in-before", "", "in-after", "out-after"); !errors.Is(err, mirrorFailure) {
		t.Error("failed rotation not reported")
	}
	in, err := e.st.InboundKeyHash(ctx, name)
	if err != nil || in != sha256Hex("in-before") {
		t.Fatal("native verifier did not roll back")
	}
	out, err := e.api.readPeerKey(name)
	if err != nil || out != "out-before" || calls != 2 {
		t.Fatal("outbound material or mirror did not roll back")
	}
	if err := e.api.revokeLocalPeer(ctx, name, "prior-rotation"); !errors.Is(err, errPeerCredentialsChanged) {
		t.Fatal("an outdated caller could revoke the replacement")
	}
	e.api.deps.PeerKeyDelete = func(string) error { return mirrorFailure }
	if err := e.api.revokeLocalPeer(ctx, name, ""); !errors.Is(err, mirrorFailure) {
		t.Error("failed cleanup not reported")
	}
	if _, err := e.st.InboundKeyHash(ctx, name); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("native verifier survived revoke")
	}
	if _, err := e.st.GetPeer(ctx, name); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("peer survived revoke")
	}
	e.api.deps.PeerKeyDelete = func(string) error { return nil }
	if err := e.api.revokeLocalPeer(ctx, name, ""); err != nil {
		t.Fatal(err)
	}
}

func TestUnregisteredLegacyPeerPrincipalStaysTransportOnly(t *testing.T) {
	e := newEnv(t, envOpt{})
	r := httptest.NewRequest(http.MethodGet, "/api/projects", nil)
	r.Header.Set("Authorization", "Bearer synthetic-fixture")
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Method: "apikey", Subject: "peer:former-node"}))
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("operator policy allowed a legacy transport principal (status %d)", w.Code)
	}
}
