-- Optional pgvector example (models.Document).
-- The table is only created when the pgvector extension is available on the
-- server (docker-compose uses the pgvector/pgvector image). On a plain
-- PostgreSQL server this migration is a no-op, so nobody is forced to use pgvector.
-- Delete this migration and internal/models/document.go if you do not need it.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        RAISE NOTICE 'pgvector extension not available; skipping documents example table';
        RETURN;
    END IF;

    CREATE EXTENSION IF NOT EXISTS vector;

    CREATE TABLE IF NOT EXISTS documents
    (
        uuid       uuid        NOT NULL
            CONSTRAINT document_uuid_pkey PRIMARY KEY,
        content    text        NOT NULL,
        embedding  vector(3),
        created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
    );

    -- Approximate nearest-neighbor index for cosine distance (<=>).
    CREATE INDEX IF NOT EXISTS document_embedding_idx
        ON documents USING hnsw (embedding vector_cosine_ops);
END
$$;
