-- Emoji reactions on comments (specs/mutations/addReaction.md). Each
-- person reacts with an emoji at most once per comment.
CREATE TABLE comment_reactions (
    comment_id uuid NOT NULL REFERENCES comments (id) ON DELETE CASCADE,
    actor_id   uuid NOT NULL REFERENCES actors (id),
    emoji      text NOT NULL CHECK (octet_length(emoji) BETWEEN 1 AND 64),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (comment_id, emoji, actor_id)
);
