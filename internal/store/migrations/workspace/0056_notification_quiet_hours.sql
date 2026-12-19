-- A person's quiet hours (setNotificationPreferences, push_quiet_hours): a
-- daily window, as HH:MM on the wall clock of an IANA time zone, in which
-- nothing is pushed to their devices. A missing row means none.
CREATE TABLE notification_quiet_hours (
    actor_id   uuid PRIMARY KEY REFERENCES actors (id),
    starts_at  text NOT NULL CHECK (starts_at ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    ends_at    text NOT NULL CHECK (ends_at ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$'),
    time_zone  text NOT NULL,
    updated_at timestamptz NOT NULL
);
