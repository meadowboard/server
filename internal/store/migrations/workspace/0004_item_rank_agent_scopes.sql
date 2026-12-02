-- items.rank orders items within a project as a fractional index: a string
-- of base-62 digits (0-9, A-Z, a-z) compared byte by byte, which is why it
-- uses the "C" collation. The server computes every rank and checks its full
-- format (see internal/domain/rank); the database only checks the alphabet.
--
-- The constant default only fills existing rows without rewriting the table;
-- it is dropped at once so that every new item must be given a rank. Items
-- with equal ranks are ordered by number.
ALTER TABLE items ADD COLUMN rank text COLLATE "C" NOT NULL DEFAULT 'a0'
    CHECK (rank ~ '^[0-9A-Za-z]+$');
ALTER TABLE items ALTER COLUMN rank DROP DEFAULT;

-- The scopes an agent's OAuth client may request. A token never gets more.
ALTER TABLE agents ADD COLUMN granted_scopes text[] NOT NULL DEFAULT '{}';
