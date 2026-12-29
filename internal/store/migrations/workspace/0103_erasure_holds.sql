-- Projects whose content can't be erased (specs/erasure.md, Holds).
CREATE TABLE erasure_holds (
    project_id uuid PRIMARY KEY REFERENCES projects (id),
    held_by    uuid NOT NULL REFERENCES actors (id),
    held_at    timestamptz NOT NULL
);
