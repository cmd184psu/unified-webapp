package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// Question states.
const (
	QuestionOpen      = "open"      // waits for the owner
	QuestionRewording = "rewording" // the planner is putting the owner's words into the requirements
	QuestionAgreed    = "agreed"    // the change is in the requirements
	QuestionLeft      = "left"      // the owner wants the lines as they are
)

// AddQuestions saves what a stage needs settled about an effort's requirements. A stage's questions are
// saved once, however often this is called.
func (s *Store) AddQuestions(ctx context.Context, effort, stage int64, revision int, source string, qs []model.FRDQuestion) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM frd_questions WHERE effort = ? AND stage = ?`, effort, stage).Scan(&n); err != nil || n > 0 {
			return err
		}
		for _, q := range qs {
			if q.Lines == nil {
				q.Lines = []model.QuotedLine{} // a page reads a list, never null
			}
			if q.Changes == nil {
				q.Changes = []model.LineChange{}
			}
			lines, err := json.Marshal(q.Lines)
			if err != nil {
				return err
			}
			changes, err := json.Marshal(q.Changes)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO frd_questions (effort, stage, frd_revision, source, kind, problem, lines_json, changes_json, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				effort, stage, revision, source, q.Kind, q.Problem, string(lines), string(changes), time.Now().UnixMilli()); err != nil {
				return err
			}
		}
		_, err := AppendEvent(tx, source, "frd.questions", "effort", fmt.Sprint(effort), map[string]any{"stage": stage, "questions": len(qs)})
		return err
	})
}

const questionColumns = `id, effort, stage, frd_revision, reword_after, source, kind, problem, lines_json, changes_json, state, answer, answered_by, created, answered`

func scanQuestion(row interface{ Scan(...any) error }) (model.FRDQuestion, error) {
	var q model.FRDQuestion
	var lines, changes string
	if err := row.Scan(&q.ID, &q.Effort, &q.Stage, &q.FRDRevision, &q.RewordAfter, &q.Source, &q.Kind, &q.Problem, &lines, &changes, &q.State, &q.Answer, &q.AnsweredBy, &q.Created, &q.Answered); err != nil {
		return q, err
	}
	if err := json.Unmarshal([]byte(lines), &q.Lines); err != nil {
		return q, err
	}
	return q, json.Unmarshal([]byte(changes), &q.Changes)
}

// ListQuestions are an effort's questions, oldest first.
func (s *Store) ListQuestions(ctx context.Context, effort int64) ([]model.FRDQuestion, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+questionColumns+` FROM frd_questions WHERE effort = ? ORDER BY id`, effort)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FRDQuestion{}
	for rows.Next() {
		q, err := scanQuestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// GetQuestion is one question.
func (s *Store) GetQuestion(ctx context.Context, id int64) (model.FRDQuestion, error) {
	q, err := scanQuestion(s.db.QueryRowContext(ctx, `SELECT `+questionColumns+` FROM frd_questions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return q, fmt.Errorf("question %d: %w", id, ErrNotFound)
	}
	return q, err
}

// AnswerQuestion moves an open question to a new state with the owner's words. rewordAfter is the newest
// stage at that moment, so that new wording is looked for only after it. A question that is not open is
// ErrConflict.
func (s *Store) AnswerQuestion(ctx context.Context, actor string, id int64, state, answer string, rewordAfter int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE frd_questions SET state = ?, answer = ?, answered_by = ?, answered = ?, reword_after = ? WHERE id = ? AND state = ?`,
			state, answer, actor, time.Now().UnixMilli(), rewordAfter, id, QuestionOpen)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("question %d is not open: %w", id, ErrConflict)
		}
		_, err = AppendEvent(tx, actor, "frd.answered", "question", fmt.Sprint(id), map[string]any{"state": state, "answer": answer})
		return err
	})
}

// ReproposeQuestion opens a question again with new wording, made against a revision of the
// requirements, for the owner to agree to.
func (s *Store) ReproposeQuestion(ctx context.Context, id int64, revision int, changes []model.LineChange) error {
	b, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE frd_questions SET state = ?, changes_json = ?, frd_revision = ? WHERE id = ? AND state = ?`,
		QuestionOpen, string(b), revision, id, QuestionRewording)
	return err
}

// SetQuestionLines gives a question that is not settled yet its lines as the requirements read now.
func (s *Store) SetQuestionLines(ctx context.Context, id int64, lines []model.QuotedLine) error {
	b, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE frd_questions SET lines_json = ? WHERE id = ? AND state IN (?, ?)`,
		string(b), id, QuestionOpen, QuestionRewording)
	return err
}
