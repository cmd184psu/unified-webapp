package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"path"
	"strings"

	"cmd184psu/unified-webapp/internal/platform/config"
)

// sha256HashPrefix is the prefix stored on every NamedHash entry in
// config.AuthConfig.APIKeys, ahead of the lowercase hex-encoded SHA-256 digest
// of the key string.
const sha256HashPrefix = "sha256:"

// checkAPIKey extracts a presented API key from r -- an Authorization: Bearer
// header first, falling back to X-API-Key if that header is absent or not
// Bearer-shaped -- and compares its SHA-256 digest against every entry in
// keys, returning the name of the first match whose scope includes module.
//
// A missing, malformed, or unrecognized key is a silent (\"\", false): no
// error, no logging, so callers can fall through to cookie auth. checkAPIKey
// only reads r; it never touches cookies or a ResponseWriter and never
// creates a session.
func checkAPIKey(keys []config.NamedHash, module string, r *http.Request) (name string, ok bool) {
	k, ok := matchAPIKey(keys, module, r)
	return k.Name, ok
}

func keyPurposeAllows(k config.NamedHash, module, route string) bool {
	switch config.EffectiveKeyPurpose(k.Name, k.Purpose) {
	case config.APIKeyOperator:
		return true
	case config.APIKeyPeerTransport:
		return module == "agentflow" && strings.HasPrefix(route, "/api/peer/") && path.Clean(route) == route
	default:
		return false
	}
}

func matchAPIKey(keys []config.NamedHash, module string, r *http.Request) (config.NamedHash, bool) {
	presented := extractAPIKey(r)
	if presented == "" {
		return config.NamedHash{}, false
	}

	sum := sha256.Sum256([]byte(presented))
	presentedHex := hex.EncodeToString(sum[:])

	for _, entry := range keys {
		entryHex, ok := strings.CutPrefix(entry.Hash, sha256HashPrefix)
		if !ok {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(presentedHex), []byte(entryHex)) == 1 && KeyAllowsModule(entry.Modules, module) && keyPurposeAllows(entry, module, r.URL.Path) {
			return entry, true
		}
	}
	return config.NamedHash{}, false
}

// KeyAllowsModule reports whether an API key scoped to modules works on module.
// An empty scope (a legacy key) and "*" both mean every module.
func KeyAllowsModule(modules []string, module string) bool {
	if module == config.AgentflowHostGrantScope {
		return len(modules) == 1 && modules[0] == module
	}
	if len(modules) == 0 {
		return true
	}
	for _, m := range modules {
		if m == config.AllModules || m == module {
			return true
		}
	}
	return false
}

func agentflowHostGrantRequest(r *http.Request) bool {
	if r.Method != http.MethodPut {
		return false
	}
	path, prefixed := strings.CutPrefix(r.URL.Path, "/api/backends/")
	backend, suffixed := strings.CutSuffix(path, "/unconfined-verification")
	return prefixed && suffixed && backend != "" && backend != "." && backend != ".." && !strings.Contains(backend, "/")
}

// extractAPIKey reads the presented key value from r: the Authorization
// header's Bearer token if present and well-formed, otherwise the
// X-API-Key header. It returns "" if neither is present.
func extractAPIKey(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); auth != "" {
		const prefix = "Bearer "
		if strings.HasPrefix(auth, prefix) {
			return strings.TrimPrefix(auth, prefix)
		}
	}
	return r.Header.Get("X-API-Key")
}
