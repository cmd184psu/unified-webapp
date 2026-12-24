package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cmd184psu/unified-webapp/internal/agentflow/model"
)

// validateResearch refuses a setup that no research task could use.
func validateResearch(r model.ResearchSetup) error {
	names := map[string]bool{}
	for i, tool := range r.Tools {
		field := fmt.Sprintf("research.tools[%d]", i)
		if strings.TrimSpace(tool.Name) == "" {
			return Invalid(field+".name", "is required")
		}
		if names[tool.Name] {
			return Invalid(field+".name", fmt.Sprintf("tool %q is listed twice", tool.Name))
		}
		names[tool.Name] = true
		if strings.TrimSpace(tool.Use) == "" {
			return Invalid(field+".use", "must say how a worker runs the tool")
		}
	}
	if err := validateFolders("research.barred", r.Barred); err != nil {
		return err
	}
	if err := validateFolders("research.read", r.Read); err != nil {
		return err
	}
	for i, folder := range r.Read {
		if folder == "/" {
			return Invalid(fmt.Sprintf("research.read[%d]", i), "must be a folder, not the whole computer")
		}
		if slices.Contains(r.Barred, folder) {
			return Invalid(fmt.Sprintf("research.read[%d]", i), folder+" is also on the list of folders no task may read")
		}
	}
	return nil
}

func validateFolders(field string, folders []string) error {
	for i, folder := range folders {
		name := fmt.Sprintf("%s[%d]", field, i)
		if !filepath.IsAbs(folder) || filepath.Clean(folder) != folder {
			return Invalid(name, "must be a full path")
		}
		if _, err := os.Stat(folder); err != nil {
			return Invalid(name, folder+" does not exist")
		}
	}
	return nil
}

func writeResearch(ctx context.Context, tx *sql.Tx, p Project) error {
	b, err := json.Marshal(p.Research)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE projects SET research_json = ? WHERE slug = ?`, string(b), p.Slug)
	return err
}

func readResearch(ctx context.Context, q querier, slug string) (model.ResearchSetup, error) {
	var text string
	var r model.ResearchSetup
	if err := q.QueryRowContext(ctx, `SELECT research_json FROM projects WHERE slug = ?`, slug).Scan(&text); err != nil {
		return r, err
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		return r, fmt.Errorf("project %q research: %w", slug, err)
	}
	return r, nil
}
