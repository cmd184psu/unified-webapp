package sandbox

import "path/filepath"

// homeSecrets are paths under the server user's HOME that a stage may never
// read or write. Exact names; homeSecretRegex covers the key-file families.
var homeSecrets = []string{
	".ssh", ".gnupg", ".aws", ".netrc", ".git-credentials", ".config/gh",
	".local/share/opencode/auth.json", ".unified_common.pin", ".unified-webapp.json",
	".codex/auth.json", ".grok/auth.json", ".claude.json", ".claude/.credentials.json",
}

// homeSecretRegex matches dotfiles in HOME that hold API keys: ~/.x_api,
// ~/.x_api_key, ~/.x_chat_api, ~/.beam_*, ~/.reflection*.
const homeSecretRegex = `^%s/\.([A-Za-z0-9_-]*_api[A-Za-z0-9_]*|beam_[^/]*|reflection[^/]*|api_key[^/]*)$`

// dataDirOf returns the agentflow data dir holding the stage home: the nearest
// ancestor that contains agentflow.db, or "" when there is none (tests).
func dataDirOf(home string) string {
	for d := filepath.Dir(home); d != "/" && d != "."; d = filepath.Dir(d) {
		if exists(filepath.Join(d, "agentflow.db")) {
			return d
		}
	}
	return ""
}
