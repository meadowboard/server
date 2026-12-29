-- Erasing text from the event log (specs/erasure.md). The log stays
-- append-only, with one exception: a transaction that declares an erasure
-- may replace an event's payload and evidence, and must then set
-- erased_at. Everything else in the event is still refused a change, and
-- so are deletes and truncation.
ALTER TABLE events ADD COLUMN erased_at timestamptz;

CREATE OR REPLACE FUNCTION events_are_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    kept events;
BEGIN
    IF TG_OP = 'UPDATE' AND current_setting('meadowboard.erasing', true) = 'on' AND NEW.erased_at IS NOT NULL THEN
        kept := NEW;
        kept.payload := OLD.payload;
        kept.evidence := OLD.evidence;
        kept.erased_at := OLD.erased_at;
        IF kept IS NOT DISTINCT FROM OLD THEN
            RETURN NEW;
        END IF;
    END IF;
    RAISE EXCEPTION 'events are append-only';
END;
$$;

-- The item a stored conflict is about, so that erasing the item also
-- clears the current values the result carries.
ALTER TABLE mutation_results ADD COLUMN item_id uuid;
CREATE INDEX mutation_results_item ON mutation_results (item_id) WHERE item_id IS NOT NULL;
