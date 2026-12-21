-- How a project plans its work (specs/data-model.md, Methods): scrum,
-- kanban or relay. Projects that use cycles plan in sprints, so they
-- become scrum; the others kanban.
ALTER TABLE projects ADD COLUMN method text NOT NULL DEFAULT 'kanban'
    CHECK (method IN ('scrum', 'kanban', 'relay'));
UPDATE projects SET method = 'scrum' WHERE 'cycles' = ANY (features);
