package api

import (
	"context"
	"path/filepath"

	"cmd184psu/unified-webapp/internal/agentflow/sandbox"
)

// fenced is a seat's command behind the fence. A seat works in many projects and what it reads goes to its provider,
// so AF's database and keys, the other seats' homes and the owner's own files are closed to it.
func (m *SeatManager) fenced(ctx context.Context, command []string, home string) ([]string, error) {
	if m.DataDir == "" {
		return command, nil
	}
	fence := sandbox.Fence{
		Closed: []string{m.DataDir},
		Open:   []string{filepath.Join(m.DataDir, "stages"), filepath.Join(m.DataDir, "worktrees")},
	}
	if homes := m.seatHomesRoot(ctx); homes != "" {
		fence.Closed = append(fence.Closed, filepath.Dir(homes)) // with the socket that drives every terminal
		fence.Open = append(fence.Open, filepath.Join(homes, home))
	}
	return fence.Wrap(command)
}
