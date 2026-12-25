package store

// migration96SQL adds the files of a project that are not in git and that every working copy needs.
const migration96SQL = `
ALTER TABLE projects ADD COLUMN local_files_json TEXT NOT NULL DEFAULT '[]';
`
