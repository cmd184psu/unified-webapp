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

// WithHomeAccount is the setting's text with one home's account changed; an empty account takes it out.
func (s Settings) WithHomeAccount(home, account string) (key, text string) {
	next := map[string]string{}
	for h, a := range s.HomeAccounts {
		next[h] = a
	}
	next[home] = strings.TrimSpace(account)
	if next[home] == "" {
		delete(next, home)
	}
	raw, _ := json.Marshal(next)
	return homeAccountsKey, string(raw)
}
