package store

// migration93SQL brings the cluster: which node each home belongs on and which may use it, what every paired
// node last said about itself, and the seats that are closed here because their home is on another node.
const migration93SQL = `
CREATE TABLE cluster_homes (
  name TEXT PRIMARY KEY,
  node TEXT NOT NULL,
  changed INTEGER NOT NULL,
  now INTEGER NOT NULL DEFAULT 0,
  forced INTEGER NOT NULL DEFAULT 0,
  holder TEXT NOT NULL DEFAULT '',
  given INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE cluster_round (one INTEGER PRIMARY KEY CHECK (one = 1), at INTEGER NOT NULL);
CREATE TABLE cluster_away (
  backend TEXT PRIMARY KEY,
  state TEXT NOT NULL CHECK (state IN ('leaving', 'away')),
  was_on INTEGER NOT NULL
);
ALTER TABLE peers ADD COLUMN report_json TEXT NOT NULL DEFAULT '';
ALTER TABLE peers ADD COLUMN reported INTEGER NOT NULL DEFAULT 0;
INSERT OR IGNORE INTO settings (key, value) VALUES ('node_rank', '0');
INSERT OR IGNORE INTO settings (key, value) VALUES ('node_silence', '3m');
INSERT OR IGNORE INTO settings (key, value) VALUES ('home_grace', '4h');
INSERT OR IGNORE INTO settings (key, value) VALUES ('home_release', '4h10m');
`
