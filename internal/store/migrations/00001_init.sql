-- +goose Up
CREATE TABLE audit_events (
    id          BIGSERIAL PRIMARY KEY,
    time        TIMESTAMPTZ NOT NULL DEFAULT now(),
    type        TEXT        NOT NULL,
    username    TEXT        NOT NULL DEFAULT '',
    groups      TEXT[]      NOT NULL DEFAULT '{}',
    cluster     TEXT        NOT NULL DEFAULT '',
    verb        TEXT        NOT NULL DEFAULT '',
    resource    TEXT        NOT NULL DEFAULT '',
    subresource TEXT        NOT NULL DEFAULT '',
    namespace   TEXT        NOT NULL DEFAULT '',
    name        TEXT        NOT NULL DEFAULT '',
    status_code INT         NOT NULL DEFAULT 0,
    latency_ms  INT         NOT NULL DEFAULT 0,
    source_ip   TEXT        NOT NULL DEFAULT '',
    user_agent  TEXT        NOT NULL DEFAULT '',
    request_id  TEXT        NOT NULL DEFAULT '',
    details     JSONB       NOT NULL DEFAULT '{}'
);
CREATE INDEX audit_events_time_idx ON audit_events (time DESC);
CREATE INDEX audit_events_user_time_idx ON audit_events (username, time DESC);
CREATE INDEX audit_events_cluster_time_idx ON audit_events (cluster, time DESC);

CREATE TABLE sessions (
    id           TEXT        PRIMARY KEY, -- sha256 of the session token
    username     TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    source_ip    TEXT        NOT NULL DEFAULT '',
    user_agent   TEXT        NOT NULL DEFAULT ''
);
CREATE INDEX sessions_username_idx ON sessions (username);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

CREATE TABLE tunnel_routes (
    cluster      TEXT        PRIMARY KEY,
    replica      TEXT        NOT NULL,
    connected_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE tunnel_routes;
DROP TABLE sessions;
DROP TABLE audit_events;
