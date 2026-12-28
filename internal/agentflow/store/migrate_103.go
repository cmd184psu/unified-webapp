package store

// migration103SQL lets a project have several active efforts at once: those whose files do not overlap are
// planned and built side by side. A plain index keeps the lookups by project fast.
const migration103SQL = `
DROP INDEX IF EXISTS idx_efforts_one_active;
CREATE INDEX idx_efforts_project ON efforts(project);
`
