//go:build !darwin

package sandbox

import (
	"fmt"
	"os/exec"
)

// Wrap is argv inside the fence: an empty folder or file lies over all that is closed.
func (f Fence) Wrap(argv []string) ([]string, error) {
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		return nil, fmt.Errorf("sandbox: a seat needs bwrap: %w", err)
	}
	owners, err := ownersFiles()
	if err != nil {
		return nil, err
	}
	out := []string{bwrap, "--dev-bind", "/", "/"}
	for _, path := range f.Closed {
		out = append(out, blankArgs(resolved(path), resolved(path))...)
	}
	for _, path := range f.Open {
		out = append(out, "--bind-try", resolved(path), resolved(path))
	}
	for _, path := range owners {
		out = append(out, blankArgs(path, path)...)
	}
	return append(append(out, "--"), argv...), nil
}
