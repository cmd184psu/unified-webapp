package store

import (
	"encoding/json"
	"strings"
)

const homeAccountsKey = "home_accounts"

// parseHomeAccounts reads which account belongs to which home, as the owner set it (H15).
func parseHomeAccounts(v string) (map[string]string, error) {
	out := map[string]string{}
	if v == "" {
		return out, nil
	}
	if json.Unmarshal([]byte(v), &out) != nil {
		return nil, Invalid(homeAccountsKey, "must be a JSON object of accounts by home")
	}
	return out, nil
}

// HomeAccount is the account that belongs to a home, empty when nobody said. The makers use the same names for their
// homes; only those of Freebuff are kept under the plain name.
func (s Settings) HomeAccount(provider, home string) string {
	return s.HomeAccounts[homeAccountKey(provider, home)]
}

func homeAccountKey(provider, home string) string {
	if provider == "" || provider == "freebuff" {
		return home
	}
	return provider + "/" + home
}

// WithHomeAccount is the setting's text with one home's account changed; an empty account takes it out.
func (s Settings) WithHomeAccount(provider, home, account string) (key, text string) {
	key = homeAccountKey(provider, home)
	next := map[string]string{}
	for h, a := range s.HomeAccounts {
		next[h] = a
	}
	next[key] = strings.TrimSpace(account)
	if next[key] == "" {
		delete(next, key)
	}
	raw, _ := json.Marshal(next)
	return homeAccountsKey, string(raw)
}
