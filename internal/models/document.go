package models

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pgvector/pgvector-go"
	"github.com/uptrace/bun"
)

// DocumentEmbeddingDims is the dimension of the example embedding column
// (`vector(3)` in migration 000004). Real models use e.g. 384, 768 or 1536.
const DocumentEmbeddingDims = 3

// Document is an optional example model showing a pgvector column with Bun.
// The backing table only exists when the pgvector extension is available
// (see db/migrations/000004_documents_pgvector_example.up.sql); nothing in the
// template depends on it, so delete it if you do not need vector search.
//
//nolint:govet // field alignment kept for readability and conventional ordering
type Document struct {
	bun.BaseModel `bun:"table:documents,alias:d"`

	UUID      uuid.UUID       `bun:"uuid,pk,type:uuid"`
	Content   string          `bun:"content,notnull"`
	Embedding pgvector.Vector `bun:"embedding,type:vector(3)"`
	CreatedAt time.Time       `bun:"created_at,notnull,nullzero,default:current_timestamp"`
}

var _ bun.BeforeAppendModelHook = (*Document)(nil)

// BeforeAppendModel generates a UUIDv7 key and creation timestamp on INSERT.
func (d *Document) BeforeAppendModel(_ context.Context, query bun.Query) error {
	if _, ok := query.(*bun.InsertQuery); !ok {
		return nil
	}

	if d.UUID == uuid.Nil {
		newUUID, err := uuid.NewV7()
		if err != nil {
			return fmt.Errorf("generate UUID: %w", err)
		}
		d.UUID = newUUID
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}

	return nil
}
