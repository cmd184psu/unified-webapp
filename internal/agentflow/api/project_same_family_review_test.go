package api

import "testing"

func TestProjectAllowSameFamilyReviewAndHealthWarning(t *testing.T) {
	e := newEnv(t, envOpt{})
	dir := repo(t)
	flag := func(body []byte) any { return decode[map[string]any](t, body)["allow_same_family_review"] }
	if got := flag(e.ok("POST", "/api/projects", map[string]any{"slug": "p", "repo_path": dir}, 201)); got != false {
		t.Fatalf("default = %v, want false", got)
	}
	health := func() map[string]any { return decode[map[string]any](t, e.ok("GET", "/api/health", nil, 200)) }
	if _, ok := health()["same_family_review"]; ok {
		t.Fatal("health warns with no project allowing same-family review")
	}
	if got := flag(e.ok("PATCH", "/api/projects/p", `{"allow_same_family_review":true}`, 200)); got != true {
		t.Fatalf("after enabling = %v", got)
	}
	if got := flag(e.ok("PATCH", "/api/projects/p", `{"base_branch":"main"}`, 200)); got != true {
		t.Fatalf("an unrelated patch cleared the flag: %v", got)
	}
	w, _ := health()["same_family_review"].([]any)
	if len(w) != 1 || w[0] != "p" {
		t.Fatalf("health same_family_review = %v, want [p]", w)
	}
	e.ok("PATCH", "/api/projects/p", `{"allow_same_family_review":false}`, 200)
	if _, ok := health()["same_family_review"]; ok {
		t.Fatal("health still warns after the flag was cleared")
	}
}
