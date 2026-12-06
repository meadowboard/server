-- Agents the server creates and runs itself, such as each person's setup
-- assistant (specs/assistant.md). NULL for every other agent. A person
-- has at most one built-in agent of each kind.
ALTER TABLE agents ADD COLUMN builtin text CHECK (builtin IN ('setup_assistant'));
