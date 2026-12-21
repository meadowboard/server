-- The optional review status category (specs/data-model.md): work waiting
-- for someone to check it before it counts as done.
ALTER TABLE statuses DROP CONSTRAINT statuses_category_check;
ALTER TABLE statuses ADD CONSTRAINT statuses_category_check
    CHECK (category IN ('backlog', 'todo', 'in_progress', 'review', 'done', 'cancelled'));
