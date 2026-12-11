-- The vector extension is owned by the database bootstrap, not by this migration.
DROP TRIGGER IF EXISTS update_document_updated_at ON documents;
DROP TABLE IF EXISTS documents;
