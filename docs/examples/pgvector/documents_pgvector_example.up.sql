-- pgvector example (opt-in): backs models.Document.
-- Not applied by default. To use it, copy this file and the .down.sql file into
-- db/migrations under the next free number (see README.md in this directory).
--
-- CREATE EXTENSION needs a privileged role on most managed databases: when the
-- service login cannot create extensions, have an admin run the first statement
-- once and drop it from the migration.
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
