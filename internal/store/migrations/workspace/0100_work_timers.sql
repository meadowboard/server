-- Work timers (specs/time-tracking.md): the one timer a person may have
-- running, on the item they are working on. Stopping it writes a worklog.
CREATE TABLE work_timers (
    actor_id   uuid PRIMARY KEY REFERENCES actors (id),
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL
);

CREATE INDEX work_timers_item ON work_timers (item_id);
