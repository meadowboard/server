-- The playbook and answers a change set's steps were rendered from, as its
-- author recorded them (specs/change-sets.md, Source).
ALTER TABLE change_sets ADD COLUMN source jsonb;
