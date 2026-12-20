-- A project's icon (specs/data-model.md): one emoji shown next to its
-- name, or NULL for the default icon.
ALTER TABLE projects ADD COLUMN icon text CHECK (octet_length(icon) BETWEEN 1 AND 64);
