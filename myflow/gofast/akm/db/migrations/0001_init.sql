-- akm: the hosted gofast service's own database (plan "akm.kubap.pl").

CREATE TABLE api_keys (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name          TEXT NOT NULL,
    prefix        TEXT NOT NULL,              -- first characters of the secret, shown in the UI
    hash          TEXT NOT NULL UNIQUE,       -- sha256 hex of the secret; the secret itself is never stored
    rate_per_min  INT NOT NULL DEFAULT 600,   -- 0 = unlimited
    note          TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    revoked_at    TIMESTAMPTZ,
    last_used_at  TIMESTAMPTZ
);

-- One run of the caller's script (zalando.exe task). The id is the app's own run uid (X-Akm-Run).
CREATE TABLE runs (
    id           TEXT PRIMARY KEY,
    key_id       BIGINT REFERENCES api_keys(id) ON DELETE SET NULL,
    mode         TEXT NOT NULL DEFAULT '',
    app_version  TEXT NOT NULL DEFAULT '',
    started_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    finished_at  TIMESTAMPTZ,
    status       TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'passed', 'failed', 'unknown')),
    error        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX runs_started_idx ON runs (started_at DESC);

-- One call to /sensor, /sensor-sandbox or /sbsd. Cookies are never stored, only their state and a session hash.
-- The server takes ids from the sequence in blocks so it can hand the id back in the response before the row is
-- written (rows are written in the background, never on the request path).
CREATE SEQUENCE attempts_id_seq;
CREATE TABLE attempts (
    id               BIGINT PRIMARY KEY DEFAULT nextval('attempts_id_seq'),
    at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    key_id           BIGINT REFERENCES api_keys(id) ON DELETE SET NULL,
    run_id           TEXT,
    endpoint         TEXT NOT NULL,           -- sensor | sensor-sandbox | sbsd
    host             TEXT NOT NULL DEFAULT '',
    page_url         TEXT NOT NULL DEFAULT '',
    build            TEXT NOT NULL DEFAULT '', -- sensor: section0; sbsd: script_id
    session_key      TEXT NOT NULL DEFAULT '', -- sha256(bm_sz or sbsd_o)[:16]
    seq              INT NOT NULL DEFAULT 0,
    abck_in          TEXT NOT NULL DEFAULT '', -- state of the _abck the caller held: 0, -1, …
    http_status      INT NOT NULL,
    error            TEXT NOT NULL DEFAULT '',
    via              TEXT NOT NULL DEFAULT '', -- how the constants / template were resolved
    took_ms          INT NOT NULL DEFAULT 0,
    client_ip        TEXT NOT NULL DEFAULT '',
    outcome          TEXT NOT NULL DEFAULT 'pending'
                     CHECK (outcome IN ('pending', 'cleared', 'not_cleared', 'passed', 'failed', 'error', 'unknown')),
    outcome_source   TEXT NOT NULL DEFAULT '',  -- report | next_request | run | timeout
    outcome_at       TIMESTAMPTZ,
    outcome_detail   TEXT NOT NULL DEFAULT '',
    failure_ref      TEXT NOT NULL DEFAULT ''   -- file under the data dir with the request (no cookies)
);
CREATE INDEX attempts_at_idx      ON attempts (at DESC);
CREATE INDEX attempts_key_idx     ON attempts (key_id, at DESC);
CREATE INDEX attempts_session_idx ON attempts (session_key, at DESC);
CREATE INDEX attempts_run_idx     ON attempts (run_id);
CREATE INDEX attempts_pending_idx ON attempts (at) WHERE outcome = 'pending';

CREATE TABLE logs (
    id     BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    level  TEXT NOT NULL,                     -- info | warn | error
    msg    TEXT NOT NULL
);
CREATE INDEX logs_at_idx ON logs (at DESC);
