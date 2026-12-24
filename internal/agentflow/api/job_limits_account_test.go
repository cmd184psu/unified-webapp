package api

import (
	"net/http"
	"testing"
)

func TestBackendAccountLabelAPI(t *testing.T) {
	e := newEnv(t, envOpt{})
	body := backendReq("acct")
	body["account"] = "shared"
	out := decode[backendResult](t, e.ok("POST", "/api/backends", body, http.StatusCreated))
	if out.Backend.Account != "shared" {
		t.Fatalf("created account = %q, want shared", out.Backend.Account)
	}
	patched := decode[backendResult](t, e.ok("PATCH", "/api/backends/acct", map[string]any{"account": "other"}, http.StatusOK))
	if patched.Backend.Account != "other" {
		t.Fatalf("patched account = %q, want other", patched.Backend.Account)
	}
	bad := backendReq("badacct")
	bad["account"] = "bad\nline"
	e.field("POST", "/api/backends", bad, "account")
}

func TestJobLimitSettingsAPI(t *testing.T) {
	e := newEnv(t, envOpt{})
	s := decode[map[string]any](t, e.ok("GET", "/api/settings", nil, http.StatusOK))
	if s["job_per_account_limit"] != float64(4) || s["job_node_limit"] != float64(4) || s["job_build_limit"] != float64(2) {
		t.Fatalf("job limit defaults = %v/%v/%v, want 4/4/2", s["job_per_account_limit"], s["job_node_limit"], s["job_build_limit"])
	}
	s = decode[map[string]any](t, e.ok("PUT", "/api/settings", map[string]any{"job_per_account_limit": 2, "job_node_limit": 3, "job_build_limit": 4}, http.StatusOK))
	if s["job_per_account_limit"] != float64(2) || s["job_node_limit"] != float64(3) || s["job_build_limit"] != float64(4) {
		t.Fatalf("job limits = %v/%v/%v, want 2/3/4", s["job_per_account_limit"], s["job_node_limit"], s["job_build_limit"])
	}
	e.field("PUT", "/api/settings", map[string]any{"job_per_account_limit": 0}, "job_per_account_limit")
	e.field("PUT", "/api/settings", map[string]any{"job_node_limit": -1}, "job_node_limit")
	e.field("PUT", "/api/settings", map[string]any{"job_build_limit": 0}, "job_build_limit")
	e.field("PUT", "/api/settings", map[string]any{"job_build_limit": -3}, "job_build_limit")
}

func TestConfigRoundTripCarriesAccountAndJobLimits(t *testing.T) {
	srv := fakeOllamaCaps(t, map[string][]string{"m1": {"completion", "tools"}})
	a := newEnv(t, envOpt{})
	b := backendReq("acctcfg")
	b["host"] = srv.URL
	b["account"] = "shared-login"
	b["models"] = []map[string]any{{"model": "m1"}}
	a.ok("POST", "/api/backends", b, http.StatusCreated)
	a.ok("PUT", "/api/settings", map[string]any{"job_per_account_limit": 2, "job_node_limit": 5, "job_build_limit": 3}, http.StatusOK)

	doc := exportDoc(t, a)
	if len(doc.Backends) != 1 || doc.Backends[0].Account != "shared-login" {
		t.Fatalf("exported account = %+v, want shared-login", doc.Backends)
	}
	if doc.Settings["job_per_account_limit"] != float64(2) || doc.Settings["job_node_limit"] != float64(5) || doc.Settings["job_build_limit"] != float64(3) {
		t.Fatalf("exported job limits = %v/%v/%v, want 2/5/3", doc.Settings["job_per_account_limit"], doc.Settings["job_node_limit"], doc.Settings["job_build_limit"])
	}

	c := newEnv(t, envOpt{})
	importCfg(c, doc, true, http.StatusOK)
	bs := decode[[]BackendView](t, c.ok("GET", "/api/backends", nil, http.StatusOK))
	if len(bs) != 1 || bs[0].Account != "shared-login" {
		t.Fatalf("imported account = %+v, want shared-login", bs)
	}
	s := decode[map[string]any](t, c.ok("GET", "/api/settings", nil, http.StatusOK))
	if s["job_per_account_limit"] != float64(2) || s["job_node_limit"] != float64(5) || s["job_build_limit"] != float64(3) {
		t.Fatalf("imported job limits = %v/%v/%v, want 2/5/3", s["job_per_account_limit"], s["job_node_limit"], s["job_build_limit"])
	}
}
