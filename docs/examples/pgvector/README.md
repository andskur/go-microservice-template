# pgvector example (opt-in)

The template does not use pgvector by default: no migration in `db/migrations`
creates the `vector` extension or the `documents` table, so every environment
gets the same schema. This directory holds an example you can copy when a
service needs vector search.

What is here and in the code:

- `documents_pgvector_example.up.sql` / `.down.sql`: the `vector` extension, a
  `documents` table with `embedding vector(3)` and an HNSW cosine index.
- `internal/models/document.go`: `models.Document` with
  `Embedding pgvector.Vector bun:"embedding,type:vector(3)"`
  (`github.com/pgvector/pgvector-go`).
- `internal/repository/integration_test.go`: `TestIntegration_Documents_PgvectorExample`
  runs a nearest-neighbor query when the `documents` table exists and skips otherwise.

## Opting in

1. Copy the two SQL files into `db/migrations` with the next free version, for
   example:

   ```bash
   cp docs/examples/pgvector/documents_pgvector_example.up.sql   db/migrations/000004_documents.up.sql
   cp docs/examples/pgvector/documents_pgvector_example.down.sql db/migrations/000004_documents.down.sql
   ```

2. Change `vector(3)` (SQL and the model tag) and `models.DocumentEmbeddingDims`
   to your embedding size (e.g. 384, 768 or 1536).
3. The database needs pgvector. docker-compose uses `pgvector/pgvector:0.8.1-pg16`.
   On a managed database (e.g. Alibaba RDS PostgreSQL) `CREATE EXTENSION` usually
   needs a privileged account: if the service login only owns its own database,
   have an admin create the extension once and remove that line from the migration.
4. Delete `TestNoPgvectorByDefault` in `internal/dbmigrate/dbmigrate_test.go`;
   it guards the default (no pgvector) and fails once you opt in.

Query example:

```go
var doc models.Document
err := db.NewSelect().Model(&doc).
	OrderExpr("embedding <=> ?", pgvector.NewVector(q)).
	Limit(1).
	Scan(ctx)
```

If you do not need vector search, you can delete this directory,
`internal/models/document.go`, the pgvector test and the
`github.com/pgvector/pgvector-go` dependency (`go mod tidy`).
