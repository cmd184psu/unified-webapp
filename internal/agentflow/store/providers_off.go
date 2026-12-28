package store

import (
	"context"
	"encoding/json"
	"slices"
)

// providersOffKey names the providers that the owner has switched off on this computer. The providers themselves are
// the same on every computer, so this setting is not shared.
const providersOffKey = "providers_off_here"

func parseProvidersOff(v string) (map[string]bool, error) {
	var names []string
	if v != "" && json.Unmarshal([]byte(v), &names) != nil {
		return nil, Invalid(providersOffKey, "must be a JSON list of providers")
	}
	out := map[string]bool{}
	for _, name := range names {
		out[name] = true
	}
	return out, nil
}

// SwitchProviderHere lets a provider work on this computer, or not. The other computers keep their own switch.
func (s *Store) SwitchProviderHere(ctx context.Context, name string, on bool) error {
	set, err := s.GetSettings(ctx)
	if err != nil {
		return err
	}
	names := []string{}
	for off := range set.ProvidersOff {
		if off != name {
			names = append(names, off)
		}
	}
	if !on {
		names = append(names, name)
	}
	slices.Sort(names)
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return s.SetRawSetting(ctx, providersOffKey, string(raw))
}
