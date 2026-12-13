-- Cartograph central store, schema version 1.
-- One row per collector run; facts and events reference the run.

CREATE TABLE IF NOT EXISTS runs (
    collector    TEXT        NOT NULL,
    run_id       TEXT        NOT NULL,
    generated_at TIMESTAMPTZ,
    received_at  TIMESTAMPTZ NOT NULL,
    summary      JSONB       NOT NULL DEFAULT '{}',
    topology     JSONB,
    extra        JSONB       NOT NULL DEFAULT '{}',
    PRIMARY KEY (collector, run_id)
);
CREATE INDEX IF NOT EXISTS runs_latest ON runs (collector, generated_at DESC);

CREATE TABLE IF NOT EXISTS facts (
    id          BIGSERIAL PRIMARY KEY,
    collector   TEXT        NOT NULL,
    run_id      TEXT        NOT NULL,
    subject     TEXT        NOT NULL,
    attribute   TEXT        NOT NULL,
    value       JSONB,
    status      TEXT        NOT NULL,
    source      TEXT        NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    note        TEXT        NOT NULL DEFAULT '',
    FOREIGN KEY (collector, run_id) REFERENCES runs ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS facts_subject ON facts (subject, attribute, observed_at DESC);

CREATE TABLE IF NOT EXISTS events (
    id          BIGSERIAL PRIMARY KEY,
    collector   TEXT        NOT NULL,
    run_id      TEXT        NOT NULL,
    key         TEXT        NOT NULL,
    kind        TEXT        NOT NULL,
    severity    TEXT        NOT NULL,
    device      TEXT        NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    body        JSONB       NOT NULL,
    UNIQUE (collector, key),
    FOREIGN KEY (collector, run_id) REFERENCES runs ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS events_time ON events (observed_at DESC);
