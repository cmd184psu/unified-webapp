package store

import (
	"slices"
	"testing"
)

// Every setting is either shared by the nodes of a cluster or belongs to one computer. A new one has to be
// put on one of the two lists.
func TestEverySettingIsSharedOrANodesOwn(t *testing.T) {
	s, _ := openTemp(t)
	all, err := s.RawSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	keys := slices.Clone(unstoredKeys)
	for key := range all {
		keys = append(keys, key)
	}
	for _, info := range SettingsList() {
		keys = append(keys, info.Key)
	}
	for _, key := range keys {
		shared, own := slices.Contains(sharedSettings, key), slices.Contains(ownSettings, key)
		if shared == own {
			t.Errorf("%s: shared %v, the node's own %v; it must be on exactly one list", key, shared, own)
		}
	}
	for _, key := range append(slices.Clone(sharedSettings), ownSettings...) {
		if !slices.Contains(keys, key) {
			t.Errorf("%s is on a list but is not a setting", key)
		}
	}
}
