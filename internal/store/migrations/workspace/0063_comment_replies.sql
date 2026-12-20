-- Replies to comments (specs/mutations/addComment.md): a reply names the
-- top-level comment it answers, on the same item. Deleting a comment
-- deletes its replies.
ALTER TABLE comments ADD COLUMN parent_comment_id uuid REFERENCES comments (id) ON DELETE CASCADE;

CREATE INDEX comments_parent ON comments (parent_comment_id) WHERE parent_comment_id IS NOT NULL;
