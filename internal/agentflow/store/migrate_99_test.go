package store

import (
	"path/filepath"
	"testing"
)

const earlyClusterAway = `
DROP TABLE cluster_away;
CREATE TABLE cluster_away (backend TEXT PRIMARY KEY, state TEXT NOT NULL CHECK (state IN ('leaving', 'away')));
INSERT INTO cluster_away (backend, state) VALUES ('fb-4a', 'away');
`

func TestAClusterTableMadeByAnEarlyDraftGetsItsMissingColumn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "early.db")
	early, err := openWith(path, migrations[:98])
	if err != nil {
		t.Fatal(err)
	}
	_, err = early.db.Exec(earlyClusterAway)
	early.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := openWith(path, migrations)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer s.Close()
	var state string
	var wasOn int
	err = s.db.QueryRow("SELECT state, was_on FROM cluster_away WHERE backend = 'fb-4a'").Scan(&state, &wasOn)
	if err != nil || state != "away" || wasOn != 1 {
		t.Fatalf("state %q was_on %d err %v, want away, 1", state, wasOn, err)
	}
}
