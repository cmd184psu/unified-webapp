package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

func postPeerBackendSync(t *testing.T, srv *httptest.Server, key string, body any) (int, peerBackendSyncPlan) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/peer/backends/sync", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var plan peerBackendSyncPlan
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&plan); err != nil {
			t.Fatal(err)
		}
	}
	return resp.StatusCode, plan
}

func TestPeerBackendsSyncDryRun(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	// existing backend that will be "same"
	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "same", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 2,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.AddFamily(ctx, "test", "oldfam"); err != nil {
		t.Fatalf("addfamily: %v", err)
	}
	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "upd", Host: "http://old.example", APIType: "ollama", Slots: 5,
		Models: []store.BackendModel{{Model: "m1", Family: "oldfam"}},
	}); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "newb", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
			{"name": "upd", "host": "http://new.example", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{{"model": "m1", "family": "newfam"}}},
			{"name": "same", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
			{"name": "bad", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{}},
		},
		"families": []string{"fam1"},
		"dry_run":  true,
	}
	code, plan := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if len(plan.Create) != 1 || plan.Create[0] != "newb" {
		t.Fatalf("create = %v", plan.Create)
	}
	if len(plan.Update) != 1 || plan.Update[0].Name != "upd" {
		t.Fatalf("update = %v", plan.Update)
	}
	if len(plan.Update[0].FieldsChanged) == 0 || !contains(plan.Update[0].FieldsChanged, "host") || !contains(plan.Update[0].FieldsChanged, "models") {
		t.Fatalf("fields_changed = %v", plan.Update[0].FieldsChanged)
	}
	if len(plan.Same) != 1 || plan.Same[0] != "same" {
		t.Fatalf("same = %v", plan.Same)
	}
	if len(plan.Skipped) != 1 || plan.Skipped[0].Name != "bad" {
		t.Fatalf("skipped = %v", plan.Skipped)
	}

	// dry run changes nothing
	if _, err := eb.st.GetBackend(ctx, "newb"); err == nil {
		t.Fatal("dry run created newb")
	}
	b, _ := eb.st.GetBackend(ctx, "upd")
	if b.Host != "http://old.example" {
		t.Fatalf("dry run changed upd host: %s", b.Host)
	}
	names, _ := eb.st.ListFamilyNames(ctx)
	if contains(names, "fam1") {
		t.Fatal("dry run added family")
	}
}

func TestPeerBackendsSyncApply(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "same", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 2,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.AddFamily(ctx, "test", "oldfam"); err != nil {
		t.Fatalf("addfamily: %v", err)
	}
	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "upd", Host: "http://old.example", APIType: "ollama", Slots: 5,
		Models: []store.BackendModel{{Model: "m1", Family: "oldfam"}},
	}); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "newb", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
			{"name": "upd", "host": "http://new.example", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{{"model": "m1", "family": "newfam"}}},
			{"name": "same", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
			{"name": "bad", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{}},
		},
		"families": []string{"fam1"},
		"dry_run":  false,
	}
	code, plan := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !contains(plan.Create, "newb") {
		t.Fatalf("create = %v", plan.Create)
	}
	if !containsUpdate(plan.Update, "upd") {
		t.Fatalf("update = %v", plan.Update)
	}
	if !contains(plan.Same, "same") {
		t.Fatalf("same = %v", plan.Same)
	}
	if !containsSkipped(plan.Skipped, "bad") {
		t.Fatalf("skipped = %v", plan.Skipped)
	}

	// created with models
	nb, err := eb.st.GetBackend(ctx, "newb")
	if err != nil {
		t.Fatal(err)
	}
	if len(nb.Models) != 1 || nb.Models[0].Model != "m1" {
		t.Fatalf("newb models = %v", nb.Models)
	}
	names, _ := eb.st.ListFamilyNames(ctx)
	if !contains(names, "fam1") {
		t.Fatalf("families = %v", names)
	}

	// second run reports same for valid backends
	body2 := map[string]any{
		"backends": []map[string]any{
			{"name": "newb", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
			{"name": "upd", "host": "http://new.example", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{{"model": "m1", "family": "newfam"}}},
			{"name": "same", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
		},
		"families": []string{"fam1"},
		"dry_run":  false,
	}
	code2, plan2 := postPeerBackendSync(t, srvB, keyAtoB, body2)
	if code2 != http.StatusOK {
		t.Fatalf("status %d", code2)
	}
	if len(plan2.Create) != 0 || len(plan2.Update) != 0 {
		t.Fatalf("second run create/update = %v/%v", plan2.Create, plan2.Update)
	}
	if len(plan2.Same) != 3 {
		t.Fatalf("second run same = %v", plan2.Same)
	}
}

func TestPeerBackendsSyncPreserves(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	if err := eb.st.AddFamily(ctx, "test", "oldfam"); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "claude", Host: "", APIType: "claude", Slots: 5,
		Models: []store.BackendModel{{Model: "claude-sonnet-5-5", Family: "oldfam", WindowTokens: 42, WindowSource: "observed", Tools: "yes", TooBig: true}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.SetUnconfinedVerification(ctx, "test", "claude", true); err != nil {
		t.Fatal(err)
	}
	// store a key
	if err := eb.st.SetBackendKey(ctx, "test", "claude", "secret-key"); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.AddFamily(ctx, "test", "newfam"); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "claude", "host": "", "api_type": "claude", "slots": 1,
				"models": []map[string]any{{"model": "claude-sonnet-5-5", "family": "newfam"}}},
		},
		"dry_run": false,
	}
	code, _ := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	b, err := eb.st.GetBackend(ctx, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if b.Slots != 5 {
		t.Fatalf("slots changed: %d", b.Slots)
	}
	if b.Retired {
		t.Fatal("retired changed")
	}
	if !b.UnconfinedVerification {
		t.Fatal("unconfined cleared")
	}
	if b.Models[0].WindowTokens != 42 || b.Models[0].WindowSource != "observed" || b.Models[0].Tools != "yes" || !b.Models[0].TooBig {
		t.Fatalf("learned values not preserved: %+v", b.Models[0])
	}
	key, err := eb.st.BackendKey(ctx, "claude")
	if err != nil || key != "secret-key" {
		t.Fatalf("key cleared: %q %v", key, err)
	}
}

func TestPeerBackendsSyncKeys(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "upd", Host: "http://old.example", APIType: "ollama", Slots: 2,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := eb.st.SetBackendKey(ctx, "test", "upd", "old-key"); err != nil {
		t.Fatal(err)
	}

	// without key: never clears
	body1 := map[string]any{
		"backends": []map[string]any{
			{"name": "upd", "host": "http://new.example", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}},
		},
		"dry_run": false,
	}
	code, _ := postPeerBackendSync(t, srvB, keyAtoB, body1)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	key, _ := eb.st.BackendKey(ctx, "upd")
	if key != "old-key" {
		t.Fatalf("key changed: %q", key)
	}
	b, _ := eb.st.GetBackend(ctx, "upd")
	if !b.HasKey {
		t.Fatal("has_key false")
	}

	// with key: stores
	body2 := map[string]any{
		"backends": []map[string]any{
			{"name": "upd", "host": "http://new.example", "api_type": "ollama", "slots": 2,
				"models": []map[string]any{{"model": "m1"}}, "api_key": "new-key"},
		},
		"dry_run": false,
	}
	code2, _ := postPeerBackendSync(t, srvB, keyAtoB, body2)
	if code2 != http.StatusOK {
		t.Fatalf("status %d", code2)
	}
	key2, _ := eb.st.BackendKey(ctx, "upd")
	if key2 != "new-key" {
		t.Fatalf("key not stored: %q", key2)
	}
	b2, _ := eb.st.GetBackend(ctx, "upd")
	if !b2.HasKey {
		t.Fatal("has_key false")
	}
}

func TestPeerBackendsSyncAuth(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	if err := eb.st.CreateBackend(ctx, "test", store.Backend{
		Name: "b1", Host: "http://127.0.0.1:11434", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := eb.st.ListBackends(ctx)

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "newb", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{{"model": "m1"}}},
		},
		"dry_run": false,
	}

	// unauthenticated
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, srvB.URL+"/api/peer/backends/sync", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth status %d", resp.StatusCode)
	}

	// disabled peer
	p, _ := eb.st.GetPeer(ctx, "laptop")
	p.Enabled = false
	if err := eb.st.UpsertPeer(ctx, p); err != nil {
		t.Fatal(err)
	}
	code, _ := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code != http.StatusForbidden {
		t.Fatalf("disabled status %d", code)
	}

	after, _ := eb.st.ListBackends(ctx)
	if len(after) != len(before) {
		t.Fatalf("state changed: %d -> %d", len(before), len(after))
	}
}

func TestPeerBackendsSyncFailureIsolation(t *testing.T) {
	_, eb, _, srvB, keyAtoB, _ := pairPeers(t)
	ctx := t.Context()

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "bad", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{}},
			{"name": "good", "host": "http://127.0.0.1:11434", "api_type": "ollama", "slots": 1,
				"models": []map[string]any{{"model": "m1"}}},
		},
		"dry_run": false,
	}
	code, plan := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !containsSkipped(plan.Skipped, "bad") {
		t.Fatalf("skipped = %v", plan.Skipped)
	}
	if _, err := eb.st.GetBackend(ctx, "good"); err != nil {
		t.Fatalf("good not created: %v", err)
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func containsUpdate(list []peerBackendSyncUpdate, name string) bool {
	for _, x := range list {
		if x.Name == name {
			return true
		}
	}
	return false
}

func containsSkipped(list []peerBackendSyncSkipped, name string) bool {
	for _, x := range list {
		if x.Name == name {
			return true
		}
	}
	return false
}

func postPeerBackendsSyncToPeer(t *testing.T, srv *httptest.Server, peer, key string, body any) (int, peerBackendSyncPlan, []byte) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/peers/"+peer+"/backends/sync", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	var plan peerBackendSyncPlan
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(out, &plan); err != nil {
			t.Fatalf("decode: %v: %s", err, out)
		}
	}
	return resp.StatusCode, plan, out
}

func TestPeerBackendsSyncToPeerExclusions(t *testing.T) {
	ea, _, srvA, _, _, _ := pairPeers(t)
	ctx := t.Context()

	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "seatapi", Host: "https://remote.example", APIType: "botchat_seat", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ea.st.CreateSeat(ctx, "test", store.Seat{
		Callsign: "seatname", Provider: "prov", Workdir: "/w", Backend: "x", Session: "sess",
	}); err != nil {
		t.Fatal(err)
	}
	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "seatname", Host: "https://remote.example", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "smoke-foo", Host: "https://remote.example", APIType: "ollama", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		host string
	}{
		{"loopb", "http://127.0.0.1:11434"},
		{"localh", "http://localhost:11434"},
		{"priv", "http://192.168.1.20:11434"},
	} {
		if err := ea.st.CreateBackend(ctx, "test", store.Backend{
			Name: tc.name, Host: tc.host, APIType: "ollama", Slots: 1,
			Models: []store.BackendModel{{Model: "m1"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "good", Host: "https://remote.example", APIType: "claude", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}

	code, plan, _ := postPeerBackendsSyncToPeer(t, srvA, "builder", "", map[string]any{"dry_run": true})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	for _, name := range []string{"seatapi", "seatname", "smoke-foo", "loopb", "localh", "priv"} {
		if !containsSkipped(plan.Skipped, name) {
			t.Fatalf("missing skipped %s: %v", name, plan.Skipped)
		}
		for _, sk := range plan.Skipped {
			if sk.Name == name && sk.Reason == "" {
				t.Fatalf("empty reason for %s", name)
			}
		}
	}
	// excluded names must not appear in forwarded results
	for _, name := range []string{"seatapi", "seatname", "smoke-foo", "loopb", "localh", "priv"} {
		if contains(plan.Create, name) || containsUpdate(plan.Update, name) || contains(plan.Same, name) {
			t.Fatalf("excluded %s leaked into plan: %+v", name, plan)
		}
	}
	if !contains(plan.Create, "good") {
		t.Fatalf("good not forwarded: %v", plan.Create)
	}
}

func TestPeerBackendsSyncToPeerNamesFilter(t *testing.T) {
	ea, _, srvA, _, _, _ := pairPeers(t)
	ctx := t.Context()

	for _, name := range []string{"keep", "drop"} {
		if err := ea.st.CreateBackend(ctx, "test", store.Backend{
			Name: name, Host: "https://remote.example", APIType: "claude", Slots: 1,
			Models: []store.BackendModel{{Model: "m1"}},
		}); err != nil {
			t.Fatal(err)
		}
	}

	code, plan, _ := postPeerBackendsSyncToPeer(t, srvA, "builder", "", map[string]any{
		"names":   []string{"keep"},
		"dry_run": true,
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !contains(plan.Create, "keep") {
		t.Fatalf("keep not sent: %v", plan.Create)
	}
	// ensure drop did not appear anywhere
	for _, sk := range plan.Skipped {
		if sk.Name == "drop" {
			t.Fatalf("drop should not be skipped entry: %v", plan.Skipped)
		}
	}
	if contains(plan.Create, "drop") {
		t.Fatalf("drop leaked: %v", plan.Create)
	}
}

func TestPeerBackendsSyncToPeerIncludeKeysDefault(t *testing.T) {
	ea, eb, srvA, _, _, _ := pairPeers(t)
	ctx := t.Context()

	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "kb", Host: "https://remote.example", APIType: "claude", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	secret := "secret-default-should-not-send"
	if err := ea.st.SetBackendKey(ctx, "test", "kb", secret); err != nil {
		t.Fatal(err)
	}

	code, plan, body := postPeerBackendsSyncToPeer(t, srvA, "builder", "", map[string]any{
		"dry_run": false,
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if bytes.Contains(body, []byte(secret)) {
		t.Fatalf("secret in response body")
	}
	// target should have the backend but no key
	b, err := eb.st.GetBackend(ctx, "kb")
	if err != nil {
		t.Fatalf("backend not synced: %v", err)
	}
	if b.HasKey {
		t.Fatal("key was sent by default")
	}
	k, _ := eb.st.BackendKey(ctx, "kb")
	if k != "" {
		t.Fatalf("key leaked to target: %q", k)
	}
	_ = plan
}

func TestPeerBackendsSyncToPeerKeyedNoLeak(t *testing.T) {
	ea, eb, srvA, srvB, _, _ := pairPeers(t)
	ctx := t.Context()

	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "kb", Host: "https://remote.example", APIType: "claude", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}
	secret := "super-secret-needle-123"
	if err := ea.st.SetBackendKey(ctx, "test", "kb", secret); err != nil {
		t.Fatal(err)
	}

	var logBuf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(prev) })

	_, srcSSE := dialSSE(t, srvA.URL+"/api/events")
	_, dstSSE := dialSSE(t, srvB.URL+"/api/events")

	code, _, body := postPeerBackendsSyncToPeer(t, srvA, "builder", "", map[string]any{
		"include_keys": true,
		"dry_run":      false,
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	time.Sleep(300 * time.Millisecond)

	if bytes.Contains(body, []byte(secret)) {
		t.Fatalf("secret in response body")
	}
	if strings.Contains(logBuf.String(), secret) {
		t.Fatalf("secret in log: %s", logBuf.String())
	}
	// collect any event frames published during the sync
	time.Sleep(100 * time.Millisecond)
	drain := func(c *sse) {
		if c == nil {
			return
		}
		for {
			select {
			case m := <-c.events:
				raw, _ := json.Marshal(m)
				if strings.Contains(string(raw), secret) {
					t.Fatalf("secret in event: %s", raw)
				}
			default:
				return
			}
		}
	}
	drain(srcSSE)
	drain(dstSSE)
	// key should actually be stored on target
	k, _ := eb.st.BackendKey(ctx, "kb")
	if k != secret {
		t.Fatalf("key not stored on target: %q", k)
	}
}

func TestPeerBackendsSyncToPeerFailureIsolation(t *testing.T) {
	ea, eb, srvA, _, _, _ := pairPeers(t)
	ctx := t.Context()

	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "bad", Host: "https://remote.example", APIType: "claude", Slots: 1,
		Models: []store.BackendModel{},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ea.st.CreateBackend(ctx, "test", store.Backend{
		Name: "good", Host: "https://remote.example", APIType: "claude", Slots: 1,
		Models: []store.BackendModel{{Model: "m1"}},
	}); err != nil {
		t.Fatal(err)
	}

	code, plan, _ := postPeerBackendsSyncToPeer(t, srvA, "builder", "", map[string]any{
		"dry_run": false,
	})
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if !containsSkipped(plan.Skipped, "bad") {
		t.Fatalf("bad not skipped: %v", plan.Skipped)
	}
	if _, err := eb.st.GetBackend(ctx, "good"); err != nil {
		t.Fatalf("good not created: %v", err)
	}
}
