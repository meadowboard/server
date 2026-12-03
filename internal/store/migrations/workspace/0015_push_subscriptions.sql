-- Devices registered for push notifications (specs/notifications.md, Push
-- delivery). A browser profile has one endpoint whoever is signed in, so
-- the endpoint is unique.
CREATE TABLE push_subscriptions (
    id           uuid PRIMARY KEY,
    actor_id     uuid NOT NULL REFERENCES actors (id),
    channel      text NOT NULL CHECK (channel IN ('web_push')),
    endpoint     text NOT NULL UNIQUE,
    p256dh       text NOT NULL,
    auth_secret  text NOT NULL,
    device_label text,
    created_at   timestamptz NOT NULL,
    updated_at   timestamptz NOT NULL,
    last_used_at timestamptz
);

CREATE INDEX push_subscriptions_actor ON push_subscriptions (actor_id, created_at);
