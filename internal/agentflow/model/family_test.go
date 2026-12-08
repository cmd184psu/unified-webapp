package model

import "testing"

func TestModelFamily(t *testing.T) {
	for name, want := range map[string]string{
		"qwen3.6:35b-a3b-mxfp8": "qwen", "qwen3-coder:30b": "qwen", "qwen2.5-coder:14b": "qwen",
		"mistral-small3.2:latest": "mistral", "gpt-oss:20b": "gpt-oss", "llama3.2:3b": "llama",
		"opencode/big-pickle": "big-pickle", "space-bunny-free": "space-bunny-free", "kimi-k3": "kimi",
		"moonshotai/kimi-k2.5": "kimi", "": "",
	} {
		if got := ModelFamily(name); got != want {
			t.Errorf("ModelFamily(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestReviewIndependence(t *testing.T) {
	for _, c := range []struct{ w, r, want string }{
		{"qwen3.6:35b", "qwen3-coder:30b", IndependenceModel},
		{"qwen3.6:35b", "mistral-small3.2", IndependenceFamily},
		{"qwen3.6:35b", "qwen3.6:35b", IndependenceSameModel},
		{"", "mistral", ""}, {"qwen3", "", ""},
	} {
		if got := ReviewIndependence(c.w, c.r); got != c.want {
			t.Errorf("ReviewIndependence(%q,%q) = %q, want %q", c.w, c.r, got, c.want)
		}
	}
}

func TestFamiliesReviewIndependenceUnlabeledAgrees(t *testing.T) {
	fams := Families{}
	cases := []struct{ w, r string }{
		{"qwen3.6:35b", "qwen3-coder:30b"},
		{"qwen3.6:35b", "mistral-small3.2"},
		{"qwen3.6:35b", "qwen3.6:35b"},
	}
	for _, c := range cases {
		if got := fams.ReviewIndependence("", c.w, "", c.r); got != ReviewIndependence(c.w, c.r) {
			t.Errorf("method %q != name table %q for %q/%q", got, ReviewIndependence(c.w, c.r), c.w, c.r)
		}
	}
	if got := fams.ReviewIndependence("", "", "", "mistral"); got != "" {
		t.Errorf("empty worker should be empty, got %q", got)
	}
}

func TestFamiliesReviewIndependenceLabeledDiffers(t *testing.T) {
	fams := NewFamilies(map[string]string{
		FamilyKey("opencode", "reflection"):  "beam",
		FamilyKey("opencode", "reflection2"): "beam",
	})
	if got := fams.ReviewIndependence("opencode", "reflection", "opencode", "reflection2"); got != IndependenceModel {
		t.Errorf("labeled method = %q, want %q", got, IndependenceModel)
	}
	if got := ReviewIndependence("reflection", "reflection2"); got != IndependenceFamily {
		t.Errorf("name table = %q, want %q", got, IndependenceFamily)
	}
	if fams.ReviewIndependence("opencode", "reflection", "opencode", "reflection") != IndependenceSameModel {
		t.Error("same pair should be same_model")
	}
}
