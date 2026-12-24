package store

import (
	"slices"
	"strings"
	"testing"
)

// staysBehind are the columns a build does not take along when it moves to another node, and why.
var staysBehind = map[string]string{
	"efforts.project":             "the receiving node knows it as its own project",
	"efforts.integration_branch":  "the receiving node makes its own",
	"efforts.base_commit":         "travels in the envelope, where it is checked",
	"efforts.yolo":                "a permission of the sending node's owner",
	"efforts.execution_peer":      "which node holds the build is what the move itself changes",
	"efforts.delegated_from":      "which node holds the build is what the move itself changes",
	"efforts.cleanup_after_merge": "clearing up is each node's own business",
	"efforts.issue":               "the ticket tracker is on the sending node",
	"efforts.auto_start":          "a moved build is started by the move",
	"attempts.worktree":           "a folder of the sending node",
	"frd_questions.stage":         "only says which step asked",
	"stages.lane_job_id":          "a job of the sending node",
	"stages.raw_output":           "a model's words stay where they were said",
	"stages.parsed_json":          "a model's words stay where they were said",
	"stages.prompt_path":          "a file of the sending node",
	"stages.relaxations_json":     "a decision about the sending node's models",
	"stages.input_hash":           "guards a step that has ended",
	"stages.session":              "a terminal of the sending node",
}

// A column added to a table must either travel with a build or be listed above. Otherwise a build arrives
// on the other node without it, and nobody notices: a research task became an ordinary one that way.
func TestAMovedBuildTakesEverythingAlong(t *testing.T) {
	st, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, table := range portableTables {
		carried := strings.Split(table.columns, ",")
		for _, column := range columnsOf(t, st, table.name) {
			_, stays := staysBehind[table.name+"."+column]
			if travels := slices.Contains(carried, column); travels == stays {
				t.Errorf("%s.%s: travels %t, listed as staying behind %t", table.name, column, travels, stays)
			}
		}
	}
}

func columnsOf(t *testing.T, st *Store, table string) []string {
	t.Helper()
	rows, err := st.DB().Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		t.Fatalf("%s: %d columns (%v)", table, len(out), err)
	}
	return out
}
