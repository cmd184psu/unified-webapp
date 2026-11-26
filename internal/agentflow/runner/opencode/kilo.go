package opencode

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// This identifies only Kilo's host-side login inputs. Project files and
// writable stage setup errors must retain their ordinary failure handling.
var errKiloLoginUnavailable = errors.New("Kilo login unavailable")

func requireKiloLoginPath(path string, mode os.FileMode) error {
	info, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("opencode: kilo: inspect login input: %w", err)
	}
	if err != nil || info.Mode().Type() != mode {
		return fmt.Errorf("opencode: kilo: %w: expected %s; log in with the Kilo CLI first", errKiloLoginUnavailable, path)
	}
	return nil
}

// kiloDirs prepares the read-only Kilo state a sandboxed run needs. Kilo keeps
// its provider config in ~/.config/kilo and its login in
// ~/.local/share/kilo/auth.json. The config directory is bound read-only; the
// auth file is exposed through the stage's own data directory so Kilo can
// create its session database there without writing to the real one. The link
// is not a copy of the credential: on macOS Seatbelt denies writes that resolve
// outside the stage, and bwrap binds the target read-only.
//
// macOS cannot remap a mount, so its bind destinations are the host paths
// themselves; bwrap uses /sandbox paths. The generated opencode config is not
// used by Kilo, so this only affects the environment and mounts.
func kiloDirs(stageDir string) ([]sandbox.Bind, map[string]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, nil, fmt.Errorf("opencode: kilo: user home: %w", err)
	}
	if home == "" {
		return nil, nil, fmt.Errorf("opencode: kilo: user home is empty")
	}
	config := filepath.Join(home, ".config", "kilo")
	auth := filepath.Join(home, ".local", "share", "kilo", "auth.json")
	if err := requireKiloLoginPath(config, os.ModeDir); err != nil {
		return nil, nil, err
	}
	if err := requireKiloLoginPath(auth, 0); err != nil {
		return nil, nil, err
	}
	// Kilo writes its session database and repos under XDG_DATA_HOME. Keep that
	// in the stage's writable home and link only the auth file into it.
	dataDir := filepath.Join(HomeDir(stageDir), ".local", "share", "kilo")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("opencode: kilo: stage data: %w", err)
	}
	link := filepath.Join(dataDir, "auth.json")
	if err := os.Remove(link); err != nil && !os.IsNotExist(err) {
		return nil, nil, fmt.Errorf("opencode: kilo: replace auth link: %w", err)
	}
	env := map[string]string{}
	var binds []sandbox.Bind
	if runtime.GOOS == "darwin" {
		// Seatbelt cannot remap paths: the config and auth are read at their host
		// paths, and writes outside the stage home are denied by the profile.
		env["XDG_CONFIG_HOME"] = filepath.Join(home, ".config")
		binds = append(binds,
			sandbox.Bind{Src: config, Dst: config},
			sandbox.Bind{Src: auth, Dst: auth},
		)
		if err := os.Symlink(auth, link); err != nil {
			return nil, nil, fmt.Errorf("opencode: kilo: auth link: %w", err)
		}
		return binds, env, nil
	}
	// bwrap can place both the config directory and the single auth file at
	// /sandbox, while the stage home remains writable.
	env["XDG_CONFIG_HOME"] = "/sandbox/kilo-config"
	const authBind = "/sandbox/kilo-auth"
	binds = append(binds,
		sandbox.Bind{Src: config, Dst: "/sandbox/kilo-config/kilo"},
		sandbox.Bind{Src: auth, Dst: authBind},
	)
	if err := os.Symlink(authBind, link); err != nil {
		return nil, nil, fmt.Errorf("opencode: kilo: auth link: %w", err)
	}
	return binds, env, nil
}
