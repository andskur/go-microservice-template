// Package reportertest provides a recording reporter.ErrorReporter for tests.
package reportertest

import (
	"context"
	"sync"

	"microservice-template/internal/reporter"
)

// Report is a single captured error or recovered panic.
type Report struct {
	Err       error             // set by CaptureException
	Recovered any               // set by Recover
	Tags      map[string]string // scope tags at capture time
	UserID    string            // scope user ID at capture time
}

// Recorder records every report. Safe for concurrent use.
type Recorder struct {
	reports []Report
	mu      sync.Mutex
}

var _ reporter.ErrorReporter = (*Recorder)(nil)

// CaptureException implements reporter.ErrorReporter.
func (r *Recorder) CaptureException(ctx context.Context, err error) {
	r.add(ctx, Report{Err: err})
}

// Recover implements reporter.ErrorReporter.
func (r *Recorder) Recover(ctx context.Context, recovered any) {
	r.add(ctx, Report{Recovered: recovered})
}

// Reports returns a copy of the recorded reports.
func (r *Recorder) Reports() []Report {
	r.mu.Lock()
	defer r.mu.Unlock()

	out := make([]Report, len(r.reports))
	copy(out, r.reports)
	return out
}

func (r *Recorder) add(ctx context.Context, rep Report) {
	scope := reporter.ScopeFrom(ctx)
	rep.Tags = scope.Tags()
	rep.UserID = scope.UserID()

	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, rep)
}
