-- How a project sizes its items (specs/data-model.md): points, the
-- Fibonacci sequence, T-shirt sizes or hours. Existing projects use points.
ALTER TABLE projects ADD COLUMN estimate_scale text NOT NULL DEFAULT 'points'
    CHECK (estimate_scale IN ('points', 'fibonacci', 'tshirt', 'hours'));
