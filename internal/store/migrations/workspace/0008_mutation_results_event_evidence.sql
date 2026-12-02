-- The outcome of every submitted mutation, so that resending one with the
-- same client_mutation_id returns the original result and changes nothing.
CREATE TABLE mutation_results (
    client_mutation_id uuid PRIMARY KEY,
    actor_id           uuid NOT NULL REFERENCES actors (id),
    name               text NOT NULL,
    version            integer NOT NULL,
    -- applied, proposed or conflict; rejections carry reason_key and the
    -- HTTP status they were answered with.
    status             text NOT NULL CHECK (status IN ('applied', 'proposed', 'conflict', 'rejected')),
    seq                bigint,
    proposal_id        uuid,
    reason_key         text,
    detail             text,
    http_status        integer NOT NULL,
    current_values     jsonb,
    created_at         timestamptz NOT NULL,
    CHECK ((status = 'rejected') = (reason_key IS NOT NULL))
);

-- Evidence an agent or app attached to the mutation that caused an event.
ALTER TABLE events ADD COLUMN evidence jsonb;
