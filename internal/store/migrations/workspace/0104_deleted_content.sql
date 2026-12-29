-- Lists deleted items and comments, latest first (specs/erasure.md).
CREATE INDEX events_deleted_content ON events (seq) WHERE type IN ('item.deleted', 'comment.deleted');
