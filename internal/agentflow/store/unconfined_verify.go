package store

import (
	"context"
	"database/sql"
	"fmt"
)

// RecordInterruptedHostVerifications closes unmatched host-command audits for
// stages that finished or disappeared before the current process started.
// Call it before starting any new jobs.
func (s *Store) RecordInterruptedHostVerifications(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO events (ts, actor, action, subject_type, subject_id, detail_json)
		SELECT ?, 'system', 'unconfined_verification.finished', started.subject_type,
			started.subject_id, json_set(started.detail_json, '$.result', 'interrupted')
		FROM events AS started
		LEFT JOIN stages ON stages.id = CAST(started.subject_id AS INTEGER)
		WHERE started.subject_type = 'unconfined_verification'
			AND started.action = 'unconfined_verification.started'
			AND (stages.state = 'done' OR stages.id IS NULL)
			AND NOT EXISTS (
				SELECT 1 FROM events AS newer
				WHERE newer.subject_type = started.subject_type
					AND newer.subject_id = started.subject_id AND newer.id > started.id
			)`, nowMS())
	return err
}

const unconfinedVerificationPrefix = "unconfined_verification:"

// UnconfinedVerificationModel identifies the exact registry pairs approved
// for host verification. Being on the list alone grants no permission.
func UnconfinedVerificationModel(backend, model string) bool {
	switch backend {
	case "claude":
		return model == "claude-sonnet-5-5"
	case "codex":
		return model == "gpt-6.1-terra"
	case "muse":
		return model == "muse-spark-1.3-contributor"
	case "opencode-go":
		return model == "opencode-go/muse-spark-1.3-contributor"
	case "grok":
		return model == "grok-4.7"
	default:
		return false
	}
}

// SetUnconfinedVerification records a backend grant and its approving actor
// in the same transaction. Callers must authenticate that actor as the owner.
func (s *Store) SetUnconfinedVerification(ctx context.Context, actor, name string, enabled bool) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		backends, err := loadBackends(ctx, tx, name)
		if err != nil {
			return err
		}
		if len(backends) != 1 || backends[0].Name != name {
			return fmt.Errorf("backend %q: %w", name, ErrNotFound)
		}
		b := backends[0]
		if enabled {
			eligible := false
			for _, m := range b.Models {
				eligible = eligible || UnconfinedVerificationModel(name, m.Model)
			}
			if b.Retired || !eligible {
				return Invalid("enabled", "requires an active backend with an allowlisted model")
			}
		}
		if b.UnconfinedVerification == enabled {
			return nil
		}
		setting := unconfinedVerificationPrefix + name
		if enabled {
			_, err = tx.ExecContext(ctx, `INSERT INTO settings (key, value) VALUES (?, 'on')`, setting)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, setting)
		}
		if err != nil {
			return err
		}
		_, err = AppendEvent(tx, actor, "backend.unconfined_verification", "backend", name, map[string]bool{"enabled": enabled})
		return err
	})
}

func revokeUnconfinedVerification(ctx context.Context, tx *sql.Tx, actor, name, reason string) error {
	res, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, unconfinedVerificationPrefix+name)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	_, err = AppendEvent(tx, actor, "backend.unconfined_verification", "backend", name, map[string]any{
		"enabled": false,
		"reason":  reason,
	})
	return err
}
