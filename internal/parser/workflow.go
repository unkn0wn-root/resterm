package parser

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"strings"
	"unicode"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
)

var workflowFailureAliases = map[string]restfile.WorkflowFailureMode{
	string(restfile.WorkflowOnFailureStop): restfile.WorkflowOnFailureStop,
	"fail":                                 restfile.WorkflowOnFailureStop,
	"abort":                                restfile.WorkflowOnFailureStop,
	string(restfile.WorkflowOnFailureContinue): restfile.WorkflowOnFailureContinue,
	"skip": restfile.WorkflowOnFailureContinue,
}

type workflowSwitchBuilder struct {
	expr  string
	cases []restfile.WorkflowSwitchCase
	def   *restfile.WorkflowSwitchCase
	line  int
}

type workflowIfBuilder struct {
	then  restfile.WorkflowIfBranch
	elifs []restfile.WorkflowIfBranch
	els   *restfile.WorkflowIfBranch
	line  int
}

type workflowBuilder struct {
	start    int
	end      int
	wf       restfile.Workflow
	pendWhen *restfile.ConditionSpec
	pendEach *restfile.ForEachSpec
	sw       *workflowSwitchBuilder
	ifb      *workflowIfBuilder
}

func newWorkflowBuilder(line int, name string) *workflowBuilder {
	return &workflowBuilder{
		start: line,
		end:   line,
		wf: restfile.Workflow{
			Name:             strings.TrimSpace(name),
			Tags:             []string{},
			DefaultOnFailure: restfile.WorkflowOnFailureStop,
		},
	}
}

func (b *workflowBuilder) touch(line int) {
	if line > b.end {
		b.end = line
	}
}

// Keep recognized aliases out of the unconsumed options exposed to tooling.
func (b *workflowBuilder) applyOptions(opts directive.Options) error {
	if opts.Len() == 0 {
		return nil
	}
	hasFailureMode := opts.Has("on-failure") && !opts.Bare("on-failure") ||
		opts.Has("onfailure") && !opts.Bare("onfailure")
	val, _ := opts.PopAny("on-failure", "onfailure")
	var modeErr error
	if hasFailureMode {
		if mode, ok := parseWorkflowFailureMode(val); ok {
			b.wf.DefaultOnFailure = mode
		} else {
			modeErr = workflowFailureModeError(directive.Workflow)
		}
	}
	err := errors.Join(opts.Conflicts(directive.Workflow), opts.Missing(directive.Workflow), modeErr)
	if opts.Len() == 0 {
		return err
	}
	if b.wf.Options == nil {
		b.wf.Options = make(map[string]string, opts.Len())
	}
	opts.CopyTo(b.wf.Options)
	return err
}

func (b *workflowBuilder) handleDirective(d parsedDirective) (bool, error) {
	call, line := d.Call, d.lines.Start
	if !isWorkflowDirective(call.Name) {
		return false, nil
	}
	if err := b.flushOpen(call.Name, line); err != nil {
		return true, err
	}
	if call.Name == directive.Run {
		return true, b.addRun(d)
	}
	if handled, err := b.handleWorkflowMeta(call.Name, call.Args, line); handled {
		return true, err
	}
	if handled, err := b.handleWorkflowCondition(call, line); handled {
		return true, err
	}
	if handled, err := b.handleWorkflowSwitch(call.Name, call.Args, line); handled {
		return true, err
	}
	if handled, err := b.handleWorkflowIf(call.Name, call.Args, line); handled {
		return true, err
	}
	return false, nil
}

func isWorkflowDirective(name directive.Name) bool {
	switch name {
	case directive.Description,
		directive.Tag,
		directive.Run,
		directive.When,
		directive.ForEach,
		directive.Switch,
		directive.Case,
		directive.Default,
		directive.If,
		directive.Elif,
		directive.Else:
		return true
	default:
		return false
	}
}

func (b *workflowBuilder) flushOpen(name directive.Name, line int) error {
	if b.sw != nil && name != directive.Case && name != directive.Default ||
		b.ifb != nil && name != directive.Elif && name != directive.Else {
		_, err := b.flushFlow(line)
		return err
	}
	return nil
}

func (b *workflowBuilder) handleWorkflowMeta(
	name directive.Name,
	rest string,
	line int,
) (bool, error) {
	switch name {
	case directive.Description:
		if rest == "" {
			return true, nil
		}
		b.wf.Description = appendDesc(b.wf.Description, rest)
		b.touch(line)
		return true, nil
	case directive.Tag:
		tags := parseTagList(rest)
		if len(tags) == 0 {
			return true, nil
		}
		b.wf.Tags = appendTagsFold(b.wf.Tags, tags)
		b.touch(line)
		return true, nil
	default:
		return false, nil
	}
}

func (b *workflowBuilder) handleWorkflowCondition(
	call directive.Call,
	line int,
) (bool, error) {
	switch call.Name {
	case directive.When:
		if w := b.pendWhen; w != nil {
			return true, fmt.Errorf(
				"next step already has %s on line %d. A step takes one @when or @skip-if",
				w.Directive().Tag(),
				w.Line,
			)
		}
		spec, err := parseConditionSpec(
			call.Args,
			line,
			call.Spelling == directive.SkipIf,
		)
		if err != nil {
			return true, err
		}
		b.pendWhen = spec
		b.touch(line)
		return true, nil
	case directive.ForEach:
		if e := b.pendEach; e != nil {
			return true, fmt.Errorf("next step already has @for-each on line %d. A step takes one @for-each", e.Line)
		}
		spec, err := parseForEachSpec(call.Args, line)
		if err != nil {
			return true, err
		}
		b.pendEach = spec
		b.touch(line)
		return true, nil
	default:
		return false, nil
	}
}

func (b *workflowBuilder) handleWorkflowSwitch(
	name directive.Name,
	rest string,
	line int,
) (bool, error) {
	switch name {
	case directive.Switch:
		if _, err := b.requireNoPending(); err != nil {
			return true, err
		}
		if _, err := b.flushFlow(line); err != nil {
			return true, err
		}
		expr := strings.TrimSpace(rest)
		if expr == "" {
			return true, errors.New("@switch expression missing")
		}
		b.sw = &workflowSwitchBuilder{expr: expr, line: line}
		b.touch(line)
		return true, nil
	case directive.Case:
		if b.sw == nil {
			return true, errors.New("@case without @switch")
		}
		if err := b.sw.addCase(rest, line); err != nil {
			return true, err
		}
		b.touch(line)
		return true, nil
	case directive.Default:
		if b.sw == nil {
			return true, errors.New("@default without @switch")
		}
		if err := b.sw.addDefault(rest, line); err != nil {
			return true, err
		}
		b.touch(line)
		return true, nil
	default:
		return false, nil
	}
}

func (b *workflowBuilder) handleWorkflowIf(
	name directive.Name,
	rest string,
	line int,
) (bool, error) {
	switch name {
	case directive.If:
		if _, err := b.requireNoPending(); err != nil {
			return true, err
		}
		if _, err := b.flushFlow(line); err != nil {
			return true, err
		}
		cond, run, fail, err := parseExprRun(directive.If, rest, "@if expression missing")
		if fatalErr(err) {
			return true, err
		}
		b.ifb = &workflowIfBuilder{
			then: restfile.WorkflowIfBranch{Cond: cond, Run: run, Fail: fail, Line: line},
			line: line,
		}
		b.touch(line)
		return true, err
	case directive.Elif:
		if b.ifb == nil {
			return true, errors.New("@elif without @if")
		}
		if b.ifb.els != nil {
			return true, errors.New("@elif must come before @else")
		}
		cond, run, fail, err := parseExprRun(directive.Elif, rest, "@elif expression missing")
		if fatalErr(err) {
			return true, err
		}
		b.ifb.elifs = append(
			b.ifb.elifs,
			restfile.WorkflowIfBranch{Cond: cond, Run: run, Fail: fail, Line: line},
		)
		b.touch(line)
		return true, err
	case directive.Else:
		if b.ifb == nil {
			return true, errors.New("@else without @if")
		}
		if b.ifb.els != nil {
			return true, errors.New("@else already defined")
		}
		run, fail, err := parseWorkflowRunOptions(name, rest)
		if fatalErr(err) {
			return true, err
		}
		b.ifb.els = &restfile.WorkflowIfBranch{Run: run, Fail: fail, Line: line}
		b.touch(line)
		return true, err
	default:
		return false, nil
	}
}

// Both report the line of the directive left unfinished.
func (b *workflowBuilder) requireNoPending() (int, error) {
	if w := b.pendWhen; w != nil {
		return w.Line, fmt.Errorf("%s must be followed by @step", w.Directive().Tag())
	}
	if b.pendEach != nil {
		return b.pendEach.Line, errors.New("@for-each must be followed by @step")
	}
	return 0, nil
}

func (b *workflowBuilder) flushFlow(line int) (int, error) {
	if b.sw != nil {
		if len(b.sw.cases) == 0 && b.sw.def == nil {
			return b.sw.line, errors.New("@switch requires at least one @case or @default")
		}
		step := restfile.WorkflowStep{
			Kind: restfile.WorkflowStepKindSwitch,
			Switch: &restfile.WorkflowSwitch{
				Expr:    b.sw.expr,
				Cases:   b.sw.cases,
				Default: b.sw.def,
				Line:    b.sw.line,
			},
			Line:      b.sw.line,
			OnFailure: b.wf.DefaultOnFailure,
		}
		b.wf.Steps = append(b.wf.Steps, step)
		b.sw = nil
		b.touch(line)
	}
	if b.ifb != nil {
		step := restfile.WorkflowStep{
			Kind: restfile.WorkflowStepKindIf,
			If: &restfile.WorkflowIf{
				Cond:  b.ifb.then.Cond,
				Then:  b.ifb.then,
				Elifs: b.ifb.elifs,
				Else:  b.ifb.els,
				Line:  b.ifb.line,
			},
			Line:      b.ifb.line,
			OnFailure: b.wf.DefaultOnFailure,
		}
		b.wf.Steps = append(b.wf.Steps, step)
		b.ifb = nil
		b.touch(line)
	}
	return 0, nil
}

func (sw *workflowSwitchBuilder) addCase(rest string, line int) error {
	expr, run, fail, err := parseExprRun(directive.Case, rest, "@case expression missing")
	if fatalErr(err) {
		return err
	}
	sw.cases = append(
		sw.cases,
		restfile.WorkflowSwitchCase{Expr: expr, Run: run, Fail: fail, Line: line},
	)
	return err
}

func (sw *workflowSwitchBuilder) addDefault(rest string, line int) error {
	if sw.def != nil {
		return errors.New("@default already defined")
	}
	run, fail, err := parseWorkflowRunOptions(directive.Default, rest)
	if fatalErr(err) {
		return err
	}
	sw.def = &restfile.WorkflowSwitchCase{Run: run, Fail: fail, Line: line}
	return err
}

func parseExprRun(name directive.Name, rest, miss string) (expr, run, fail string, err error) {
	expr, tail := cutBranch(rest)
	if expr == "" {
		return "", "", "", errors.New(miss)
	}
	run, fail, err = parseWorkflowRunOptions(name, tail)
	return expr, run, fail, err
}

// cutBranch ignores options inside strings, comments, and nested groups.
// It slices the original text so quoted option values keep their spacing.
func cutBranch(rest string) (expr, opts string) {
	mask := rts.Mask(rest)
	for _, f := range directive.FieldSpans(mask) {
		if f.Op == directive.OpEq {
			return strings.TrimSpace(rest[:f.Start]), rest[f.Start:]
		}
	}
	return strings.TrimSpace(rest), ""
}

// A spaced option keeps the branch in place, so the workflow keeps its shape.
// Run or fail is reported missing only when the options parsed cleanly, since
// a spaced or bare option may be the one that looks missing. The workflow plan
// rejects a branch left with neither.
func parseWorkflowRunOptions(name directive.Name, raw string) (run, fail string, err error) {
	opts, err := directive.ParseOptions(name, raw)
	run, _ = opts.PopAny("run", "using")
	fail = opts.Pop("fail")
	left := opts.Unknown(name)
	if opts.Loose(name) != nil {
		// A bare word is often the rest of a name, as in run=Get User.
		left = fmt.Errorf("%w. Use quotes around a value that has spaces", left)
	}
	err = errors.Join(err, opts.Missing(name))
	switch {
	case run == "" && fail == "" && errors.Join(err, left) == nil:
		err = errors.New("missing a run= or fail= option")
	case run != "" && fail != "":
		err = errors.Join(err, errors.New("cannot combine run and fail"))
	}
	err = errors.Join(err, opts.Conflicts(name))
	if fatalErr(err) {
		return "", "", err
	}
	return run, fail, errors.Join(err, left)
}

func (b *workflowBuilder) addStep(line int, rest string) error {
	if _, err := b.flushFlow(line); err != nil {
		return err
	}
	name, opts, err := parseStepSpec(rest)
	if fatalErr(err) {
		return err
	}
	use, _ := opts.PopAny("using", "run")
	if use == "" && err == nil && !opts.Bare("using") && !opts.Bare("run") {
		return errors.New("@step missing using request")
	}
	step := restfile.WorkflowStep{
		Kind:      restfile.WorkflowStepKindRequest,
		Name:      name,
		Using:     use,
		OnFailure: b.wf.DefaultOnFailure,
		Line:      line,
	}
	var modeErr error
	if val, ok := opts.Lookup("on-failure"); ok {
		if mode, ok := parseWorkflowFailureMode(val); ok {
			step.OnFailure = mode
		} else {
			modeErr = workflowFailureModeError(directive.Step)
		}
	}
	opts.Pop("on-failure")
	// A step with a bad expect option is still added so the workflow keeps
	// its shape. The error is reported next to it.
	optErr := applyStepOpts(&step, opts)
	expErr := errors.Join(err, modeErr, opts.Conflicts(directive.Step), optErr, opts.Missing(directive.Step))
	b.applyPending(&step)
	b.wf.Steps = append(b.wf.Steps, step)
	b.touch(line)
	return expErr
}

// Use name= only when the step has no leading alias.
func parseStepSpec(rest string) (string, directive.Options, error) {
	if strings.TrimSpace(rest) == "" {
		return "", directive.Options{}, errors.New("@step missing content")
	}
	name, tail := directive.CutName(rest)
	opts, err := directive.ParseOptions(directive.Step, tail)
	if fatalErr(err) {
		// Prefer the quoting hint for repeated commas in "200 , 401 , 403".
		return "", directive.Options{}, cmp.Or(opts.Stray(directive.Step), err)
	}
	if nm := opts.Pop("name"); name == "" {
		name = nm
	}
	return name, opts, err
}

func applyStepOpts(step *restfile.WorkflowStep, opts directive.Options) error {
	if opts.Len() == 0 {
		return nil
	}
	var errs []error
	var badCodes bool
	var unknown []string
	var left map[string]string
	// Expectations and vars take values. Other options keep a bare key as true.
	raw := maps.Collect(opts.All())
	for _, key := range opts.Keys() {
		switch {
		case key == "expect.status" || key == "expect.statuscode":
			val, ok := opts.Lookup(key)
			if !ok {
				continue
			}
			switch key {
			case "expect.status":
				if strings.TrimSpace(val) == "" {
					errs = append(errs, errors.New("expect.status requires a value"))
					continue
				}
				step.Expect.Status = val
			case "expect.statuscode":
				if strings.TrimSpace(val) == "" {
					errs = append(errs, errors.New("expect.statuscode requires a value"))
					continue
				}
				codes, err := parseStatusCodes(val)
				if err != nil {
					badCodes = true
					errs = append(errs, err)
					continue
				}
				step.Expect.StatusCodes = codes
			}
		case strings.HasPrefix(key, "expect."):
			unknown = append(unknown, key)
		case strings.HasPrefix(key, "vars."):
			val, ok := opts.Lookup(key)
			if !ok {
				continue
			}
			key = strings.TrimSpace(key)
			if key == "" {
				continue
			}
			if step.Vars == nil {
				step.Vars = make(map[string]string)
			}
			step.Vars[key] = val
		default:
			if left == nil {
				left = make(map[string]string)
			}
			left[key] = raw[key]
		}
	}
	if len(left) > 0 {
		step.Options = left
	}
	if err := directive.UnknownOption(directive.Step, unknown...); err != nil {
		errs = append(errs, fmt.Errorf("%w. Use expect.status or expect.statuscode", err))
	}
	// Avoid a second error for "401" in an unquoted list like 200, 401.
	if !badCodes {
		errs = append(errs, opts.Stray(directive.Step))
	}
	return errors.Join(errs...)
}

func (b *workflowBuilder) applyPending(step *restfile.WorkflowStep) {
	if b.pendWhen != nil {
		step.When = b.pendWhen
		b.pendWhen = nil
	}
	if b.pendEach != nil {
		step.Kind = restfile.WorkflowStepKindForEach
		step.ForEach = &restfile.WorkflowForEach{
			Expr: b.pendEach.Expression,
			Var:  b.pendEach.Var,
			Line: b.pendEach.Line,
		}
		b.pendEach = nil
	}
}

func parseWorkflowFailureMode(value string) (restfile.WorkflowFailureMode, bool) {
	s := strings.TrimSpace(strings.ToLower(value))
	if s == "" {
		return "", false
	}
	mode, ok := workflowFailureAliases[s]
	return mode, ok
}

func workflowFailureModeError(name directive.Name) error {
	return fmt.Errorf("%s on-failure must be stop or continue", name.Tag())
}

// directive.SplitCSV would silently drop the empty item in "200,,201".
func parseStatusCodes(raw string) ([]int, error) {
	var codes []int
	for item := range strings.SplitSeq(raw, ",") {
		n, err := directive.ParseNonNegativeInt(item)
		if err != nil {
			return nil, fmt.Errorf(
				`expect.statuscode must be a non-negative integer or a list such as 200,201 or "200, 201", got %q`,
				raw,
			)
		}
		codes = append(codes, n)
	}
	return codes, nil
}

func parseTagList(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.FieldsFunc(text, func(r rune) bool {
		return unicode.IsSpace(r) || r == ','
	})
	var tags []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			tags = append(tags, part)
		}
	}
	return tags
}

func (b *workflowBuilder) build(line int) restfile.Workflow {
	if line > 0 {
		b.touch(line)
	}
	b.wf.LineRange = restfile.LineRange{Start: b.start, End: b.end}
	if b.wf.LineRange.End < b.wf.LineRange.Start {
		b.wf.LineRange.End = b.wf.LineRange.Start
	}
	return b.wf
}
