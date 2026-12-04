-- A project's description, lead and the optional parts its clients show
-- (specs/data-model.md). Existing projects keep showing cycles.
ALTER TABLE projects
    ADD COLUMN description_md text NOT NULL DEFAULT '',
    ADD COLUMN lead_actor_id uuid REFERENCES actors (id),
    ADD COLUMN features text[] NOT NULL DEFAULT '{cycles}'
        CHECK (features <@ ARRAY['cycles', 'releases', 'estimates']::text[]);
