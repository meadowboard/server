-- Views can use the calendar layout (specs/views.md, Calendar). The new check
-- allows every value the old one did, so existing rows stay valid.
ALTER TABLE views DROP CONSTRAINT views_layout_check;
ALTER TABLE views ADD CONSTRAINT views_layout_check
    CHECK (layout IN ('list', 'board', 'table', 'timeline', 'calendar'));
