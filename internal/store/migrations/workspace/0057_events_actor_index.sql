-- Serves getActorActivity: one actor's events, newest first.
CREATE INDEX events_actor ON events (actor_id, seq);
