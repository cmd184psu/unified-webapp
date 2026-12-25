package store

// migration97SQL replaces the load limit by limits on what is really in use. The memory limit that was never changed
// gets the new default.
const migration97SQL = `
DELETE FROM settings WHERE key = 'load_cap_tenths';
DELETE FROM settings WHERE key = 'min_free_mem_gb' AND value IN ('0', '2');
`
