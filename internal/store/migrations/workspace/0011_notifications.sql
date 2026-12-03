-- Each person's notification inbox (specs/notifications.md). A
-- notification points at the event that caused it; its text is never
-- stored. It is shown only while the recipient may see that event.
CREATE TABLE notifications (
    id                 uuid PRIMARY KEY,
    recipient_actor_id uuid NOT NULL REFERENCES actors (id),
    reason             text NOT NULL CHECK (reason IN ('mentioned', 'assigned', 'review_requested', 'proposal_decided', 'commented', 'status_changed')),
    event_seq          bigint NOT NULL REFERENCES events (seq),
    -- The item the event is about, if any. Not a foreign key: the
    -- notification outlives a deleted item, hidden by the event's visibility.
    item_id            uuid,
    created_at         timestamptz NOT NULL,
    read_at            timestamptz,
    UNIQUE (recipient_actor_id, event_seq)
);

CREATE INDEX notifications_inbox ON notifications (recipient_actor_id, created_at DESC, id DESC);
CREATE INDEX notifications_unread ON notifications (recipient_actor_id, created_at) WHERE read_at IS NULL;
