package store

// migration98SQL gives the words that make a task risky their new default, where they were never changed.
const migration98SQL = `
DELETE FROM settings WHERE key = 'risky_words' AND value = 'migration, promote, auth, key, credential';
`
