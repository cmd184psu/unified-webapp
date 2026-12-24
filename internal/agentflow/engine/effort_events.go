package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// allDocs returns every revision of an effort's document kind, oldest first.
func (e *Engine) allDocs(ctx context.Context, effort int64, kind string) ([]model.Doc, error) {
	last, err := e.deps.Store.GetDoc(ctx, effort, kind, 0)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	docs := make([]model.Doc, 0, last.Revision)
	for rev := 1; rev < last.Revision; rev++ {
		d, err := e.deps.Store.GetDoc(ctx, effort, kind, rev)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return append(docs, last), nil
}

// effortEvents returns the effort's audit events of one action, oldest first.
func (e *Engine) effortEvents(ctx context.Context, effort int64, action string) ([]store.Event, error) {
	evs, err := e.deps.Store.ListEvents(ctx, "effort", strconv.FormatInt(effort, 10), 100000)
	if err != nil {
		return nil, err
	}
	return eventsOf(evs, action), nil
}

// eventsOf picks the events of one kind.
func eventsOf(evs []store.Event, action string) []store.Event {
	var out []store.Event
	for _, ev := range evs {
		if ev.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

// noteEffort writes an audit event about an effort.
func (e *Engine) noteEffort(ctx context.Context, actor, action string, effort int64, detail any) error {
	return e.deps.Store.WithTx(ctx, func(tx *sql.Tx) error {
		_, err := store.AppendEvent(tx, actor, action, "effort", strconv.FormatInt(effort, 10), detail)
		return err
	})
}

// eventFloor is the after_stage of the newest event of action: stages up to it
// belong to an earlier session.
func (e *Engine) eventFloor(ctx context.Context, effort int64, action string) (int64, error) {
	evs, err := e.effortEvents(ctx, effort, action)
	if err != nil || len(evs) == 0 {
		return 0, err
	}
	var d struct {
		After int64 `json:"after_stage"`
	}
	if err := json.Unmarshal([]byte(evs[len(evs)-1].DetailJSON), &d); err != nil {
		return 0, err
	}
	return d.After, nil
}

// maxStageID is the newest stage id of the effort, or 0.
func (e *Engine) maxStageID(ctx context.Context, effort int64) (int64, error) {
	stages, err := e.deps.Store.ListEffortStages(ctx, effort)
	if err != nil || len(stages) == 0 {
		return 0, err
	}
	return stages[len(stages)-1].ID, nil
}

// warnOnce records an effort warning unless the same one is already there.
func (e *Engine) warnOnce(ctx context.Context, effort int64, msg string) error {
	evs, err := e.effortEvents(ctx, effort, eventPlanWarn)
	if err != nil {
		return err
	}
	for _, ev := range evs {
		var d struct {
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(ev.DetailJSON), &d) == nil && d.Message == msg {
			return nil
		}
	}
	return e.noteEffort(ctx, SystemActor, eventPlanWarn, effort, map[string]string{"message": msg})
}

func (e *Engine) setPlanWaiting(effort int64, reason string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if reason == "" {
		delete(e.planWaiting, effort)
		return
	}
	e.planWaiting[effort] = reason
}
