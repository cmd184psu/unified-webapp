package api

import (
	"context"
	"os"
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
	return dir, os.MkdirAll(dir, 0o700)
}
