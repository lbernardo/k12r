-- +goose Up
-- Runtime settings edited from the console (single sign-on, notifications,
-- backups...). One JSON document per key; see internal/settings.
CREATE TABLE settings (
    key        TEXT        PRIMARY KEY,
    value      JSONB       NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_by TEXT        NOT NULL DEFAULT ''
);

-- +goose Down
DROP TABLE settings;
