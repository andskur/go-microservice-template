package repository

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/pgdialect"
	"github.com/uptrace/bun/driver/pgdriver"

	"microservice-template/internal/models"
)

// newOfflineDB returns a *bun.DB that renders SQL without connecting:
// sql.OpenDB is lazy and the tests only call String() on queries.
func newOfflineDB(t *testing.T) *bun.DB {
	t.Helper()
	db := bun.NewDB(sql.OpenDB(pgdriver.NewConnector()), pgdialect.New())
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestUserGetter_Get_RendersWhereClause(t *testing.T) {
	id := uuid.Must(uuid.FromString("01890a5d-ac96-774b-bcce-b302099a8057"))

	tests := []struct {
		user   *models.User
		name   string
		want   string
		getter UserGetter
	}{
		{
			name:   "uuid",
			getter: UserUUID,
			user:   &models.User{UUID: id},
			want:   `WHERE ("u"."uuid" = '01890a5d-ac96-774b-bcce-b302099a8057')`,
		},
		{
			name:   "email",
			getter: Email,
			user:   &models.User{Email: "o'neil@example.com"},
			want:   `WHERE ("u"."email" = 'o''neil@example.com')`,
		},
	}

	db := newOfflineDB(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := db.NewSelect().Model(tt.user)
			if err := tt.getter.Get(query, tt.user); err != nil {
				t.Fatalf("Get: %v", err)
			}

			sqlText := query.String()
			if !strings.HasPrefix(sqlText, `SELECT "u"."uuid", "u"."status", "u"."email"`) {
				t.Fatalf("unexpected select list: %s", sqlText)
			}
			if !strings.Contains(sqlText, `FROM "users" AS "u"`) {
				t.Fatalf("unexpected table: %s", sqlText)
			}
			if !strings.Contains(sqlText, tt.want) {
				t.Fatalf("query %q does not contain %q", sqlText, tt.want)
			}
		})
	}
}

func TestUserGetter_Get_Unsupported(t *testing.T) {
	db := newOfflineDB(t)
	user := &models.User{}
	if err := UserGetter(42).Get(db.NewSelect().Model(user), user); err == nil {
		t.Fatal("expected error for unsupported getter")
	}
}
