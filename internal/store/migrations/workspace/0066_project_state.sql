-- Where a project stands (specs/data-model.md): planned, active, paused,
-- completed or cancelled. Existing projects are active.
ALTER TABLE projects ADD COLUMN state text NOT NULL DEFAULT 'active'
    CHECK (state IN ('planned', 'active', 'paused', 'completed', 'cancelled'));
