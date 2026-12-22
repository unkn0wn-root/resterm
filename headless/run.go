package headless

import (
	"context"

	"github.com/unkn0wn-root/resterm/internal/runner"
)

// Run executes a request or workflow file and returns a stable public report.
// Use Run for one-shot execution when you do not need to reuse a prepared plan.
// If only saving fails, Run returns the report together with the error.
func Run(ctx context.Context, opt Options) (*Report, error) {
	if ctx == nil {
		return nil, UsageError{err: ErrNilContext}
	}
	pl, err := Build(opt)
	if err != nil {
		return nil, err
	}
	return RunPlan(ctx, pl)
}

// RunPlan executes a prepared plan and returns a stable public report.
// Use RunPlan with Build when you want to prepare once and execute the same
// validated plan multiple times.
// If only saving fails, RunPlan returns the report together with the error.
func RunPlan(ctx context.Context, pl Plan) (*Report, error) {
	if ctx == nil {
		return nil, UsageError{err: ErrNilContext}
	}
	if pl.pl == nil {
		return nil, UsageError{err: ErrInvalidPlan}
	}
	rep, err := runner.RunPlan(ctx, pl.pl)
	if err != nil && rep == nil {
		return nil, wrapUsage(err)
	}
	return reportFromRunner(rep), err
}
