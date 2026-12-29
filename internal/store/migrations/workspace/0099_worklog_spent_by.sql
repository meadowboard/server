-- Whose time a worklog is (specs/time-tracking.md): the actor that logged
-- it, or the person an agent or app logged it for.
ALTER TABLE worklogs ADD COLUMN spent_by_actor_id uuid REFERENCES actors (id);
UPDATE worklogs SET spent_by_actor_id = actor_id;
ALTER TABLE worklogs ALTER COLUMN spent_by_actor_id SET NOT NULL;
