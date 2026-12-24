package api

import (
	"net/http"
	"strings"
	"testing"

	"cmd184psu/unified-webapp/internal/agentflow/engine"
)

func TestWorkListsCardsInTheOwnersOrder(t *testing.T) {
	f := newFlow(t, envOpt{widthZero: true})
	f.ok("POST", "/api/projects", map[string]any{"slug": "p2", "repo_path": repo(t)}, http.StatusCreated)
	second := decode[EffortView](t, f.ok("POST", "/api/projects/p2/efforts", map[string]any{"title": "second"}, http.StatusCreated))

	board := decode[engine.WorkBoard](t, f.ok("GET", "/api/work", nil, http.StatusOK))
	if len(board.Cards) != 2 || board.Cards[0].Effort != f.effort {
		t.Fatalf("cards = %+v, want both efforts, the first one first", board.Cards)
	}
	board = decode[engine.WorkBoard](t, f.ok("PUT", "/api/work/order", map[string]any{"efforts": []int64{second.ID, f.effort}}, http.StatusOK))
	if board.Cards[0].Effort != second.ID {
		t.Errorf("first card after the drag = %+v, want %d", board.Cards[0], second.ID)
	}
	f.ok("PUT", "/api/work/order", map[string]any{"efforts": []int64{9999}}, http.StatusNotFound)
}

func TestBuildShowsTheFilesOfAPlannedEffort(t *testing.T) {
	f := newFlow(t, envOpt{})
	view := decode[engine.BuildView](t, f.ok("GET", f.base+"/build", nil, http.StatusOK))
	if view.Phase != engine.PhaseDocuments || len(view.Files) != 0 {
		t.Fatalf("view before any requirements = %+v", view)
	}
	f.planned()
	view = decode[engine.BuildView](t, f.ok("GET", f.base+"/build", nil, http.StatusOK))
	if view.Phase != engine.PhaseQueued || len(view.Files) == 0 || view.Files[0].State != engine.FileWaiting {
		t.Errorf("view of a planned effort = %+v, want its files waiting", view)
	}
	log := string(f.ok("GET", f.base+"/log", nil, http.StatusOK))
	for _, want := range []string{"planning started", "queue approved", `"who":"planner"`, `"who":"plan_reviewer"`} {
		if !strings.Contains(log, want) {
			t.Errorf("the build log does not say %q: %s", want, log)
		}
	}
	f.ok("GET", "/api/projects/p1/efforts/9999/build", nil, http.StatusNotFound)
}
