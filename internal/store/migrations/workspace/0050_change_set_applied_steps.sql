-- What each step of an applied change set did, kept from the run that
-- applied it (specs/change-sets.md, Apply): its configuration events and
-- how many items it changed. NULL until applied, and for change sets
-- applied before this was kept.
ALTER TABLE change_sets ADD COLUMN applied_steps jsonb;
