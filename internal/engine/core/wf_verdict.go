package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/engine"
	"github.com/unkn0wn-root/resterm/internal/protocol/httpx"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	runfail "github.com/unkn0wn-root/resterm/internal/runx/fail"
)

// StepOutcome defaults to StepFailed so an unset result can't pass.
type StepOutcome int

const (
	StepFailed StepOutcome = iota
	StepPassed
	StepSkipped
	StepCanceled
)

// StepVerdict tells the UI and CLI how the step ended and why.
type StepVerdict struct {
	Outcome StepOutcome
	Status  string
	Message string
}

const requestFailed = "request failed"

func judgeStep(want restfile.WorkflowExpect, res engine.RequestResult) StepVerdict {
	if res.Skipped {
		return StepVerdict{Outcome: StepSkipped, Message: strings.TrimSpace(res.SkipReason)}
	}
	if res.Err != nil {
		msg := cmp.Or(res.Err.Error(), requestFailed)
		v := StepVerdict{Status: msg, Message: msg}
		if errors.Is(res.Err, context.Canceled) {
			v.Outcome = StepCanceled
		}
		return v
	}

	var (
		status string
		code   int
	)
	switch {
	case res.Response != nil:
		status, code = res.Response.Status, res.Response.StatusCode
		if code >= http.StatusBadRequest && !want.HasStatus() {
			return StepVerdict{Status: status, Message: fmt.Sprintf("unexpected status code %d", code)}
		}
	case res.GRPC != nil:
		status, code = res.GRPC.StatusCode.String(), int(res.GRPC.StatusCode)
	case res.Stream == nil && len(res.Transcript) == 0:
		return StepVerdict{Message: requestFailed}
	case want.HasStatus():
		return StepVerdict{Message: "expected a response status"}
	}

	if err := checkResult(res); err != nil {
		return StepVerdict{Status: status, Message: err.Error()}
	}
	if err := checkExpect(want, status, code); err != nil {
		return StepVerdict{Status: status, Message: err.Error()}
	}
	return StepVerdict{Outcome: StepPassed, Status: status}
}

func checkResult(res engine.RequestResult) error {
	if res.ScriptErr != nil {
		return res.ScriptErr
	}
	if err := res.Stream.Failure(); err != nil {
		return err
	}
	for _, t := range res.Tests {
		switch {
		case t.Passed:
		case strings.TrimSpace(t.Message) != "":
			return errors.New(t.Message)
		default:
			return fmt.Errorf("test failed: %s", t.Name)
		}
	}
	if f, ok := TraceFailure(res.Response); ok {
		return errors.New(f.Message)
	}
	return nil
}

// TraceFailure reports the first @trace limit exceeded by resp.
func TraceFailure(resp *httpx.Response) (runfail.Failure, bool) {
	if resp == nil || resp.TraceReport == nil {
		return runfail.Failure{}, false
	}
	breaches := resp.TraceReport.BudgetReport.Breaches
	if len(breaches) == 0 {
		return runfail.Failure{}, false
	}
	b := breaches[0]
	return runfail.TraceBudget(runfail.TraceBudgetBreachMessage(string(b.Kind), b.Limit, b.Actual, b.Over)), true
}

func checkExpect(want restfile.WorkflowExpect, status string, code int) error {
	status = strings.TrimSpace(status)
	if want.Status != "" && !strings.EqualFold(want.Status, status) {
		return fmt.Errorf("expected status %s, got %s", want.Status, status)
	}
	if len(want.StatusCodes) > 0 && !slices.Contains(want.StatusCodes, code) {
		codes := make([]string, len(want.StatusCodes))
		for i, c := range want.StatusCodes {
			codes[i] = strconv.Itoa(c)
		}
		return fmt.Errorf("expected status code %s, got %d", strings.Join(codes, " or "), code)
	}
	return nil
}
