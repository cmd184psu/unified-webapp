package store

// migration104SQL keeps that the owner has chosen a home's node for good.
const migration104SQL = `
ALTER TABLE cluster_homes ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0;
`
