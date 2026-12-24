package engine

import (
	"context"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// fileOwner is an unpassed task other than t that lists one of the needed files.
type fileOwner struct {
	task      model.Task
	file      string
	dependent bool // task depends on t, directly or through others
}

// unpassedFileOwners lists the tasks other than t that have not passed and list
// one of files, each with the file it lists (FR4, AC4).
func (e *Engine) unpassedFileOwners(ctx context.Context, ef model.Effort, t model.Task, files []schema.NeededFile) ([]fileOwner, error) {
	paths := map[string]bool{}
	for _, f := range files {
		if p := strings.TrimPrefix(strings.TrimSpace(f.Path), "./"); p != "" {
			paths[p] = true
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	tasks, err := e.deps.Store.ListTasks(ctx, ef.ID)
	if err != nil {
		return nil, err
	}
	status, err := e.TaskStatuses(ctx, ef.Project, ef.ID)
	if err != nil {
		return nil, err
	}
	deps := map[string][]string{}
	for _, o := range tasks {
		deps[o.Key] = o.DependsOn
	}
	var out []fileOwner
	for _, o := range tasks {
		if o.ID == t.ID || status[o.Key] == model.StatusPassed {
			continue
		}
		for _, f := range o.FilesTouched {
			if p := strings.TrimPrefix(strings.TrimSpace(f), "./"); paths[p] {
				out = append(out, fileOwner{task: o, file: p, dependent: reaches(deps, o.Key, t.Key)})
				break
			}
		}
	}
	return out, nil
}
