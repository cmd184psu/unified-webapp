package store

// migration92SQL brings research tasks: what kind of task it is, the folders outside its copy it may read, and
// what each project lets such tasks use.
const migration92SQL = `
ALTER TABLE tasks ADD COLUMN kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'research'));
ALTER TABLE tasks ADD COLUMN read_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE projects ADD COLUMN research_json TEXT NOT NULL DEFAULT '{}';
`
