package store

// migration101SQL forgets the runbook path that was filled in without anyone choosing it.
const migration101SQL = `
UPDATE settings SET value = '' WHERE key = 'coordinator_runbook' AND value = '~/work/coordinator/BEAM-COORD.md';
`
