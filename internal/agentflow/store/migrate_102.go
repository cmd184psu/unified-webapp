package store

// migration102SQL creates the home_used_up and seat_last_model tables.
const migration102SQL = `
CREATE TABLE home_used_up (
  home TEXT NOT NULL,
  model TEXT NOT NULL,
  until INTEGER NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  since INTEGER NOT NULL,
  PRIMARY KEY (home, model)
);
CREATE TABLE seat_last_model (
  backend TEXT PRIMARY KEY,
  model TEXT NOT NULL DEFAULT '',
  refused_model TEXT NOT NULL DEFAULT '',
  refused_until INTEGER NOT NULL DEFAULT 0,
  reclaim INTEGER NOT NULL DEFAULT 0
);
`
