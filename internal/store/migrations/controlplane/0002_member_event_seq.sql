-- The seq of the workspace event that last changed a membership
-- (specs/members.md, Where the data lives). Changes are applied from the
-- workspace's outbox, and one older than the last applied is skipped, so
-- applying them again or out of order can't undo a later change.
ALTER TABLE workspace_members ADD COLUMN event_seq bigint;
