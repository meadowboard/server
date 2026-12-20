-- Reply notifications (specs/notifications.md): widen the reason checks.
-- NOT VALID skips the scan here; the next migration validates.
ALTER TABLE notifications DROP CONSTRAINT notifications_reason_check,
    ADD CONSTRAINT notifications_reason_check CHECK (reason IN ('mentioned', 'assigned', 'review_requested', 'proposal_decided',
        'replied', 'commented', 'status_changed', 'change_set_waiting', 'change_set_decided')) NOT VALID;
ALTER TABLE notification_preferences DROP CONSTRAINT notification_preferences_reason_check,
    ADD CONSTRAINT notification_preferences_reason_check CHECK (reason IN ('mentioned', 'assigned', 'review_requested',
        'proposal_decided', 'replied', 'commented', 'status_changed', 'change_set_waiting', 'change_set_decided')) NOT VALID;
