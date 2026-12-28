package engine

import "context"

// Need is one thing that only the owner can settle, and which page settles it (U14).
type Need struct {
	Project string `json:"project,omitempty"`
	Effort  int64  `json:"effort,omitempty"`
	Task    string `json:"task,omitempty"`
	Backend string `json:"backend,omitempty"`
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Since   int64  `json:"since,omitempty"`
}

// What settles a need.
const (
	NeedAnswers = "questions" // the requirements wizard
	NeedBuild   = "build"     // the build screen: work that cannot go on by itself
	NeedRelease = "release"   // the build screen: finished work that a check holds back
	NeedSeat    = "seat"      // the Seats page
	NeedBackend = "backend"   // the Backends page
	NeedNode    = "node"      // the Nodes page
	NeedService = "service"   // the menu
)

// ownerNeeds maps each attention kind that needs the owner to what settles it. A kind that is not here is
// news, and AF carries on without the owner.
var ownerNeeds = map[string]string{
	"questions":           NeedAnswers,
	"draft_failed":        NeedAnswers,
	"plan_halted":         NeedAnswers,
	"frd_contradiction":   NeedAnswers,
	"release_blocked":     NeedRelease,
	"stalled":             NeedBuild,
	"task_halted":         NeedBuild,
	"check_missing":       NeedBuild,
	"task_unassignable":   NeedBuild,
	"peer_result_blocked": NeedBuild,
	"seat_in_use":         NeedSeat,
	"seat_question":       NeedSeat,
	"seat_blocked":        NeedSeat,
	"seat_signed_out":     NeedSeat,
	"model_missing":       NeedBackend,
	"key_refused":         NeedBackend,
	"service_hold":        NeedService,
	"disk_low":            NeedService,
}

// OwnerNeeds lists everything that waits for the owner, over all projects.
func (e *Engine) OwnerNeeds(ctx context.Context) ([]Need, error) {
	items, err := e.Attention(ctx)
	if err != nil {
		return nil, err
	}
	out := []Need{}
	for _, it := range items {
		kind, needed := ownerNeeds[it.Kind]
		if !needed {
			continue
		}
		out = append(out, Need{Project: it.Project, Effort: it.Effort, Task: it.Task, Backend: it.Backend, Kind: kind, Message: it.Message, Since: it.Since})
	}
	return out, nil
}

// needsOf are the needs about one effort.
func needsOf(all []Need, effort int64) []Need {
	out := []Need{}
	for _, n := range all {
		if n.Effort == effort {
			out = append(out, n)
		}
	}
	return out
}
