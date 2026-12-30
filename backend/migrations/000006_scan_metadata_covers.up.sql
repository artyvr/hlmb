-- Section 7 scanner/metadata/duplicates schema additions (non-rewriting, additive).
-- alt_title stores alternative/subtitle titles (TIT3, SUBTITLE, TIT1) and is also indexed via search_vector.
ALTER TABLE tracks ADD COLUMN IF NOT EXISTS alt_title TEXT NOT NULL DEFAULT '';

-- Partial index for duplicate detection by ISRC (ignores empty ISRC strings).
CREATE INDEX IF NOT EXISTS tracks_isrc_idx ON tracks (isrc) WHERE isrc <> '';
