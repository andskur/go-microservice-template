package internal

import (
	"fmt"

	"microservice-template/pkg/logger"
)

// ConfigureLogger applies the log.* settings to the shared logger.
// It runs right after configuration is loaded so every later log line
// (including module startup) uses the configured format and level.
func (app *App) ConfigureLogger() error {
	opts := logger.Options{
		Service: app.version.Service,
		Version: app.version.Tag,
	}
	if app.config.Log != nil {
		opts.Format = app.config.Log.Format
		opts.Level = app.config.Log.Level
	}
	if err := logger.Configure(opts); err != nil {
		return fmt.Errorf("configure logger: %w", err)
	}
	return nil
}
