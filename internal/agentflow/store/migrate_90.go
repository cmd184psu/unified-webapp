package store

// migration90SQL brings a database to AgentFlow v0.1. A task gets one work review (K4), so the
// candidate lists of the second pass go. Stages that pass ran in the past stay readable.
const migration90SQL = `
DELETE FROM role_candidates WHERE role = 'critique';
`
