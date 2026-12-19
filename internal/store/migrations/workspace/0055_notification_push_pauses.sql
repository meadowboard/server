-- Until when a person has paused all pushes to their devices
-- (setNotificationPreferences, push_paused_until). A missing row means
-- pushes are not paused; resuming deletes the row.
CREATE TABLE notification_push_pauses (
    actor_id     uuid PRIMARY KEY REFERENCES actors (id),
    paused_until timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL
);
