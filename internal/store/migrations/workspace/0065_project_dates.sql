-- A project's planned start and target days (specs/data-model.md), for
-- roadmaps and timelines of projects.
ALTER TABLE projects ADD COLUMN starts_on date;
ALTER TABLE projects ADD COLUMN target_on date;
ALTER TABLE projects ADD CONSTRAINT projects_dates CHECK (target_on >= starts_on);
