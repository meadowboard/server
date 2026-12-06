-- Each installed app's message catalogues (specs/app-manifest.md,
-- Localisation), fetched with its manifest: a JSON object of locale to an
-- object of message key to message. Null until first fetched.
ALTER TABLE apps ADD COLUMN catalogues jsonb;
