-- Timesheets (specs/time-tracking.md) read the worklogs of a period,
-- usually of one person.
CREATE INDEX worklogs_day ON worklogs (spent_on, created_at, id);
CREATE INDEX worklogs_person_day ON worklogs (spent_by_actor_id, spent_on);
