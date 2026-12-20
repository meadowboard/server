-- Resolved comment threads (specs/data-model.md): who resolved a
-- top-level comment and when. The checks are added NOT VALID, so adding
-- them doesn't scan comments; the next migration validates them.
ALTER TABLE comments ADD COLUMN resolved_at timestamptz,
    ADD COLUMN resolved_by_actor_id uuid REFERENCES actors (id),
    ADD CONSTRAINT comments_resolved_by CHECK ((resolved_at IS NULL) = (resolved_by_actor_id IS NULL)) NOT VALID,
    ADD CONSTRAINT comments_resolved_top_level CHECK (resolved_at IS NULL OR parent_comment_id IS NULL) NOT VALID;
