package engine

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
	"cmd184psu/unified-webapp/internal/agentflow/research"
	"cmd184psu/unified-webapp/internal/agentflow/store"
)

// The work reviewer of a note may doubt some of its claims although the note does its job. Then the writer gets the
// note back with those claims and the reasons, and corrects the place, the text or the mark. What is still doubted
// after that is marked down by AF (markClaims).

// doubtedHeading is the heading over the doubted claims in the writer's prompt.
const doubtedHeading = "### Claims the reviewer doubts"

// doubtedClaims lists the claims the reviewers believe less than the note does, each with the reason.
func (e *Engine) doubtedClaims(stages []model.Stage) ([]string, error) {
	b, err := os.ReadFile(filepath.Join(e.checkedNote(stages), reviewedNote))
	if err != nil {
		return nil, err
	}
	note, judgments := string(b), claimJudgments(stages)
	claims, _ := research.ReadNote(note)
	var out []string
	for _, claim := range claims {
		for _, j := range judgments[claim.Line] {
			mark := strings.ToLower(strings.TrimSpace(j.Mark))
			if _, lower := research.Lower(note, claim.Line, mark, j.Why); lower {
				out = append(out, fmt.Sprintf("- [%s] %s\n  %s: %s", claim.Mark, claim.Text, mark, strings.Join(strings.Fields(j.Why), " ")))
			}
		}
	}
	return out, nil
}

// noteNeedsCorrection says that the reviewed note goes back to its writer first.
func (e *Engine) noteNeedsCorrection(ctx context.Context, c *chain) (bool, error) {
	doubted, err := e.doubtedClaims(c.stages)
	if err != nil || len(doubted) == 0 {
		return false, err
	}
	set, err := e.deps.Store.EffectiveSettings(ctx, c.proj.Slug)
	if err != nil {
		return false, err
	}
	done, err := e.correctionsDone(ctx, c)
	return done < set.Tuned(store.TuneNoteCorrections), err
}

// correctionsDone counts the earlier tries of the task whose note passed the review and still went back.
func (e *Engine) correctionsDone(ctx context.Context, c *chain) (int, error) {
	attempts, err := e.deps.Store.ListAttempts(ctx, c.task.ID)
	if err != nil {
		return 0, err
	}
	done := 0
	for _, att := range attempts {
		if att.ID == c.att.ID || att.Outcome != model.OutcomeFailed {
			continue
		}
		stages, err := e.deps.Store.ListAttemptStages(ctx, att.ID)
		if err != nil {
			return 0, err
		}
		if passedReview(stages) {
			done++
		}
	}
	return done, nil
}

func passedReview(stages []model.Stage) bool {
	for _, st := range stages {
		if st.Role == "reviewer" && st.Outcome == OutcomePass && !isMergeReview(st) {
			return true
		}
	}
	return false
}

// writeDoubts tells the writer of a note which claims to correct.
func (e *Engine) writeDoubts(b *strings.Builder, stages []model.Stage) {
	if e.checkedNote(stages) == "" || !isFile(filepath.Join(e.checkedNote(stages), reviewedNote)) {
		return // no note
	}
	doubted, err := e.doubtedClaims(stages)
	if err != nil {
		log.Printf("agentflow: read the doubted claims of a note: %v", err)
		return
	}
	if len(doubted) == 0 {
		return
	}
	b.WriteString("\n" + doubtedHeading + "\n\nThe note does its job, but at the places these claims cite, the reviewer did not find all they say. " +
		"Under each claim stands how sure the reviewer is, and why. Look at each again: cite the place that shows it, say only what the places show, " +
		"or lower its mark. Leave the other claims as they are, and write no remarks about the review into the note.\n\n" +
		strings.Join(doubted, "\n") + "\n")
}
