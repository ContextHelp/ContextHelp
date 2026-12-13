-- Migration 078: suggest_feedback, per-principal accept/dismiss counters
-- for suggested tags and mentions.
--
-- One row per (owner_principal, kind, value_key). value_key is the value
-- in compared form (a tag's match key, a mention's @namespace.name).
-- Counters and the last decision time only: no content, URL or title.
-- Times are RFC 3339 UTC. IF NOT EXISTS makes it re-runnable.
CREATE TABLE IF NOT EXISTS suggest_feedback (
    owner_principal TEXT NOT NULL,
    kind            TEXT NOT NULL,
    value_key       TEXT NOT NULL,
    accepted        INTEGER NOT NULL DEFAULT 0,
    dismissed       INTEGER NOT NULL DEFAULT 0,
    decided_at      TEXT NOT NULL,
    PRIMARY KEY (owner_principal, kind, value_key)
);
