package model

import "testing"

func TestFamiliesResolutionOrder(t *testing.T) {
	fams := NewFamilies(map[string]string{
		FamilyKey("b", "m"): "deepseek",
	})
	// label wins over model itself
	if got := fams.Of("b", "m"); got != "deepseek" {
		t.Errorf("Of labeled = %q, want deepseek", got)
	}
	// unlabeled model resolves to its own name
	if got := fams.Of("b", "gpt-5"); got != "gpt-5" {
		t.Errorf("Of unlabeled = %q, want gpt-5", got)
	}
	// model itself when unknown
	if got := fams.Of("b", "totally-new-model"); got != "totally-new-model" {
		t.Errorf("Of unlabeled unknown = %q, want model itself", got)
	}
}

func TestFamiliesUnlabeledModels(t *testing.T) {
	fams := Families{}
	// unlabeled resolves to its own name
	if got := fams.Of("b", "gpt-5"); got != "gpt-5" {
		t.Errorf("got %q want gpt-5", got)
	}
	if got := fams.Of("b", "gpt-6"); got != "gpt-6" {
		t.Errorf("got %q want gpt-6", got)
	}
	// unlabeled unknown is its own family
	if got := fams.Of("b", "foo"); got != "foo" {
		t.Errorf("got %q want foo", got)
	}
	// unlabeled model cannot review itself
	if fams.Of("b", "foo") != fams.Of("b", "foo") {
		t.Error("same model should resolve to same family")
	}
}

func TestFamiliesTwoSeatsDeepseek(t *testing.T) {
	fams := NewFamilies(map[string]string{
		FamilyKey("fb-1", "fb-1"): "deepseek",
		FamilyKey("fb-2", "fb-2"): "deepseek",
	})
	// two seats labeled deepseek never review each other
	if fams.Of("fb-1", "fb-1") != fams.Of("fb-2", "fb-2") {
		t.Error("labeled seats should share family")
	}
	// unlabeled one and deepseek one may
	fams2 := NewFamilies(map[string]string{
		FamilyKey("fb-2", "fb-2"): "deepseek",
	})
	if fams2.Of("fb-1", "fb-1") == fams2.Of("fb-2", "fb-2") {
		t.Error("unlabeled and deepseek should differ")
	}
}

func TestFamiliesReflectionBeam(t *testing.T) {
	fams := NewFamilies(map[string]string{
		FamilyKey("opencode", "reflection"):  "beam",
		FamilyKey("opencode", "reflection2"): "beam",
	})
	// labeled never review each other
	if fams.Of("opencode", "reflection") != fams.Of("opencode", "reflection2") {
		t.Error("labeled reflection seats should share family")
	}
	// unlabeled follow same-model rule
	unlabeled := Families{}
	if unlabeled.Of("opencode", "reflection") == unlabeled.Of("opencode", "reflection2") {
		t.Error("unlabeled reflection and reflection2 should not share family")
	}
	if unlabeled.Of("opencode", "reflection") != "reflection" {
		t.Errorf("got %q want reflection", unlabeled.Of("opencode", "reflection"))
	}
}

func TestFamiliesLabelChangesResult(t *testing.T) {
	fams := Families{}
	// no label resolves to its own name
	if got := fams.Of("b", "m"); got != "m" {
		t.Fatalf("Of unlabeled = %q, want m", got)
	}
	// setting a label changes the result
	fams.Set("b", "m", "beam")
	if got := fams.Of("b", "m"); got != "beam" {
		t.Fatalf("Of labeled = %q, want beam", got)
	}
	// Beam on two backends is one family
	fams2 := NewFamilies(map[string]string{
		FamilyKey("opencode", "reflection"):  "beam",
		FamilyKey("opencode", "reflection2"): "beam",
	})
	if fams2.Of("opencode", "reflection") != fams2.Of("opencode", "reflection2") {
		t.Error("Beam on two backends should be one family")
	}
}
