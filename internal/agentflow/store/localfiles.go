package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// validateLocalFiles checks the files that every working copy gets a link to. They lie inside the project's folder.
func validateLocalFiles(p Project) error {
	for i, name := range p.LocalFiles {
		field := fmt.Sprintf("local_files[%d]", i)
		first, _, _ := strings.Cut(filepath.ToSlash(name), "/")
		if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." || first == ".git" {
			return Invalid(field, "must be a file or folder inside the project's folder, such as assets")
		}
		if _, err := os.Stat(filepath.Join(p.RepoPath, name)); err != nil {
			return Invalid(field, "the project's folder has no "+name)
		}
	}
	return nil
}

func writeLocalFiles(ctx context.Context, tx *sql.Tx, p Project) error {
	names := p.LocalFiles
	if names == nil {
		names = []string{}
	}
	b, err := json.Marshal(names)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE projects SET local_files_json = ? WHERE slug = ?`, string(b), p.Slug)
	return err
}

func readLocalFiles(ctx context.Context, q querier, slug string) ([]string, error) {
	var text string
	var names []string
	if err := q.QueryRowContext(ctx, `SELECT local_files_json FROM projects WHERE slug = ?`, slug).Scan(&text); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(text), &names); err != nil {
		return nil, fmt.Errorf("project %q local files: %w", slug, err)
	}
	return names, nil
}
