-- Acceptance criteria (specs/mutations/addCriterion.md): a checklist on
-- an item that says when it is done, each criterion marked met or not.
CREATE TABLE item_criteria (
    id uuid PRIMARY KEY,
    item_id uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    position integer NOT NULL,
    text text NOT NULL CHECK (char_length(text) BETWEEN 1 AND 500),
    met boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);
CREATE INDEX item_criteria_item ON item_criteria (item_id, position);
