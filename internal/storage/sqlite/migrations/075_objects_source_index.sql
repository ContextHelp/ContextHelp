-- Migration 075: index objects(source) for exact-URL lookups.
--
-- Plain (not partial) index: queries filter with source = ?, and SQLite
-- does not use a WHERE source != '' partial index for that predicate.
CREATE INDEX IF NOT EXISTS idx_objects_source ON objects(source);
