-- Undoing applied change sets (specs/change-sets.md, Revert): the steps
-- that undo one, worked out when it is applied, and the change set a
-- revert undoes.
ALTER TABLE change_sets ADD COLUMN inverse_steps jsonb;
ALTER TABLE change_sets ADD COLUMN reverts_change_set_id uuid REFERENCES change_sets (id);
