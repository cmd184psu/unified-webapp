package store

// migration99SQL gives cluster_away the column it lacks on a node that ran an early draft of migration 93.
const migration99SQL = `ALTER TABLE cluster_away ADD COLUMN was_on INTEGER NOT NULL DEFAULT 1;`

// alreadyThere counts, per migration, what shows its change is in the database already; then its SQL does not run.
var alreadyThere = map[int]string{
	99: `SELECT count(*) FROM pragma_table_info('cluster_away') WHERE name = 'was_on'`,
}
