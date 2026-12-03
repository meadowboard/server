-- Invitations to join the workspace (specs/members.md). An invitation is
-- pending while it is neither accepted nor revoked and has not expired;
-- inviteMember keeps at most one pending per email address, compared
-- case-insensitively. The address stays in the workspace's own database.
CREATE TABLE invitations (
    id                  uuid PRIMARY KEY,
    email               text NOT NULL CHECK (email <> '' AND char_length(email) <= 320),
    role                text NOT NULL CHECK (role IN ('owner', 'admin', 'member', 'guest')),
    invited_by_actor_id uuid NOT NULL REFERENCES actors (id),
    created_at          timestamptz NOT NULL,
    expires_at          timestamptz NOT NULL,
    accepted_at         timestamptz,
    accepted_actor_id   uuid REFERENCES actors (id),
    revoked_at          timestamptz,
    CHECK ((accepted_at IS NULL) = (accepted_actor_id IS NULL)),
    CHECK (accepted_at IS NULL OR revoked_at IS NULL)
);

CREATE INDEX invitations_email ON invitations (lower(email));
CREATE INDEX invitations_open ON invitations (created_at, id) WHERE accepted_at IS NULL AND revoked_at IS NULL;
