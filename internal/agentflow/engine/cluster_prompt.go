package engine

import (
	"context"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// clusterSection tells a worker what its part of a group is. A task on its own hears nothing about groups.
func clusterSection(t model.Task) (string, error) {
	if t.IsResearch() {
		return "", nil
	}
	switch t.Part {
	case model.PartWrite:
		return prompts.Load(prompts.FileWriter)
	case model.PartMend:
		return prompts.Load(prompts.FileMend)
	}
	if !t.JoinsCluster() {
		return "", nil
	}
	name := prompts.GroupFile
	switch t.Part {
	case model.PartSetup:
		name = prompts.GroupSetup
	case model.PartRepair:
		name = prompts.GroupRepair
	}
	return fillPrompt(name, map[string]string{"{{GROUP}}": t.Cluster})
}

// groupSection tells the planner how to group files, or the plan reviewer what to look for in a group. It is
// empty when groups are switched off.
func (e *Engine) groupSection(ctx context.Context, project, role string) (string, error) {
	set, err := e.deps.Store.EffectiveSettings(ctx, project)
	if err != nil {
		return "", err
	}
	most := set.Tuned(store.TuneGroupFiles)
	if most == 0 {
		return "", nil
	}
	name := prompts.GroupReview
	if role == rolePlanner {
		name = prompts.GroupPlan
	}
	return fillPrompt(name, map[string]string{"{{MOST}}": strconv.Itoa(most)})
}
