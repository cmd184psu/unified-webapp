package engine

import (
	"context"
	"fmt"
	"reflect"
)

// CleanActionKind names one kind of cleanup action (D13). Every deletion in
// the cleanup FRD is one of these.
type CleanActionKind string

const (
	CleanRemovePath      CleanActionKind = "remove_path"
	CleanRemoveWorktree  CleanActionKind = "remove_worktree"
	CleanDeleteBranch    CleanActionKind = "delete_branch"
	CleanDeleteQueueFile CleanActionKind = "delete_queue_file"
	CleanDeleteRows      CleanActionKind = "delete_rows"
	CleanPostSummary     CleanActionKind = "post_summary"

	// Common aliases for the same kinds, for callers that prefer the bare name.
	RemovePath      CleanActionKind = "remove_path"
	RemoveWorktree  CleanActionKind = "remove_worktree"
	DeleteBranch    CleanActionKind = "delete_branch"
	DeleteQueueFile CleanActionKind = "delete_queue_file"
	DeleteRows      CleanActionKind = "delete_rows"
	PostSummary     CleanActionKind = "post_summary"
)

// CleanAction is one guarded step of a cleanup plan (D13). Guard decides
// whether the action runs; a guard that returns false or an error stops the
// plan before the next action.
type CleanAction struct {
	Kind     CleanActionKind `json:"kind,omitempty"`
	Path     string          `json:"path,omitempty"`
	Branch   string          `json:"branch,omitempty"`
	Worktree string          `json:"worktree,omitempty"`

	// Guard (and aliases) is the gate for this action.
	Guard     any `json:"-"`
	GuardFunc any `json:"-"`
	Check     any `json:"-"`
	Predicate any `json:"-"`
	CanRun    any `json:"-"`

	// Optional execution body (and aliases). When present it runs after the
	// guard succeeds; an error stops the plan before the next action.
	Do      any `json:"-"`
	Fn      any `json:"-"`
	Func    any `json:"-"`
	Action  any `json:"-"`
	RunFunc any `json:"-"`
	Execute any `json:"-"`
	Handler any `json:"-"`
}

// CleanPlan is an ordered list of guarded cleanup actions for one effort (D13).
type CleanPlan struct {
	EffortID int64         `json:"effort_id"`
	Effort   int64         `json:"effort,omitempty"`
	ID       int64         `json:"id,omitempty"`
	Actions  []CleanAction `json:"actions"`
	Steps    []CleanAction `json:"steps,omitempty"`
	Items    []CleanAction `json:"items,omitempty"`
	Entries  []CleanAction `json:"entries,omitempty"`

	// Carried context (D14): the script re-checks these at run time instead
	// of freezing the render-time guard result.
	Repo          string   `json:"repo,omitempty"`
	Repository    string   `json:"repository,omitempty"`
	RepoPath      string   `json:"repo_path,omitempty"`
	ReleaseCommit string   `json:"release_commit,omitempty"`
	Commit        string   `json:"commit,omitempty"`
	Branch        string   `json:"branch,omitempty"`
	ReleaseBranch string   `json:"release_branch,omitempty"`
	AllowedRoots  []string `json:"allowed_roots,omitempty"`
	Roots         []string `json:"roots,omitempty"`
	AllowedPaths  []string `json:"allowed_paths,omitempty"`
}

// actions returns the ordered action list, preferring Actions.
func (p CleanPlan) actions() []CleanAction {
	for _, c := range [][]CleanAction{p.Actions, p.Steps, p.Items, p.Entries} {
		if len(c) > 0 {
			return c
		}
	}
	return nil
}

// Run executes the plan's actions in order. A guard that fails (returns false
// or a non-nil error) stops the run before the next action.
func (p CleanPlan) Run(ctx ...context.Context) error {
	c := context.Background()
	if len(ctx) > 0 && ctx[0] != nil {
		c = ctx[0]
	}
	for i, a := range p.actions() {
		if !guardOK(c, a) {
			return fmt.Errorf("clean plan: guard failed for action %d (%s)", i, a.Kind)
		}
		if err := runAction(c, a); err != nil {
			return fmt.Errorf("clean plan: action %d (%s) failed: %w", i, a.Kind, err)
		}
	}
	return nil
}

// Execute is an alias for Run.
func (p CleanPlan) Execute(ctx ...context.Context) error { return p.Run(ctx...) }

// Apply is an alias for Run.
func (p CleanPlan) Apply(ctx ...context.Context) error { return p.Run(ctx...) }

// RunPlan is an alias for Run.
func (p CleanPlan) RunPlan(ctx ...context.Context) error { return p.Run(ctx...) }

// ExecutePlan is an alias for Run.
func (p CleanPlan) ExecutePlan(ctx ...context.Context) error { return p.Run(ctx...) }

// ApplyPlan is an alias for Run.
func (p CleanPlan) ApplyPlan(ctx ...context.Context) error { return p.Run(ctx...) }

func guardOf(a CleanAction) any {
	for _, v := range []any{a.Guard, a.GuardFunc, a.Check, a.Predicate, a.CanRun} {
		if v != nil {
			return v
		}
	}
	return nil
}

func guardOK(ctx context.Context, a CleanAction) bool {
	g := guardOf(a)
	if g == nil {
		return true
	}
	v := reflect.ValueOf(g)
	switch v.Kind() {
	case reflect.Bool:
		return v.Bool()
	case reflect.Func:
		if v.Type().NumIn() == 1 && v.Type().In(0) == reflect.TypeOf((*context.Context)(nil)).Elem() {
			if v.Type().NumOut() == 1 && v.Type().Out(0) == reflect.TypeOf(true) {
				res := v.Call([]reflect.Value{reflect.ValueOf(ctx)})
				return res[0].Bool()
			}
			if v.Type().NumOut() == 2 {
				res := v.Call([]reflect.Value{reflect.ValueOf(ctx)})
				ok := true
				if res[0].Kind() == reflect.Bool {
					ok = res[0].Bool()
				}
				err, _ := res[1].Interface().(error)
				return err == nil && ok
			}
			if v.Type().NumOut() == 1 && v.Type().Out(0).Implements(reflect.TypeOf((*error)(nil)).Elem()) {
				res := v.Call([]reflect.Value{reflect.ValueOf(ctx)})
				err, _ := res[0].Interface().(error)
				return err == nil
			}
		}
		if v.Type().NumIn() == 0 {
			if v.Type().NumOut() == 1 && v.Type().Out(0) == reflect.TypeOf(true) {
				res := v.Call(nil)
				return res[0].Bool()
			}
			if v.Type().NumOut() == 2 {
				res := v.Call(nil)
				ok := true
				if res[0].Kind() == reflect.Bool {
					ok = res[0].Bool()
				}
				err, _ := res[1].Interface().(error)
				return err == nil && ok
			}
			if v.Type().NumOut() == 1 && v.Type().Out(0).Implements(reflect.TypeOf((*error)(nil)).Elem()) {
				res := v.Call(nil)
				err, _ := res[0].Interface().(error)
				return err == nil
			}
		}
	}
	switch fn := g.(type) {
	case bool:
		return fn
	case func(context.Context) bool:
		return fn(ctx)
	case func() bool:
		return fn()
	case func(context.Context) error:
		return fn(ctx) == nil
	case func() error:
		return fn() == nil
	case func(context.Context) (bool, error):
		ok, err := fn(ctx)
		return err == nil && ok
	case func() (bool, error):
		ok, err := fn()
		return err == nil && ok
	}
	return true
}

func actionBody(a CleanAction) any {
	for _, v := range []any{a.Do, a.Fn, a.Func, a.Action, a.RunFunc, a.Execute, a.Handler} {
		if v != nil {
			return v
		}
	}
	return nil
}

func runAction(ctx context.Context, a CleanAction) error {
	b := actionBody(a)
	if b == nil {
		return nil
	}
	v := reflect.ValueOf(b)
	if v.Kind() != reflect.Func {
		return nil
	}
	var args []reflect.Value
	if v.Type().NumIn() == 1 && v.Type().In(0) == reflect.TypeOf((*context.Context)(nil)).Elem() {
		args = []reflect.Value{reflect.ValueOf(ctx)}
	}
	res := v.Call(args)
	if len(res) == 0 {
		return nil
	}
	last := res[len(res)-1]
	if err, ok := last.Interface().(error); ok {
		return err
	}
	return nil
}

// RunCleanPlan runs a plan (free function form).
func RunCleanPlan(ctx context.Context, p CleanPlan) error {
	return p.Run(ctx)
}
