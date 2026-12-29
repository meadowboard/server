-- People whose personal data was erased (specs/erasure.md).
ALTER TABLE actors ADD COLUMN erased boolean NOT NULL DEFAULT false;
ALTER TABLE actors ADD CONSTRAINT actors_erased_disabled CHECK (NOT erased OR (kind = 'human' AND status = 'disabled'));
