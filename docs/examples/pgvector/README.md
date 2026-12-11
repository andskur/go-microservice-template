# pgvector example (opt-in)

This folder shows how to store and query embeddings with
[pgvector](https://github.com/pgvector/pgvector) and Bun. It is **not** wired into the
template: nothing here is in `db/migrations`, `internal/models` or `go.mod`, so services
generated from the template get no `documents` table, no `vector` extension and no
`pgvector-go` dependency unless they copy it in.

Files:

- `documents_pgvector.up.sql` / `documents_pgvector.down.sql` - example migration:
  `documents` table with `embedding vector(3)`, an HNSW index (cosine distance) and the
  `updated_at` trigger.
- The Go model and a query example are below.

## 1. Install the extension outside the service migrations

`CREATE EXTENSION` usually needs a privileged role. Service logins should only own their
own database, so the extension belongs in the infrastructure / database bootstrap step
(Terraform, the managed Postgres console, an init script), not in the service's migrations:

```sql
-- as a privileged role, once per database
CREATE EXTENSION IF NOT EXISTS vector;
```

The example migration only checks `pg_extension` and fails with a clear error when the
extension is missing, so it never tries to create it as the service login.

For local development, `docker-compose.yml` runs `pgvector/pgvector:0.8.1-pg16` (plain
PostgreSQL 16 plus the extension files). Its `dev` user is a superuser, so run the
`CREATE EXTENSION` above with `psql` once.

## 2. Copy the migration

Give it your service's next sequence number (check `db/migrations` for the last one):

```bash
cp docs/examples/pgvector/documents_pgvector.up.sql   db/migrations/000004_documents.up.sql
cp docs/examples/pgvector/documents_pgvector.down.sql db/migrations/000004_documents.down.sql
```

Change `vector(3)` to the dimension of your embedding model (e.g. 384, 768, 1536).

Then delete `TestNoPgvectorByDefault` in `internal/dbmigrate/dbmigrate_test.go`: it guards
the template's opt-out, and the copied migration mentions `CREATE EXTENSION vector` in its
error text, so the test would fail.

## 3. Add the model

```bash
go get github.com/pgvector/pgvector-go@v0.4.1
```

`internal/models/document.go`:

```go
package models

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/uptrace/bun"
)

// DocumentEmbeddingDims is the embedding dimension; keep it equal to vector(N) in the migration.
const DocumentEmbeddingDims = 3

// Document stores a text and its embedding.
//
//nolint:govet // field alignment kept for readability and conventional ordering
type Document struct {
	bun.BaseModel `bun:"table:documents,alias:d"`

	UUID      uuid.UUID       `bun:"uuid,pk,type:uuid"`
	Content   string          `bun:"content,notnull"`
	Embedding pgvector.Vector `bun:"embedding,notnull"` // column type comes from the migration
	CreatedAt time.Time       `bun:"created_at,notnull,nullzero,default:current_timestamp"`
	UpdatedAt time.Time       `bun:"updated_at,notnull,nullzero,default:current_timestamp"`
}

var _ bun.BeforeAppendModelHook = (*Document)(nil)

// Validate checks the content and the embedding dimension.
func (d *Document) Validate() error {
	if d.Content == "" {
		return newValidationError("content", "is required")
	}
	if n := len(d.Embedding.Slice()); n != DocumentEmbeddingDims {
		return newValidationError("embedding", fmt.Sprintf("must have %d dimensions, got %d", DocumentEmbeddingDims, n))
	}
	return nil
}

// BeforeAppendModel sets the UUIDv7 key and timestamps on INSERT and UpdatedAt on UPDATE.
func (d *Document) BeforeAppendModel(_ context.Context, query bun.Query) error {
	now := time.Now().UTC()
	switch query.(type) {
	case *bun.InsertQuery:
		if d.UUID == uuid.Nil {
			id, err := uuid.NewV7()
			if err != nil {
				return fmt.Errorf("generate UUID: %w", err)
			}
			d.UUID = id
		}
		if d.CreatedAt.IsZero() {
			d.CreatedAt = now
		}
		if d.UpdatedAt.IsZero() {
			d.UpdatedAt = d.CreatedAt
		}
	case *bun.UpdateQuery:
		d.UpdatedAt = now // the updated_at trigger sets the column as well
	}
	return nil
}
```

## 4. Query nearest neighbours

```go
var nearest []models.Document
err := db.NewSelect().Model(&nearest).
	OrderExpr("embedding <=> ?", pgvector.NewVector(queryEmbedding)). // cosine distance, uses the HNSW index
	Limit(5).
	Scan(ctx)
```

`<->` is L2 distance and `<#>` negative inner product; build the index with the matching
operator class (`vector_l2_ops`, `vector_ip_ops`) if you use them.
