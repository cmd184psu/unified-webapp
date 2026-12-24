package store

// migration94SQL remembers when the settings and providers that all nodes share were last changed, and where.
const migration94SQL = `
CREATE TABLE cluster_shared (
  one INTEGER PRIMARY KEY CHECK (one = 1),
  changed INTEGER NOT NULL,
  node TEXT NOT NULL,
  print TEXT NOT NULL
);
`
