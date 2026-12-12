package model

import "testing"

func TestCoordinatorModelAllowed(t *testing.T) {
	for _, c := range []struct {
		apiType, name string
		want          bool
	}{
		{"ollama", "claude", false},
		{"ollama", "sonnet", false},
		{"ollama", "opus", false},
		{"ollama", "haiku", false},
		{"ollama", "Claude", false},
		{"ollama", "anthropic/claude:latest", false},
		{"ollama", "x/sonnet:foo", false},
		{"claude", "gpt-4", false},
		{"ollama", "gpt-4", true},
		{"ollama", "qwen3.6", true},
		{"", "", true},
	} {
		if got := CoordinatorModelAllowed(c.apiType, c.name); got != c.want {
			t.Errorf("CoordinatorModelAllowed(%q,%q) = %v, want %v", c.apiType, c.name, got, c.want)
		}
	}
}

func TestReviewIndependence(t *testing.T) {
	for _, c := range []struct{ w, r, want string }{
		{"qwen3.6:35b", "qwen3-coder:30b", IndependenceFamily},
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
			t.Errorf("method %q != model name %q for %q/%q", got, ReviewIndependence(c.w, c.r), c.w, c.r)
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
		t.Errorf("model name = %q, want %q", got, IndependenceFamily)
	}
	if fams.ReviewIndependence("opencode", "reflection", "opencode", "reflection") != IndependenceSameModel {
		t.Error("same pair should be same_model")
	}
}
