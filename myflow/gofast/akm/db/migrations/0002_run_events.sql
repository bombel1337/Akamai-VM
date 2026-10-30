-- The app's own account of a run: which account it worked on and every step it logged (plan "akm.kubap.pl",
-- runs on the dashboard). Events go with their run.

ALTER TABLE runs ADD COLUMN account TEXT NOT NULL DEFAULT '';

CREATE TABLE run_events (
    id      BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id  TEXT NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
    at      TIMESTAMPTZ NOT NULL,
    level   TEXT NOT NULL,                     -- info | warn | error
    step    TEXT NOT NULL DEFAULT '',          -- the app's function name, e.g. usernameLookup
    msg     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX run_events_run_idx ON run_events (run_id, id);
