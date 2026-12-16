package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/termsvc/proto"
)

// ErrHomeOutsideRoot is returned when a session home is not under the homes root.
var ErrHomeOutsideRoot = errors.New("termsvc: home is outside homes root")

// ValidateHome rejects a non-empty home that does not resolve under homesRoot.
func ValidateHome(home, homesRoot string) error {
	if home == "" {
		return nil
	}
	if homesRoot == "" {
		return ErrHomeOutsideRoot
	}
	rootClean, err := resolvePath(homesRoot)
	if err != nil {
		return err
	}
	homePath := home
	if !filepath.IsAbs(homePath) {
		homePath = filepath.Join(homesRoot, homePath)
	}
	homeClean, err := resolvePath(homePath)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(rootClean, homeClean)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ErrHomeOutsideRoot
	}
	return nil
}

// resolvePath returns the cleaned absolute path, resolving symlinks on the
// longest existing ancestor so not-yet-created homes compare correctly.
func resolvePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	name := abs
	var suffix []string
	for {
		resolved, err := filepath.EvalSymlinks(name)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		}
		parent := filepath.Dir(name)
		if parent == name {
			return abs, nil
		}
		suffix = append(suffix, filepath.Base(name))
		name = parent
	}
}

// PrepareHome validates home under homesRoot and creates it with mode 0700.
func PrepareHome(home, homesRoot string) error {
	if home == "" {
		return nil
	}
	if err := ValidateHome(home, homesRoot); err != nil {
		return err
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(homesRoot, home)
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	return os.Chmod(home, 0700)
}

// HomeEnv returns the HOME and XDG variables for a session home.
func HomeEnv(home string) []string {
	if home == "" {
		return nil
	}
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
	}
}

// ApplyHome prepares spec.Home and replaces HOME/XDG entries in spec.Env so
// the session sees only its own home.
func ApplyHome(spec proto.Spec, homesRoot string) (proto.Spec, error) {
	if spec.Home == "" {
		return spec, nil
	}
	if err := PrepareHome(spec.Home, homesRoot); err != nil {
		return spec, err
	}
	if !filepath.IsAbs(spec.Home) {
		spec.Home = filepath.Join(homesRoot, spec.Home)
	}
	env := make([]string, 0, len(spec.Env)+4)
	for _, entry := range spec.Env {
		key := entry
		if i := strings.IndexByte(entry, '='); i >= 0 {
			key = entry[:i]
		}
		switch key {
		case "HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME":
			continue
		}
		env = append(env, entry)
	}
	spec.Env = append(env, HomeEnv(spec.Home)...)
	return spec, nil
}
