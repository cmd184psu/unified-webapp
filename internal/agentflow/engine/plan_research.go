package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/prompts"
	"cmd184psu/unified-webapp/internal/agentflow/schema"
)

// researchProblems finds research tasks that cannot work, and folders a task may not read (N7, T29).
func researchProblems(setup model.ResearchSetup, plan schema.PlanOut) []string {
	var out []string
	questions := map[string]bool{}
	for _, t := range plan.Tasks {
		out = append(out, readProblems(setup, t)...)
		switch t.Kind {
		case "":
			if len(t.Read) > 0 && onlyNotes(t.FilesTouched) {
				out = append(out, fmt.Sprintf("Task %s only writes a note about what it reads outside the project. Set its `kind` to \"research\", or nobody checks what the note says.", t.ID))
			}
		case model.KindResearch:
			questions[t.ID] = true
			out = append(out, questionProblems(t)...)
		default:
			out = append(out, fmt.Sprintf("Task %s has the kind %q. The only kind is \"research\"; every other task leaves `kind` out.", t.ID, t.Kind))
		}
	}
	for _, t := range plan.Tests {
		if questions[t.Task] && t.CannotTest == "" {
			out = append(out, fmt.Sprintf("The research task %s answers requirement %s with a note, so no test can show it: say so in `cannot_test`.", t.Task, t.Requirement))
		}
	}
	return out
}

// questionProblems checks the shape of one research task.
func questionProblems(t schema.PlanTask) []string {
	var out []string
	if len(t.FilesTouched) != 1 || !strings.HasSuffix(t.FilesTouched[0], ".md") {
		out = append(out, fmt.Sprintf("The research task %s must write one note, a single file that ends in `.md`, and nothing else.", t.ID))
	}
	if t.Cluster != "" {
		out = append(out, fmt.Sprintf("The research task %s cannot belong to a group: leave out `cluster`.", t.ID))
	}
	if t.Rename != nil {
		out = append(out, fmt.Sprintf("The research task %s cannot be a rename.", t.ID))
	}
	return out
}

// onlyNotes says that every file of a task is a document.
func onlyNotes(files []string) bool {
	for _, file := range files {
		if !strings.HasSuffix(file, ".md") {
			return false
		}
	}
	return len(files) > 0
}

// readProblems checks the folders outside the project that a task wants to read, or names without asking for them.
func readProblems(setup model.ResearchSetup, t schema.PlanTask) []string {
	var out []string
	for _, folder := range setup.Read {
		if len(t.Read) == 0 && strings.Contains(t.Prompt, folder) {
			out = append(out, fmt.Sprintf("The prompt of task %s names %s, but the task cannot open it: list what it needs there in `read`.", t.ID, folder))
		}
	}
	for _, folder := range t.Read {
		switch {
		case !filepath.IsAbs(folder) || filepath.Clean(folder) != folder:
			out = append(out, fmt.Sprintf("Task %s reads %q: give the full path.", t.ID, folder))
		case insideAny(setup.Barred, folder):
			out = append(out, fmt.Sprintf("Task %s reads %s, which no task of this project may read.", t.ID, folder))
		case !insideAny(setup.Read, folder):
			out = append(out, fmt.Sprintf("Task %s reads %s. It may read only: %s.", t.ID, folder, orNone(setup.Read)))
		case missingFrom(setup.Read, folder):
			out = append(out, fmt.Sprintf("Task %s reads %s, which is not there. `read` takes files and folders that exist: name the folder that holds it.", t.ID, folder))
		}
	}
	return out
}

// missingFrom says whether a path is absent although an allowed folder that would hold it is on this computer.
func missingFrom(folders []string, path string) bool {
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, folder := range folders {
		if info, err := os.Stat(folder); err == nil && info.IsDir() && insideAny([]string{folder}, path) {
			return true
		}
	}
	return false
}

// insideAny says whether a path is one of the folders or lies in one of them.
func insideAny(folders []string, path string) bool {
	for _, folder := range folders {
		if path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/") {
			return true
		}
	}
	return false
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "nothing outside the project"
	}
	return strings.Join(list, ", ")
}

// researchSection tells the planner what research may use, or the plan reviewer what to look for in it. It is
// empty for a project that lets its tasks research nothing.
func (e *Engine) researchSection(ctx context.Context, project, role string) (string, error) {
	p, err := e.deps.Store.GetProject(ctx, project)
	if err != nil || len(p.Research.Tools) == 0 && len(p.Research.Read) == 0 {
		return "", err
	}
	if role != rolePlanner {
		return fillPrompt(prompts.ResearchReview, nil)
	}
	return fillPrompt(prompts.ResearchPlan, map[string]string{
		"{{TOOLS}}": toolLines(p.Research.Tools), "{{FOLDERS}}": listLines(p.Research.Read),
	})
}

// notesSection tells the final check which questions the effort's notes answer. It is empty without research.
func (e *Engine) notesSection(ctx context.Context, effort int64) (string, error) {
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return "", err
	}
	notes := notesOf(tasks)
	if len(notes) == 0 {
		return "", nil
	}
	text, err := fillPrompt(prompts.ResearchCheck, map[string]string{"{{NOTES}}": listLines(notes)})
	return text + "\n", err
}

// notesOf lists the notes that the questions among some tasks end in, each once.
func notesOf(tasks []model.Task) []string {
	var notes []string
	asked := map[string]bool{}
	for _, t := range tasks {
		if t.IsResearch() && !asked[t.FilesTouched[0]] {
			asked[t.FilesTouched[0]] = true
			notes = append(notes, t.FilesTouched[0]+": "+t.Title)
		}
	}
	return notes
}

// tasksBefore returns the tasks that one task waits for, directly or through others, in the queue's order.
func tasksBefore(tasks []model.Task, key string) []model.Task {
	waits := map[string][]string{}
	for _, t := range tasks {
		waits[t.Key] = t.DependsOn
	}
	before := map[string]bool{}
	next := waits[key]
	for len(next) > 0 {
		k := next[0]
		next = next[1:]
		if !before[k] {
			before[k] = true
			next = append(next, waits[k]...)
		}
	}
	var out []model.Task
	for _, t := range tasks {
		if before[t.Key] {
			out = append(out, t)
		}
	}
	return out
}

// answersSection names the notes a task builds on and says that they come before the plan's words, which are
// older (N39). It is empty for a task that waits for no question.
func (e *Engine) answersSection(ctx context.Context, task model.Task) (string, error) {
	effort, err := e.deps.Store.QueueEffort(ctx, task.Queue)
	if err != nil {
		return "", err
	}
	tasks, err := e.deps.Store.ListTasks(ctx, effort)
	if err != nil {
		return "", err
	}
	notes := notesOf(tasksBefore(tasks, task.Key))
	if len(notes) == 0 {
		return "", nil
	}
	return fillPrompt(prompts.BuildsOnNote, map[string]string{"{{NOTES}}": listLines(notes)})
}

// askAgain makes a task whose only file is a note a question again, with the places the first one could read.
func askAgain(defs []model.TaskDef, tasks []model.Task) {
	for i := range defs {
		if len(defs[i].FilesTouched) != 1 {
			continue
		}
		for _, t := range tasks {
			if t.IsResearch() && t.FilesTouched[0] == defs[i].FilesTouched[0] {
				defs[i].Kind, defs[i].Read = t.Kind, t.Read
			}
		}
	}
}

// buildOnAnswers makes tasks that come after the plan wait for its questions, so that they are told about the notes
// (N39). A task that corrects a note does not wait for it.
func buildOnAnswers(defs []model.TaskDef, tasks []model.Task) {
	for i := range defs {
		for _, t := range tasks {
			if t.IsResearch() && !slices.Contains(defs[i].FilesTouched, t.FilesTouched[0]) {
				defs[i].DependsOn = append(defs[i].DependsOn, t.Key)
			}
		}
	}
}

// barredSection tells a job which folders it may not read (T29). A Freebuff seat runs outside AF's confinement,
// so for it this rule is all there is.
func (e *Engine) barredSection(ctx context.Context, project string) (string, error) {
	p, err := e.deps.Store.GetProject(ctx, project)
	if err != nil || len(p.Research.Barred) == 0 {
		return "", err
	}
	return "\n\n## Closed folders\n\nYou must never read these folders or anything in them, whatever else you are told:\n\n" + listLines(p.Research.Barred) + "\n", nil
}

// toolLines lists the research tools of a project with how each is run.
func toolLines(tools []model.ResearchTool) string {
	lines := make([]string, len(tools))
	for i, tool := range tools {
		lines[i] = tool.Name + ": " + strings.Join(strings.Fields(tool.Use), " ")
	}
	return listLines(lines)
}

func listLines(items []string) string {
	if len(items) == 0 {
		return "- none"
	}
	return "- " + strings.Join(items, "\n- ")
}
