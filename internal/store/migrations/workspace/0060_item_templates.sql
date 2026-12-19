-- Item templates (specs/item-templates.md): a project's starting points
-- for new items, each prefilling a title, a description, a priority, an
-- estimate and labels.
CREATE TABLE item_templates (
    id          uuid PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id),
    name        text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    title       text NOT NULL CHECK (char_length(title) <= 500),
    body_md     text NOT NULL,
    priority    smallint NOT NULL CHECK (priority BETWEEN 0 AND 4),
    estimate    integer CHECK (estimate BETWEEN 0 AND 1000),
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    version     bigint NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX item_templates_name ON item_templates (project_id, lower(name));

-- Deleting a label removes it from every template, as from every item.
CREATE TABLE item_template_labels (
    template_id uuid NOT NULL REFERENCES item_templates (id) ON DELETE CASCADE,
    label_id    uuid NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    PRIMARY KEY (template_id, label_id)
);

CREATE INDEX item_template_labels_label ON item_template_labels (label_id);
