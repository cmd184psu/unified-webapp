package engine

import (
	"context"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/peerresult"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// resultScope is what a build that comes home may have changed, and the tools its tests need.
type resultScope struct {
	files      map[string]bool
	toolchains []string
	dotnet     bool
}

func (s *resultScope) allow(files []string) {
	for _, f := range files {
		s.files[f] = true
	}
}

// resultScope gathers the files of all tasks of the build: of those the other node was given, of those that were
// finished here before it left, and of those the other node had to add. A second value says why the result cannot
// be taken.
func (e *Engine) resultScope(ctx context.Context, proj store.Project, r store.PeerResult) (resultScope, string, error) {
	scope := resultScope{files: map[string]bool{}, toolchains: proj.Toolchains}
	given, err := e.deps.Store.PeerResultAssignedTasks(ctx, r.Delegation)
	if err != nil || len(given) == 0 {
		return scope, store.PeerResultEvidence, nil
	}
	for _, id := range given {
		t, err := e.deps.Store.GetTask(ctx, id)
		if err != nil {
			return scope, "", err
		}
		if _, required := e.unconfinedProfile(proj.Slug, r.Effort, t.Key); required {
			return scope, store.PeerResultPolicy, nil
		}
		scope.toolchains = model.MergeToolchains(scope.toolchains, model.TaskToolchains(t.TaskDef))
		scope.dotnet = scope.dotnet || model.HasToolchain(t.TaskDef, model.ToolchainDotnet)
	}
	tasks, err := e.deps.Store.ListTasks(ctx, r.Effort)
	if err != nil {
		return scope, "", err
	}
	for _, t := range tasks {
		scope.allow(t.FilesTouched)
	}
	m, err := peerresult.Received(e.deps.DataDir, r.Delegation, r.EvidenceHash)
	if err != nil {
		return scope, store.PeerResultEvidence, nil
	}
	for _, proof := range m.Tasks {
		scope.allow(proof.Files)
	}
	return scope, "", nil
}
