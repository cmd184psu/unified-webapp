package store

import (
	"encoding/json"
	"slices"
)

// fastHomesKey lists the homes whose seats work on the fast form of their model. The others work on the form
// that costs the account less.
const fastHomesKey = "fast_homes"

func parseFastHomes(v string) ([]string, error) {
	if v == "" {
		return nil, nil
	}
	var out []string
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil, Invalid(fastHomesKey, "must be a JSON list of homes")
	}
	return out, nil
}

// WithFastHome is the setting's text with one home put on the fast model or taken off it.
func (s Settings) WithFastHome(home string, fast bool) (key, text string) {
	next := []string{}
	for _, h := range s.FastHomes {
		if h != home {
			next = append(next, h)
		}
	}
	if fast {
		next = append(next, home)
	}
	slices.Sort(next)
	raw, _ := json.Marshal(next)
	return fastHomesKey, string(raw)
}
