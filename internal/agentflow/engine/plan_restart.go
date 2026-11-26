package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// planStart pins both the input revision and the bounded pointers presented
// to a first-round planner. It carries no earlier plan, verdict or review text.
type planStart struct {
	After       int64    `json:"after_stage"`
	FRDRevision int      `json:"frd_revision,omitempty"`
	Pointers    []string `json:"review_pointers,omitempty"`
}

var requirementToken = regexp.MustCompile(`[A-Za-z0-9_-]+`)

func reviewPointers(old, current model.Doc, plan int, reviews []PlanReview) []string {
	type document struct {
		ID           string
		Requirements []map[string]any
	}
	decode := func(raw []byte, dest *document) error {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		return d.Decode(dest)
	}
	var prior, next document
	if decode(old.JSON, &prior) != nil || decode(current.JSON, &next) != nil || prior.ID == "" || prior.ID != next.ID {
		return nil
	}
	index := func(d document) map[string]map[string]any {
		m := map[string]map[string]any{}
		for _, r := range d.Requirements {
			id, _ := r["id"].(string)
			if _, exists := m[id]; exists {
				m[id] = nil
			} else {
				m[id] = r
			}
		}
		return m
	}
	before, after := index(prior), index(next)
	seen := map[string]bool{}
	var pointers []string
	for _, r := range reviews {
		if r.PlanRevision != plan || (r.Verdict != "revise" && r.Verdict != "reject") {
			continue
		}
		for _, issue := range r.Issues {
			for _, id := range requirementToken.FindAllString(issue.Description, -1) {
				req := after[id]
				if seen[id] || len(id) > 40 || req == nil || !reflect.DeepEqual(before[id], req) {
					continue
				}
				desc, _ := req["description"].(string)
				if desc == "" {
					continue
				}
				runes := []rune(strings.Join(strings.Fields(desc), " "))
				if len(runes) > 120 {
					desc = string(runes[:120]) + "…"
				} else {
					desc = string(runes)
				}
				pointers = append(pointers, fmt.Sprintf("%s %s: %s", r.Role, id, desc))
				seen[id] = true
				if len(pointers) == 4 {
					return pointers
				}
			}
		}
	}
	return pointers
}

func (e *Engine) newPlanStart(ctx context.Context, effort int64, after int64, frd model.Doc) (planStart, error) {
	start := planStart{After: after, FRDRevision: frd.Revision}
	if after == 0 || frd.Revision < 2 {
		return start, nil
	}
	prev, err := e.loadPlanSession(ctx, effort)
	if err != nil {
		return start, err
	}
	pl, ok := prev.latestPlan(0)
	if !ok {
		return start, nil
	}
	oldRev := pl.FRDRevision
	if oldRev == 0 {
		// Legacy plans have no recorded input revision. Only infer it if a
		// single FRD was current for the entire producing stage.
		for _, st := range prev.stages {
			if st.ID != pl.Stage || st.Started <= 0 || st.Finished < st.Started {
				continue
			}
			docs, err := e.allDocs(ctx, effort, model.DocFRD)
			if err != nil {
				return start, err
			}
			for _, d := range docs {
				if d.Created < st.Started {
					oldRev = d.Revision
				} else if d.Created <= st.Finished {
					return start, nil
				}
			}
		}
	}
	if oldRev <= 0 || oldRev >= frd.Revision {
		return start, nil
	}
	old, err := e.deps.Store.GetDoc(ctx, effort, model.DocFRD, oldRev)
	if err != nil {
		return start, err
	}
	start.Pointers = reviewPointers(old, frd, pl.Revision, prev.reviews)
	return start, nil
}
