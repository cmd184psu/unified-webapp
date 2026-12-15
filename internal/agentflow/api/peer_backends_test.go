package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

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
	famNames, _ := eb.st.ListFamilyNames(ctx)
	t.Logf("families after add: %v", famNames)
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
	if containsStr(names, "fam1") {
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
	famNames, _ := eb.st.ListFamilyNames(ctx)
	t.Logf("families after add: %v", famNames)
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
	t.Logf("apply plan=%+v", plan)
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
	if !containsStr(names, "fam1") {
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

	_ = eb.st.AddFamily(ctx, "test", "oldfam")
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
	_ = eb.st.AddFamily(ctx, "test", "newfam")

	body := map[string]any{
		"backends": []map[string]any{
			{"name": "claude", "host": "", "api_type": "claude", "slots": 1,
				"models": []map[string]any{{"model": "claude-sonnet-5-5", "family": "newfam"}}},
		},
		"dry_run": false,
	}
	code, plan := postPeerBackendSync(t, srvB, keyAtoB, body)
	t.Logf("plan=%+v", plan)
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
	if resp.StatusCode < 400 {
		t.Fatalf("unauth status %d", resp.StatusCode)
	}

	// disabled peer
	p, _ := eb.st.GetPeer(ctx, "laptop")
	p.Enabled = false
	_ = eb.st.UpsertPeer(ctx, p)
	code, _ := postPeerBackendSync(t, srvB, keyAtoB, body)
	if code < 400 {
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

func containsStr(list []string, v string) bool {
	return contains(list, v)
}
