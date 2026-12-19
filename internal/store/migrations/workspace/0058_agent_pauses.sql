-- When a person paused an agent (pauseAgent). While set, the server
-- rejects every mutation the agent sends; resumeAgent clears it.
ALTER TABLE agents ADD COLUMN paused_at timestamptz;
