package store

import (
	"context"
	"database/sql"
	"errors"
)

// Keep credential evidence separate from model checks and rate limits. The
// existing subject index selects one row per backend, including after restart.
const credentialEvidenceJoin = ` LEFT JOIN events AS credential ON credential.id=(
	SELECT id FROM events WHERE subject_type='backend_credential' AND subject_id=backends.name
	ORDER BY id DESC LIMIT 1)`
const credentialDeadlineSQL = `COALESCE(json_extract(credential.detail_json,'$.until'),0)`

// BackendCredential reads the key (only for adapters that use it) and the
// evidence revision in the same snapshot. The revision fences late replies.
func (s *Store) BackendCredential(ctx context.Context, b Backend, needKey bool) (key string, revision, until int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT CASE WHEN ? THEN api_key ELSE '' END, COALESCE(credential.id,0), `+credentialDeadlineSQL+` FROM backends`+credentialEvidenceJoin+` WHERE name=? AND host=? AND api_type=? AND cli_path=?`, needKey, b.Name, b.Host, b.APIType, b.CLIPath).Scan(&key, &revision, &until)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrConflict
	}
	return
}

// RecordCredentialDeadline changes only the evidence observed by this call.
// A successful probe can clear that rejection; a stale result cannot replace
// a later key correction, identity change or probe.
func (s *Store) RecordCredentialDeadline(ctx context.Context, name string, observed, until int64) error {
	return s.WithTx(ctx, func(tx *sql.Tx) error {
		var current int64
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(credential.id,0) FROM backends`+credentialEvidenceJoin+` WHERE name=?`, name).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if current != observed {
			return nil
		}
		if until == 0 {
			return resetCredentialHealth(tx, "system", name)
		}
		_, err = AppendEvent(tx, "system", "credential.rejected", "backend_credential", name, map[string]int64{"until": until})
		return err
	})
}

func resetCredentialHealth(tx *sql.Tx, actor, name string) error {
	_, err := AppendEvent(tx, actor, "credential.reset", "backend_credential", name, nil)
	return err
}
