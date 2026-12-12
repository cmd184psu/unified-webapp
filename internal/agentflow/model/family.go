package model

import "strings"

// CoordinatorModelAllowed reports whether a model may coordinate. The adapter
// check catches a native Claude CLI alias; the name is cut to its final path
// segment and colon prefix so an alias such as anthropic/claude:latest is seen,
// then the four Claude names are rejected directly with no prefix table.
func CoordinatorModelAllowed(apiType, name string) bool {
	if apiType == "claude" {
		return false
	}
	n := strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(n, "/"); i >= 0 {
		n = n[i+1:]
	}
	if i := strings.Index(n, ":"); i >= 0 {
		n = n[:i]
	}
	switch n {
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
// fallback for callers that have no backend/model labels: it uses the model
// name only.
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
