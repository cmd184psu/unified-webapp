package store

// migration95SQL adds the folder for copies of other nodes' projects.
const migration95SQL = `
INSERT OR IGNORE INTO settings (key, value) VALUES ('copies_folder', '~/agentflow-projects');
`
