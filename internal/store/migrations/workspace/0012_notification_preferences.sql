-- A person's choice, per notification reason, whether it is also pushed
-- to their devices (specs/notifications.md, Push delivery). Reasons
-- without a row use the default.
CREATE TABLE notification_preferences (
    actor_id   uuid NOT NULL REFERENCES actors (id),
    reason     text NOT NULL CHECK (reason IN ('mentioned', 'assigned', 'review_requested', 'proposal_decided', 'commented', 'status_changed')),
    push       boolean NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (actor_id, reason)
);
