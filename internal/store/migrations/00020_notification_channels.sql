-- +goose Up
CREATE TABLE notification_channels (
    id              TEXT        PRIMARY KEY,
    name            TEXT        NOT NULL UNIQUE,
    kind            TEXT        NOT NULL,
    enabled         BOOLEAN     NOT NULL DEFAULT true,
    events          TEXT[]      NOT NULL DEFAULT '{}',
    config          JSONB       NOT NULL DEFAULT '{}',
    secrets         BYTEA,      -- AES-256-GCM sealed JSON; never returned by the API
    last_attempt_at TIMESTAMPTZ,
    last_ok         BOOLEAN,
    last_error      TEXT        NOT NULL DEFAULT '',
    last_event      TEXT        NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE notification_channels;
