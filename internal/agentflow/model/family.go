package model

import "strings"

// ModelFamily names the family a model belongs to, from its name (phase H2):
// models of one family tend to share blind spots, so a reviewer from the
// worker's family is a weaker check. Tag and size are ignored; an unknown name
// is its own family.
func ModelFamily(name string) string {
	n := strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	if i := strings.Index(n, ":"); i >= 0 {
		n = n[:i]
	}
	for _, f := range []struct{ prefix, family string }{
		{"qwen", "qwen"}, {"qwq", "qwen"}, {"mistral", "mistral"}, {"mixtral", "mistral"}, {"codestral", "mistral"}, {"devstral", "mistral"},
		{"gpt-oss", "gpt-oss"}, {"gpt", "openai"}, {"o1", "openai"}, {"o3", "openai"}, {"llama", "llama"}, {"deepseek", "deepseek"},
		{"gemma", "gemma"}, {"phi", "phi"}, {"kimi", "kimi"}, {"claude", "claude"}, {"glm", "glm"}, {"minimax", "minimax"},
		{"granite", "granite"}, {"command", "cohere"}, {"nemotron", "nemotron"},
	} {
		if strings.HasPrefix(n, f.prefix) {
			return f.family
		}
	}
	return n
}

// CoordinatorModelAllowed also checks the adapter because a native Claude CLI may use a model alias.
func CoordinatorModelAllowed(apiType, name string) bool {
	if apiType == "claude" {
		return false
	}
	switch ModelFamily(name) {
	case "claude", "sonnet", "opus", "haiku":
		return false
	default:
		return true
	}
}

// Review independence levels, from the best check to the worst.
const (
	IndependenceFamily    = "different_family"
	IndependenceModel     = "same_family"
	IndependenceSameModel = "same_model"
)

// ReviewIndependence says how independent a reviewer is of the worker whose
// work it checked; "" when either is unknown. This package-level form is the
// fallback for callers that have no backend/model labels: it uses the name
// table only.
func ReviewIndependence(worker, reviewer string) string {
	return Families{}.ReviewIndependence("", worker, "", reviewer)
}

// ReviewIndependence on Families compares two backend/model pairs through Of
// and returns different_family, same_family or same_model.
func (f Families) ReviewIndependence(workerBackend, workerModel, reviewerBackend, reviewerModel string) string {
	if workerModel == "" || reviewerModel == "" {
		return ""
	}
	if workerBackend == reviewerBackend && workerModel == reviewerModel {
		return IndependenceSameModel
	}
	if f.Of(workerBackend, workerModel) == f.Of(reviewerBackend, reviewerModel) {
		return IndependenceModel
	}
	return IndependenceFamily
}

// IsPlanningRole is a role whose output every later stage builds on.
func IsPlanningRole(role string) bool {
	switch role {
	case "planner", "architect", "critic", "compiler":
		return true
	}
	return false
}
