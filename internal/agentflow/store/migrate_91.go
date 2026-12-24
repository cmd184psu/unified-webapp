package store

// migration91SQL lets a task belong to a group of files (clusters): which group, and what it does there.
const migration91SQL = `
ALTER TABLE tasks ADD COLUMN cluster TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN part TEXT NOT NULL DEFAULT '' CHECK (part IN ('', 'setup', 'file', 'repair', 'close'));
`
