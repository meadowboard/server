-- Each person's Automations agent runs the automations they applied
-- (specs/automations.md), next to their setup assistant.
ALTER TABLE agents DROP CONSTRAINT agents_builtin_check;
ALTER TABLE agents ADD CONSTRAINT agents_builtin_check CHECK (builtin IN ('setup_assistant', 'automations'));
