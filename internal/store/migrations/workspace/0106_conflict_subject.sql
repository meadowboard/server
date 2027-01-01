-- A stored conflict can be about a document as well as an item, so that
-- erasing either clears the current values the result carries
-- (specs/erasure.md).
ALTER TABLE mutation_results RENAME COLUMN item_id TO subject_id;
ALTER INDEX mutation_results_item RENAME TO mutation_results_subject;
