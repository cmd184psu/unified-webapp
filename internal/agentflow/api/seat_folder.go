package api

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// startFolder is where a seat's program starts: a folder of its own inside its home, unless somebody chose one for
// the seat. Its jobs name their own copies, so nothing belongs here. A seat that started in a shared checkout left
// files there and looked for its job's code in it, and one that started in "/" had AF's data opened by its fence.
func (m *SeatManager) startFolder(ctx context.Context, s store.Seat, home string) (string, error) {
	if dir := strings.TrimSpace(s.Workdir); dir != "" && dir != "/" {
		return dir, nil
	}
	homes := m.seatHomesRoot(ctx)
	if homes == "" {
		return s.Workdir, nil
	}
	dir := filepath.Join(homes, home, "start", s.Callsign)
	if err := os.MkdirAll(dir, 0o700); err != nil || !isGrokSeat(s) {
		return dir, err
	}
	return dir, ownRepository(ctx, dir)
}

// ownRepository makes a folder a repository of its own. Grok takes the repository around its folder as its project: that
// would be the one AF runs from, and it asks the owner to trust all of it before it does anything.
func ownRepository(ctx context.Context, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	if out, err := exec.CommandContext(ctx, "git", "init", "-q", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("a repository for %s: %w: %s", dir, err, out)
	}
	return nil
}
