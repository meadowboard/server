-- The automation whose run caused an event, if any (specs/automations.md).
-- No foreign key: the event log outlives a deleted automation.
ALTER TABLE events ADD COLUMN automation_id uuid;
