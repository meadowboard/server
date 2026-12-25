-- When an item entered its current status (specs/data-model.md, Rules), so
-- clients can show how long it has been there. The column stays nullable:
-- readers fall back to created_at. Existing items take the time of their
-- latest status change in the event log, or their creation.
ALTER TABLE items ADD COLUMN status_changed_at timestamptz;

UPDATE items i SET status_changed_at = coalesce(
    (SELECT max(e.occurred_at) FROM events e
      WHERE e.subject_kind = 'item' AND e.subject_id = i.id
        AND e.type = 'item.updated'
        AND e.payload->'changes' ? 'status_id'),
    i.created_at);
