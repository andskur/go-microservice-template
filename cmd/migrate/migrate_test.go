package migrate

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

type fakeMigrator struct {
	err     error
	calls   []string
	version uint
	ok      bool
	dirty   bool
	closed  bool
}

func (f *fakeMigrator) Up() error { f.calls = append(f.calls, "up"); return f.err }
func (f *fakeMigrator) Down(n int) error {
	f.calls = append(f.calls, "down "+strings.Repeat("x", n))
	return f.err
}
func (f *fakeMigrator) Force(v int) error {
	f.calls = append(f.calls, "force")
	f.version = uint(v)
	return f.err
}
func (f *fakeMigrator) Version() (uint, bool, bool, error) { return f.version, f.dirty, f.ok, nil }
func (f *fakeMigrator) GracefulStop()                      {}
func (f *fakeMigrator) Close() error                       { f.closed = true; return nil }

// execute runs "migrate <args>" under a root command, as the service binary does.
func execute(t *testing.T, f *fakeMigrator, args ...string) (string, error) {
	t.Helper()
	root := &cobra.Command{Use: "service"}
	root.AddCommand(newCmd(func() (migrator, error) { return f, nil }))
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(append([]string{"migrate"}, args...))
	err := root.Execute()
	return out.String(), err
}

func TestMigrateUp(t *testing.T) {
	f := &fakeMigrator{version: 3, ok: true}
	out, err := execute(t, f, "up")
	if err != nil {
		t.Fatalf("up: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "up" || !f.closed {
		t.Fatalf("calls = %v closed = %v", f.calls, f.closed)
	}
	if strings.TrimSpace(out) != "3" {
		t.Fatalf("output = %q, want 3", out)
	}
}

func TestMigrateDown(t *testing.T) {
	f := &fakeMigrator{version: 1, ok: true}
	if _, err := execute(t, f, "down", "2"); err != nil {
		t.Fatalf("down 2: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "down xx" {
		t.Fatalf("calls = %v, want [down xx]", f.calls)
	}

	for _, args := range [][]string{{"down"}, {"down", "0"}, {"down", "-1"}, {"down", "all"}} {
		f := &fakeMigrator{}
		if _, err := execute(t, f, args...); err == nil {
			t.Errorf("%v: expected an error", args)
		}
		if len(f.calls) != 0 {
			t.Errorf("%v: migrator called: %v", args, f.calls)
		}
	}
}

func TestMigrateVersion(t *testing.T) {
	out, err := execute(t, &fakeMigrator{}, "version")
	if err != nil || !strings.Contains(out, "no migrations applied") {
		t.Fatalf("empty db: out=%q err=%v", out, err)
	}

	out, err = execute(t, &fakeMigrator{version: 2, ok: true, dirty: true}, "version")
	if err == nil || !strings.Contains(out, "2 (dirty)") {
		t.Fatalf("dirty db: out=%q err=%v", out, err)
	}
}

func TestMigrateForce(t *testing.T) {
	f := &fakeMigrator{ok: true}
	out, err := execute(t, f, "force", "2")
	if err != nil || strings.TrimSpace(out) != "2" {
		t.Fatalf("force 2: out=%q err=%v", out, err)
	}
	if _, err := execute(t, &fakeMigrator{}, "force", "x"); err == nil {
		t.Fatal("force x: expected an error")
	}
}

func TestMigrateRequiresSubcommand(t *testing.T) {
	for _, args := range [][]string{{}, {"upp"}, {"Up"}} {
		f := &fakeMigrator{}
		if _, err := execute(t, f, args...); err == nil {
			t.Errorf("migrate %v: expected an error, not help with exit 0", args)
		}
		if len(f.calls) != 0 {
			t.Errorf("migrate %v: migrator called: %v", args, f.calls)
		}
	}
}

func TestMigrateForceMinusOne(t *testing.T) {
	f := &fakeMigrator{}
	if _, err := execute(t, f, "force", "--", "-1"); err != nil {
		t.Fatalf("force -- -1: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0] != "force" {
		t.Fatalf("calls = %v, want [force]", f.calls)
	}
}

func TestMigrateErrors(t *testing.T) {
	f := &fakeMigrator{err: errors.New("boom")}
	if _, err := execute(t, f, "up"); err == nil || !f.closed {
		t.Fatalf("up error not returned (err=%v) or migrator not closed", err)
	}

	cmd := newCmd(func() (migrator, error) { return nil, errors.New("no db") })
	cmd.SetArgs([]string{"up"})
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&bytes.Buffer{})
	if err := cmd.Execute(); err == nil {
		t.Fatal("open error not returned")
	}
}
