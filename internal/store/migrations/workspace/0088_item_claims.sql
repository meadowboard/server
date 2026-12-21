-- Claims (specs/mutations/claimItem.md): who is working on an item right
-- now, and until when the claim holds unless it is renewed.
ALTER TABLE items ADD COLUMN claimed_by_actor_id uuid REFERENCES actors (id);
ALTER TABLE items ADD COLUMN claim_expires_at timestamptz;
ALTER TABLE items ADD CONSTRAINT items_claim_complete
    CHECK ((claimed_by_actor_id IS NULL) = (claim_expires_at IS NULL));
