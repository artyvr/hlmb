DROP VIEW IF EXISTS track_details;
ALTER TABLE tracks DROP COLUMN IF EXISTS metadata_override;
DROP INDEX IF EXISTS albums_identity_key;
