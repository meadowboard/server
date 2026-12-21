-- Due-date reminders (specs/notifications.md, Due dates): the reminders
-- already written, so each is written once per item, kind and due day,
-- and the new notification reasons. NOT VALID skips the scan here; the
-- next migration validates.
CREATE TABLE item_due_reminders (
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('due_soon', 'overdue')),
    due_on     date NOT NULL,
    event_seq  bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (item_id, kind, due_on)
);

ALTER TABLE notifications DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mentioned', 'assigned', 'review_requested', 'proposal_decided',
        'replied', 'commented', 'status_changed', 'due_soon', 'overdue', 'project_update_posted', 'change_set_waiting',
        'change_set_decided')) NOT VALID;
ALTER TABLE notification_preferences DROP CONSTRAINT notification_preferences_reason_check,
    ADD CONSTRAINT notification_preferences_reason_check CHECK (reason IN ('mentioned', 'assigned', 'review_requested',
        'proposal_decided', 'replied', 'commented', 'status_changed', 'due_soon', 'overdue', 'project_update_posted',
        'change_set_waiting', 'change_set_decided')) NOT VALID;
