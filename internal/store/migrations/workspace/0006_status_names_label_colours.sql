-- A status has either a translated default name (name_key) or a custom
-- name, never both.
ALTER TABLE statuses ALTER COLUMN name_key DROP NOT NULL;
ALTER TABLE statuses ADD COLUMN name text CHECK (char_length(name) BETWEEN 1 AND 100);
ALTER TABLE statuses ADD CONSTRAINT statuses_one_name CHECK ((name_key IS NULL) <> (name IS NULL));

-- Label colours are a fixed set of theme tokens, and label names are
-- unique per project regardless of case. labels holds a handful of rows
-- per project, so building the index in this transaction is cheap.
ALTER TABLE labels DROP CONSTRAINT labels_color_token_check;
ALTER TABLE labels ADD CONSTRAINT labels_color_token_check
    CHECK (color_token IN ('gray', 'red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink'));
ALTER TABLE labels ADD CONSTRAINT labels_name_length CHECK (char_length(name) <= 50);
ALTER TABLE labels DROP CONSTRAINT labels_project_id_name_key;
CREATE UNIQUE INDEX labels_project_name_ci ON labels (project_id, lower(name));
