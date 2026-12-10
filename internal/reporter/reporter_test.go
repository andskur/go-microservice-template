package reporter

import (
	"context"
	"errors"
	"testing"
)

func TestOrNop(t *testing.T) {
	if _, ok := OrNop(nil).(Nop); !ok {
		t.Fatalf("expected Nop for nil reporter")
	}

	r := Nop{}
	if OrNop(r) != r {
		t.Fatalf("expected the given reporter to be returned")
	}

	// Nop must be safe to call.
	OrNop(nil).CaptureException(context.Background(), errors.New("x"))
	OrNop(nil).Recover(context.Background(), "boom")
}

func TestScope(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		wantUser string
		wantTags int
	}{
		{name: "without scope", ctx: context.Background(), wantUser: "", wantTags: 0},
		{name: "with scope", ctx: WithScope(context.Background()), wantUser: "user-1", wantTags: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Enrich a derived context: the scope is shared by pointer.
			type k struct{}
			inner := context.WithValue(tt.ctx, k{}, "v")
			SetUserID(inner, "user-1")
			SetTag(inner, "transport", "http")

			s := ScopeFrom(tt.ctx)
			if got := s.UserID(); got != tt.wantUser {
				t.Fatalf("UserID = %q, want %q", got, tt.wantUser)
			}
			if got := len(s.Tags()); got != tt.wantTags {
				t.Fatalf("len(Tags) = %d, want %d", got, tt.wantTags)
			}
		})
	}
}
