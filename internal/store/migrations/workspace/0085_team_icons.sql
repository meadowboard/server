-- A team's icon (specs/teams.md): one emoji shown next to its name, or
-- NULL for the default icon, as for projects.
ALTER TABLE teams ADD COLUMN icon text CHECK (octet_length(icon) BETWEEN 1 AND 64);
