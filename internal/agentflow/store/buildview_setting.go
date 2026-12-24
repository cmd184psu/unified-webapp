package store

import (
	"slices"
	"strings"
)

const buildViewKey = "build_view"

// buildViews are the views of the build screen. The first one is the default.
var buildViews = []string{"board", "checklist", "seats"}

func parseBuildView(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return buildViews[0], nil
	}
	if !slices.Contains(buildViews, v) {
		return "", Invalid(buildViewKey, "must be one of "+strings.Join(buildViews, ", "))
	}
	return v, nil
}
