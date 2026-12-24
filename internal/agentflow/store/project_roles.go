package store

import "context"

// ProjectRoles are the models a project names for itself, by role and in order. A role it leaves to the lists for
// all projects is not in it.
func (s *Store) ProjectRoles(ctx context.Context, slug string) (map[string][]CandidateRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT role, backend, model FROM role_candidates
		WHERE scope = 'project' AND project_id = ? ORDER BY role, position`, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]CandidateRef{}
	for rows.Next() {
		var role string
		var ref CandidateRef
		if err := rows.Scan(&role, &ref.Backend, &ref.Model); err != nil {
			return nil, err
		}
		out[role] = append(out[role], ref)
	}
	return out, rows.Err()
}
