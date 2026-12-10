package models

import (
	"context"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/uptrace/bun"
)

// The hooks only inspect the query type, so typed nil pointers are enough
// to exercise them without a database connection.
var (
	insertQuery bun.Query = (*bun.InsertQuery)(nil)
	updateQuery bun.Query = (*bun.UpdateQuery)(nil)
	selectQuery bun.Query = (*bun.SelectQuery)(nil)
)

func TestUser_BeforeAppendModel_Insert(t *testing.T) {
	user := &User{Email: "a@example.com", Name: "A", Status: UserDeleted}

	if err := user.BeforeAppendModel(context.Background(), insertQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}

	if user.UUID == uuid.Nil {
		t.Fatal("expected UUID to be generated")
	}
	if v := user.UUID.Version(); v != uuid.V7 {
		t.Fatalf("UUID version = %d, want 7", v)
	}
	if user.StatusSQL != "deleted" {
		t.Fatalf("StatusSQL = %q, want deleted", user.StatusSQL)
	}
	if user.CreatedAt.IsZero() || !user.UpdatedAt.Equal(user.CreatedAt) {
		t.Fatalf("timestamps not set: created=%v updated=%v", user.CreatedAt, user.UpdatedAt)
	}
	if user.CreatedAt.Location() != time.UTC {
		t.Fatalf("CreatedAt location = %v, want UTC", user.CreatedAt.Location())
	}
}

func TestUser_BeforeAppendModel_InsertKeepsExistingValues(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	created := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	user := &User{UUID: id, CreatedAt: created, Status: UserActive}

	if err := user.BeforeAppendModel(context.Background(), insertQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}
	if user.UUID != id {
		t.Fatalf("UUID overwritten: %s", user.UUID)
	}
	if !user.CreatedAt.Equal(created) {
		t.Fatalf("CreatedAt overwritten: %v", user.CreatedAt)
	}
}

func TestUser_BeforeAppendModel_UUIDsAreTimeOrdered(t *testing.T) {
	first, second := &User{}, &User{}
	for _, u := range []*User{first, second} {
		if err := u.BeforeAppendModel(context.Background(), insertQuery); err != nil {
			t.Fatalf("BeforeAppendModel: %v", err)
		}
		// Keys from different milliseconds are strictly ordered by their timestamp prefix.
		time.Sleep(2 * time.Millisecond)
	}
	if first.UUID.String() >= second.UUID.String() {
		t.Fatalf("UUIDv7 keys not ordered: %s >= %s", first.UUID, second.UUID)
	}
}

func TestUser_BeforeAppendModel_Update(t *testing.T) {
	old := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	user := &User{Status: UserActive, UpdatedAt: old, StatusSQL: "stale"}

	if err := user.BeforeAppendModel(context.Background(), updateQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}
	if !user.UpdatedAt.After(old) {
		t.Fatalf("UpdatedAt not refreshed: %v", user.UpdatedAt)
	}
	if user.StatusSQL != "active" {
		t.Fatalf("StatusSQL = %q, want active", user.StatusSQL)
	}
	if user.UUID != uuid.Nil {
		t.Fatal("update must not generate a UUID")
	}
}

func TestUser_BeforeAppendModel_Select(t *testing.T) {
	user := &User{}
	if err := user.BeforeAppendModel(context.Background(), selectQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}
	if user.UUID != uuid.Nil || user.StatusSQL != "" || !user.CreatedAt.IsZero() {
		t.Fatalf("select must not modify the model: %+v", user)
	}
}

func TestUser_BeforeAppendModel_InvalidStatus(t *testing.T) {
	for _, query := range []bun.Query{insertQuery, updateQuery} {
		user := &User{Status: userStatusUnsupported}
		if err := user.BeforeAppendModel(context.Background(), query); err == nil {
			t.Fatalf("%T: expected error for invalid status", query)
		}
	}
}

func TestUser_AfterScanRow(t *testing.T) {
	tests := []struct {
		statusSQL string
		want      UserStatus
		wantErr   bool
	}{
		{statusSQL: "active", want: UserActive},
		{statusSQL: "deleted", want: UserDeleted},
		{statusSQL: "bogus", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.statusSQL, func(t *testing.T) {
			user := &User{StatusSQL: tt.statusSQL}
			err := user.AfterScanRow(context.Background())
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("AfterScanRow: %v", err)
			}
			if user.Status != tt.want {
				t.Fatalf("Status = %v, want %v", user.Status, tt.want)
			}
		})
	}
}

func TestDocument_BeforeAppendModel(t *testing.T) {
	doc := &Document{Content: "hello"}
	if err := doc.BeforeAppendModel(context.Background(), insertQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}
	if doc.UUID.Version() != uuid.V7 || doc.CreatedAt.IsZero() {
		t.Fatalf("insert hook did not populate fields: %+v", doc)
	}

	other := &Document{}
	if err := other.BeforeAppendModel(context.Background(), updateQuery); err != nil {
		t.Fatalf("BeforeAppendModel: %v", err)
	}
	if other.UUID != uuid.Nil {
		t.Fatal("update must not generate a UUID")
	}
}
