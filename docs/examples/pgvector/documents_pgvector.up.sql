-- pgvector example migration (opt-in; NOT part of db/migrations).
-- Copy it into db/migrations with your service's next sequence number, see README.md.
--
-- The `vector` extension must already exist in the database: create it in the
-- infrastructure / database bootstrap step with a privileged role
-- (CREATE EXTENSION IF NOT EXISTS vector;). Service logins usually own only
-- their own database and may not create extensions, so this migration only
-- checks that the extension is installed and fails with a clear message if not.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector') THEN
        RAISE EXCEPTION 'pgvector extension is not installed in this database; '
            'run CREATE EXTENSION vector as a privileged role first';
    END IF;
END
$$;

CREATE TABLE IF NOT EXISTS documents
(
    uuid       uuid        NOT NULL
        CONSTRAINT document_uuid_pkey PRIMARY KEY,
    content    text        NOT NULL,
    -- Dimension must match DocumentEmbeddingDims in the Go model.
    embedding  vector(3)   NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Approximate nearest-neighbor index for cosine distance (<=>).
CREATE INDEX IF NOT EXISTS document_embedding_idx
    ON documents USING hnsw (embedding vector_cosine_ops);

-- update_updated_at_column() comes from 000001_initial_migration.
CREATE TRIGGER update_document_updated_at
    BEFORE UPDATE
    ON documents
    FOR EACH ROW
EXECUTE PROCEDURE update_updated_at_column();
