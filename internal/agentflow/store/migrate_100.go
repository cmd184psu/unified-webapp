package store

// migration100SQL moves the folder for other nodes' projects out of the home directory, where it was never changed.
const migration100SQL = `
UPDATE settings SET value = '/opt/agentflow-projects' WHERE key = 'copies_folder' AND value = '~/agentflow-projects';
`
