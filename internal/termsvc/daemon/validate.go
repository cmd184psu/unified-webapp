// Package daemon implements the standalone terminal session daemon.
package daemon

// Valid reports whether name is a safe session name: letters, digits, '-' and '_' only.
// It matches mux.Valid so names accepted by the daemon are accepted by a multiplexer.
func Valid(name string) bool {
	if name == "" || len(name) > 200 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
