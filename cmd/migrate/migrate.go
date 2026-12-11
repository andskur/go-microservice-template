// Package migrate defines the CLI migrate command, which applies the SQL
// migrations embedded in the binary (db/migrations) to the configured database.
package migrate

import (
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/spf13/cobra"

	"microservice-template/internal"
	"microservice-template/internal/dbmigrate"
	"microservice-template/pkg/logger"
)

// migrator is the part of dbmigrate.Migrator the commands use (replaced in tests).
type migrator interface {
	Up() error
	Down(n int) error
	Force(version int) error
	Version() (version uint, dirty, ok bool, err error)
	GracefulStop()
	Close() error
}

// Cmd returns the "migrate" command with the up, down, version and force subcommands.
// It reads the same database.* config (file, env, flags) as the repository module.
func Cmd(app *internal.App) *cobra.Command {
	return newCmd(func() (migrator, error) {
		return dbmigrate.New(app.Config().Database)
	})
}

func newCmd(open func() (migrator, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Apply the embedded database migrations",
		Long: "Apply the SQL migrations embedded in the binary to the database configured by database.*\n" +
			"(DATABASE_HOST, DATABASE_USER, DATABASE_SSL_MODE, ...). database.enabled is not required.\n" +
			"Socket reads and writes use database.migrate_timeout, not read_timeout/write_timeout.",
		// Without a subcommand (or with a typo such as "upp") this must fail, not
		// print help and exit 0: a PreSync Job with wrong args would otherwise
		// succeed without migrating.
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return errors.New("a subcommand is required: up, down N, version, force V")
		},
	}

	cmd.AddCommand(
		&cobra.Command{
			Use:   "up",
			Short: "Apply all pending migrations",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return run(cmd, open, func(m migrator) error { return m.Up() })
			},
		},
		&cobra.Command{
			Use:   "down N",
			Short: "Roll back the last N migrations",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				n, err := strconv.Atoi(args[0])
				if err != nil || n < 1 {
					return fmt.Errorf("down: the step count must be a positive integer, got %q", args[0])
				}
				return run(cmd, open, func(m migrator) error { return m.Down(n) })
			},
		},
		&cobra.Command{
			Use:   "force VERSION",
			Short: "Set the version without running migrations (recover from a dirty state)",
			Long: "Set the version without running migrations (recover from a dirty state).\n" +
				"VERSION -1 means no migrations applied; pass it after --: migrate force -- -1",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				v, err := strconv.Atoi(args[0])
				if err != nil || v < -1 {
					return fmt.Errorf("force: the version must be an integer >= -1, got %q", args[0])
				}
				return run(cmd, open, func(m migrator) error { return m.Force(v) })
			},
		},
		&cobra.Command{
			Use:   "version",
			Short: "Print the current migration version",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				m, err := open()
				if err != nil {
					return err
				}
				defer closeMigrator(m)
				return printVersion(cmd, m)
			},
		},
	)

	return cmd
}

// run opens the migrator, runs fn (stopping gracefully on SIGINT/SIGTERM) and
// prints the resulting version.
func run(cmd *cobra.Command, open func() (migrator, error), fn func(migrator) error) (err error) {
	m, err := open()
	if err != nil {
		return err
	}
	defer closeMigrator(m)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sig)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-sig:
			logger.Log().Info("stopping after the current migration")
			m.GracefulStop()
		case <-done:
		}
	}()

	if err := fn(m); err != nil {
		return err
	}
	return printVersion(cmd, m)
}

func printVersion(cmd *cobra.Command, m migrator) error {
	version, dirty, ok, err := m.Version()
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	switch {
	case !ok:
		_, err = fmt.Fprintln(out, "no migrations applied")
	case dirty:
		_, err = fmt.Fprintf(out, "%d (dirty)\n", version)
	default:
		_, err = fmt.Fprintln(out, version)
	}
	if err == nil && dirty {
		err = errors.New("database is dirty: fix the failed migration, then run `migrate force VERSION`")
	}
	return err
}

func closeMigrator(m migrator) {
	if err := m.Close(); err != nil {
		logger.Log().Errorf("close migrator: %v", err)
	}
}
