package vars

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type countingProvider struct {
	label string
	vals  map[string]string
	seen  []string
}

func newCountingProvider(label string, vals map[string]string) *countingProvider {
	normalized := make(map[string]string, len(vals))
	for key, value := range vals {
		normalized[strings.ToLower(strings.TrimSpace(key))] = value
	}
	return &countingProvider{label: label, vals: normalized}
}

func (p *countingProvider) Resolve(name string) (string, bool) {
	p.seen = append(p.seen, strings.TrimSpace(name))
	value, ok := p.vals[strings.ToLower(strings.TrimSpace(name))]
	return value, ok
}

func (p *countingProvider) Label() string {
	return p.label
}

func TestExpandTemplatesStatic(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewMapProvider("const", map[string]string{
		"svc.http": "http://localhost:8080",
		"token":    "abc123",
	}))

	input := "{{svc.http}}/api?token={{token}}"
	expanded, err := resolver.ExpandTemplatesStatic(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	expected := "http://localhost:8080/api?token=abc123"
	if expanded != expected {
		t.Fatalf("expected %q, got %q", expected, expanded)
	}

	missing := "{{svc.http}}/api/{{missing}}"
	expandedMissing, err := resolver.ExpandTemplatesStatic(missing)
	if err == nil {
		t.Fatalf("expected error for missing variable")
	}
	if expandedMissing != "http://localhost:8080/api/{{missing}}" {
		t.Fatalf("unexpected expansion result %q", expandedMissing)
	}

	dynamicInput := "{{svc.http}}/{{ $timestamp }}"
	dynamicExpanded, err := resolver.ExpandTemplatesStatic(dynamicInput)
	if err == nil {
		t.Fatalf("expected error for undefined dynamic variable")
	}
	if dynamicExpanded != "http://localhost:8080/{{ $timestamp }}" {
		t.Fatalf("unexpected dynamic expansion %q", dynamicExpanded)
	}
}

func TestExpandTemplatesWithProviderLabel(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewMapProvider("env", map[string]string{
		"id": "123",
	}))

	expanded, err := resolver.ExpandTemplates("{{env.id}}")
	if err != nil {
		t.Fatalf("unexpected error expanding namespaced variable: %v", err)
	}
	if expanded != "123" {
		t.Fatalf("expected value 123, got %q", expanded)
	}
}

func TestResolveStopsAtFirstDirectMatchWithoutTrace(t *testing.T) {
	t.Parallel()

	first := newCountingProvider("env", map[string]string{"token": "env-token"})
	second := newCountingProvider("file", map[string]string{"token": "file-token"})
	resolver := NewResolver(first, second)

	out, ok, err := resolver.Resolve("token")
	if err != nil || !ok {
		t.Fatal("expected token to resolve")
	}
	if out != "env-token" {
		t.Fatalf("expected env-token, got %q", out)
	}
	if len(second.seen) != 0 {
		t.Fatalf("expected second provider to be skipped, got lookups %v", second.seen)
	}
}

func TestResolveStopsAtFirstPrefixedMatchWithoutTrace(t *testing.T) {
	t.Parallel()

	first := newCountingProvider("env", map[string]string{"token": "env-token"})
	second := newCountingProvider("env", map[string]string{"token": "file-token"})
	resolver := NewResolver(first, second)

	out, ok, err := resolver.Resolve("env.token")
	if err != nil || !ok {
		t.Fatal("expected namespaced token to resolve")
	}
	if out != "env-token" {
		t.Fatalf("expected env-token, got %q", out)
	}
	if got := second.seen; len(got) != 1 || got[0] != "env.token" {
		t.Fatalf("expected second provider to skip subject lookup, got %v", got)
	}
}

func TestDynamicGuidAlias(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	expanded, err := resolver.ExpandTemplates("{{ $guid }}")
	if err != nil {
		t.Fatalf("unexpected error expanding $guid: %v", err)
	}

	if expanded == "{{ $guid }}" {
		t.Fatalf("expected $guid to be expanded")
	}
	if len(expanded) != 36 {
		t.Fatalf("expected uuid-style length 36, got %d (%q)", len(expanded), expanded)
	}
}

func TestDynamicCanBeShadowedByProviders(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewMapProvider("const", map[string]string{
		"$timestamp": "shadowed",
	}))

	expanded, err := resolver.ExpandTemplates("{{ $timestamp }}")
	if err != nil {
		t.Fatalf("unexpected error expanding $timestamp: %v", err)
	}
	if expanded != "shadowed" {
		t.Fatalf("expected provider value, got %q", expanded)
	}
}

func TestDynamicHelpersCaseInsensitive(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	values := map[string]string{
		"{{$UUID}}":             "",
		"{{$Guid}}":             "",
		"{{$TIMESTAMPISO8601}}": "",
		"{{$timestampMS}}":      "",
		"{{$randomINT}}":        "",
	}

	for input := range values {
		out, err := resolver.ExpandTemplates(input)
		if err != nil {
			t.Fatalf("unexpected error for %s: %v", input, err)
		}
		if out == input {
			t.Fatalf("expected %s to expand, got %q", input, out)
		}
	}
}

// A name that no helper claims stays an ordinary variable, so it is reported
// as undefined instead of as a broken helper call.
func TestUnknownDollarNameIsUndefined(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	for _, input := range []string{"{{$unknown}}", "{{$my-custom-var + 1h}}", "{{$timestamp + missing}}"} {
		out, err := resolver.ExpandTemplates(input)
		if !errors.Is(err, ErrUndefinedVariable) {
			t.Fatalf("%s: expected undefined variable, got %v", input, err)
		}
		if out != input {
			t.Fatalf("%s: expected placeholder to stay literal, got %q", input, out)
		}
	}
}

// A recognised helper used the wrong way is a file error, not a missing
// variable, so the message names the helper.
func TestMisusedHelperReportsHelperError(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	_, err := resolver.ExpandTemplates("{{$uuid + 1s}}")
	if err == nil || errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("expected a helper error, got %v", err)
	}
	if !strings.Contains(err.Error(), "$uuid") {
		t.Fatalf("expected error to name the helper, got %v", err)
	}
}

func TestDynamicHelperArguments(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	out, err := resolver.ExpandTemplates(`{{$randomChoice("only")}}-{{$randomString(8)}}`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	choice, random, _ := strings.Cut(out, "-")
	if choice != "only" {
		t.Fatalf("expected the single option, got %q", choice)
	}
	if len(random) != 8 {
		t.Fatalf("expected 8 random characters, got %q", random)
	}
}

func TestDynamicTimestampOffset(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	start := time.Now()
	out, err := resolver.ExpandTemplates("{{ $timestamp + 2s }}")
	end := time.Now()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parsed, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		t.Fatalf("expected unix seconds, got %q", out)
	}
	min := start.Add(2 * time.Second).Unix()
	max := end.Add(2 * time.Second).Unix()
	if parsed < min || parsed > max {
		t.Fatalf("expected %d to be between %d and %d", parsed, min, max)
	}
}

func TestDynamicTimestampISOOffset(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	start := time.Now()
	out, err := resolver.ExpandTemplates("{{ $timestampISO8601 - 1h }}")
	end := time.Now()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parsed, err := time.Parse(time.RFC3339, out)
	if err != nil {
		t.Fatalf("expected rfc3339, got %q", out)
	}
	min := start.Add(-1 * time.Hour).Unix()
	max := end.Add(-1 * time.Hour).Unix()
	if parsed.Unix() < min || parsed.Unix() > max {
		t.Fatalf("expected %v to be between %d and %d", parsed, min, max)
	}
}

func TestDynamicTimestampMs(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	start := time.Now()
	out, err := resolver.ExpandTemplates("{{ $timestampMs }}")
	end := time.Now()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	parsed, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		t.Fatalf("expected unix milliseconds, got %q", out)
	}
	min := start.UnixNano() / int64(time.Millisecond)
	max := end.UnixNano() / int64(time.Millisecond)
	if parsed < min || parsed > max {
		t.Fatalf("expected %d to be between %d and %d", parsed, min, max)
	}
}

func TestExpandTemplatesExpr(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	resolver.SetExprEval(func(expr string, pos ExprPos, _ Lookup, _ *Draw) (string, error) {
		if expr != "1+1" {
			t.Fatalf("unexpected expr %q", expr)
		}
		return "2", nil
	})

	out, err := resolver.ExpandTemplates("{{= 1+1 }}")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "2" {
		t.Fatalf("expected 2, got %q", out)
	}
}

func TestExpandTemplatesExprMissing(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	_, err := resolver.ExpandTemplates("{{= 1 }}")
	if err == nil {
		t.Fatalf("expected error for missing expr evaluator")
	}
}

func envRefResolver(values map[string]string) (*Resolver, *EnvRefs) {
	refs := NewEnvRefs(declaredNames(values))
	return NewResolver(NewValueMapTemplateProvider("envfile", authored(refs, values))), refs
}

func TestEnvRefResolves(t *testing.T) {
	key := "RESTERM_TEST_ENV_REF"
	t.Setenv(key, "super-secret")

	resolver, _ := envRefResolver(map[string]string{"auth.password": "env:" + key})

	out, err := resolver.ExpandTemplates("{{auth.password}}")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "super-secret" {
		t.Fatalf("expected env ref to resolve, got %q", out)
	}
}

func TestEnvRefUppercaseFallback(t *testing.T) {
	key := "RESTERM_TEST_ENV_REF_UPPER"
	t.Setenv(key, "works")

	resolver, _ := envRefResolver(map[string]string{
		"auth.password": "env:" + strings.ToLower(key),
	})

	out, err := resolver.ExpandTemplates("{{auth.password}}")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "works" {
		t.Fatalf("expected uppercase fallback to resolve, got %q", out)
	}
}

func TestEnvRefMissingReturnsUndefined(t *testing.T) {
	key := fmt.Sprintf("RESTERM_TEST_MISSING_ENV_REF_%d", time.Now().UnixNano())
	resolver, _ := envRefResolver(map[string]string{"auth.password": "env:" + key})

	out, err := resolver.ExpandTemplates("{{auth.password}}")
	if err == nil {
		t.Fatalf("expected undefined variable error")
	}
	if out != "{{auth.password}}" {
		t.Fatalf("expected unresolved template placeholder, got %q", out)
	}
}

func TestEnvRefInRuntimeValueStaysLiteral(t *testing.T) {
	key := "RESTERM_TEST_RUNTIME_LITERAL"
	t.Setenv(key, "leaked")

	var captured NameMap[Value]
	captured.Set("auth.password", Value{Text: "env:" + key})
	resolver := NewResolver(NewValueMapProvider("request", captured))

	out, err := resolver.ExpandTemplates("{{auth.password}}")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out != "env:"+key {
		t.Fatalf("runtime value resolved to %q, want the text unchanged", out)
	}
}

func TestExpandTemplatesStaticExpr(t *testing.T) {
	t.Parallel()

	resolver := NewResolver()
	called := false
	resolver.SetExprEval(func(expr string, pos ExprPos, _ Lookup, _ *Draw) (string, error) {
		called = true
		return "ok", nil
	})

	out, err := resolver.ExpandTemplatesStatic("{{= 1+1 }}")
	if err == nil {
		t.Fatalf("expected error for static expression")
	}
	if out != "{{= 1+1 }}" {
		t.Fatalf("unexpected expansion result %q", out)
	}
	if called {
		t.Fatalf("expected static expansion to skip expression eval")
	}
}

func TestLenientResolverPreservesPlaceholders(t *testing.T) {
	r := NewResolver(NewMapProvider("env", map[string]string{"host": "example.com"}))
	tr := NewTrace()
	r.SetTrace(tr)
	lr := r.Lenient()

	out, err := lr.ExpandTemplates("https://{{host}}/{{missing}}")
	if err != nil {
		t.Fatalf("lenient expansion returned error: %v", err)
	}
	if out != "https://example.com/{{missing}}" {
		t.Fatalf("unexpected output: %q", out)
	}

	if _, err := r.ExpandTemplates("{{missing}}"); err == nil {
		t.Fatalf("strict resolver should still fail")
	}

	found := false
	for _, it := range tr.Items() {
		if it.Name == "missing" && it.Missing {
			found = true
		}
	}
	if !found {
		t.Fatalf("trace did not record missing variable")
	}
}

func TestExpandTemplatesResultReportsUndefinedVariables(t *testing.T) {
	tests := []struct {
		name          string
		resolver      *Resolver
		input         string
		want          string
		wantUndefined bool
	}{
		{
			name: "resolved variable",
			resolver: NewResolver(NewMapProvider("env", map[string]string{
				"host": "example.com",
			})).Lenient(),
			input: "{{host}}",
			want:  "example.com",
		},
		{
			name:          "undefined variable",
			resolver:      NewResolver().Lenient(),
			input:         "{{missing}}",
			want:          "{{missing}}",
			wantUndefined: true,
		},
		{
			name: "nested undefined variable",
			resolver: NewResolver(NewTemplateProvider("file", map[string]string{
				"outer": "{{missing}}",
			})).Lenient(),
			input:         "{{outer}}",
			want:          "{{outer}}",
			wantUndefined: true,
		},
		{
			name:     "malformed opening marker",
			resolver: NewResolver().Lenient(),
			input:    "prefix{{",
			want:     "prefix{{",
		},
		{
			name:     "blank placeholder",
			resolver: NewResolver().Lenient(),
			input:    "{{ }}",
			want:     "{{ }}",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := tt.resolver.ExpandTemplatesResult(tt.input)
			if err != nil {
				t.Fatalf("ExpandTemplatesResult() error = %v", err)
			}
			if result.Value != tt.want {
				t.Fatalf("ExpandTemplatesResult() value = %q, want %q", result.Value, tt.want)
			}
			if result.HasUndefinedVariables != tt.wantUndefined {
				t.Fatalf(
					"ExpandTemplatesResult() HasUndefinedVariables = %v, want %v",
					result.HasUndefinedVariables,
					tt.wantUndefined,
				)
			}
		})
	}
}

func TestLenientResolverKeepsOuterPlaceholderForNestedFailure(t *testing.T) {
	r := NewResolver(NewTemplateProvider("file", map[string]string{"a": "{{missing}} x"}))
	lr := r.Lenient()

	out, err := lr.ExpandTemplates("{{a}}")
	if err != nil {
		t.Fatalf("lenient expansion returned error: %v", err)
	}
	if out != "{{a}}" {
		t.Fatalf("unexpected output: %q", out)
	}

	if _, err := r.ExpandTemplates("{{a}}"); err == nil {
		t.Fatalf("strict resolver should still fail after lenient render")
	}
}

func TestLenientResolverReportsCycles(t *testing.T) {
	r := NewResolver(NewTemplateProvider("file", map[string]string{
		"a": "{{b}}",
		"b": "{{a}}",
	}))

	out, err := r.Lenient().ExpandTemplates("{{a}}")
	if err == nil || !strings.Contains(err.Error(), "variable cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
	if out != "{{a}}" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestLenientResolverReportsExpressionErrors(t *testing.T) {
	out, err := NewResolver().Lenient().ExpandTemplates("{{= 1 + 1 }}")
	if err == nil || !strings.Contains(err.Error(), "expressions not enabled") {
		t.Fatalf("expected expression error, got %v", err)
	}
	if out != "{{= 1 + 1 }}" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestWithExprEvalLeavesTheOriginalAlone(t *testing.T) {
	base := NewResolver()
	base.SetExprEval(func(expr string, _ ExprPos, _ Lookup, _ *Draw) (string, error) {
		return "base:" + expr, nil
	})
	derived := base.WithExprEval(func(expr string, _ ExprPos, _ Lookup, _ *Draw) (string, error) {
		return "derived:" + expr, nil
	})

	got, err := derived.ExpandTemplates("{{= x }}")
	if err != nil || got != "derived:x" {
		t.Fatalf("derived = %q, %v; want %q", got, err, "derived:x")
	}
	got, err = base.ExpandTemplates("{{= x }}")
	if err != nil || got != "base:x" {
		t.Fatalf("original = %q, %v; want %q", got, err, "base:x")
	}
}

func TestWithExprEvalKeepsPinnedValues(t *testing.T) {
	base := NewResolver(NewTemplateProvider("file", map[string]string{"id": "{{$uuid}}"}))
	first, err := base.ExpandTemplates("{{id}}")
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	derived := base.WithExprEval(func(string, ExprPos, Lookup, *Draw) (string, error) { return "", nil })
	second, err := derived.ExpandTemplates("{{id}}")
	if err != nil {
		t.Fatalf("expand derived: %v", err)
	}
	if first != second {
		t.Fatalf("derived resolver re-rolled the value: %q then %q", first, second)
	}
}

func lookupExpr(expr string, _ ExprPos, look Lookup, _ *Draw) (string, error) {
	v, _, err := look(expr)
	return v, err
}

func TestExprLookupSharesThePlaceholderValue(t *testing.T) {
	r := NewResolver(NewTemplateProvider("request", map[string]string{"id": "{{$uuid}}"}))
	r.SetExprEval(lookupExpr)

	out, err := r.ExpandTemplates("{{= id }}|{{id}}")
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	parts := strings.Split(out, "|")
	if !uuidPattern.MatchString(parts[0]) || parts[1] != parts[0] {
		t.Fatalf("got %q, want one id for the expression and the placeholder", out)
	}
}

func TestExprLookupReportsCycle(t *testing.T) {
	r := NewResolver(NewTemplateProvider("request", map[string]string{"a": "{{= a }}-x"}))
	r.SetExprEval(lookupExpr)

	_, err := r.ExpandTemplates("{{a}}")
	if err == nil || !strings.Contains(err.Error(), "variable cycle: a -> a") {
		t.Fatalf("error = %v, want the cycle", err)
	}
}

func TestWithProvidersKeepsPinnedValues(t *testing.T) {
	base := NewResolver(NewTemplateProvider("file", map[string]string{"id": "{{$uuid}}"}))
	first, err := base.ExpandTemplates("{{id}}")
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	derived := base.WithProviders(NewTemplateProvider("file", map[string]string{
		"id":    "{{$uuid}}",
		"fresh": "staged",
	}))
	second, err := derived.ExpandTemplates("{{id}}")
	if err != nil {
		t.Fatalf("expand derived: %v", err)
	}
	if first != second {
		t.Fatalf("re-planned resolver re-rolled the value: %q then %q", first, second)
	}
	if got, err := derived.ExpandTemplates("{{fresh}}"); err != nil || got != "staged" {
		t.Fatalf("fresh = %q, %v; want the new provider visible", got, err)
	}
}

func TestLenientResolverCycleNotMaskedByUndefined(t *testing.T) {
	r := NewResolver(NewTemplateProvider("file", map[string]string{
		"a": "{{b}}",
		"b": "{{a}}",
	}))

	out, err := r.Lenient().ExpandTemplates("{{missing}} {{a}}")
	if err == nil || !strings.Contains(err.Error(), "variable cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
	if out != "{{missing}} {{a}}" {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestUndefinedVariableSentinel(t *testing.T) {
	r := NewResolver(NewTemplateProvider("file", map[string]string{"a": "{{missing}}"}))

	_, err := r.ExpandTemplates("{{missing}}")
	if !errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("expected sentinel on plain undefined, got %v", err)
	}

	_, err = r.ExpandTemplates("{{a}}")
	if !errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("expected sentinel through nested wrap, got %v", err)
	}

	_, err = r.Lenient().ExpandTemplates("{{= 1 }}")
	if errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("expression error must not match the sentinel")
	}
}

func TestNestedCycleOutranksUndefined(t *testing.T) {
	r := NewResolver(NewTemplateProvider("file", map[string]string{
		"a": "{{missing}} {{b}}",
		"b": "{{b}}",
	}))

	out, err := r.Lenient().ExpandTemplates("{{a}}")
	if err == nil || !strings.Contains(err.Error(), "variable cycle") {
		t.Fatalf("lenient render must report the nested cycle, got %v", err)
	}
	if out != "{{a}}" {
		t.Fatalf("unexpected output: %q", out)
	}

	if _, err := r.ExpandTemplates("{{a}}"); err == nil ||
		!strings.Contains(err.Error(), "variable cycle") {
		t.Fatalf("strict render must report the cycle over the missing name, got %v", err)
	}
}

func TestResolveDeferredKeepsHelpersAndExpressions(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewTemplateProvider("file", map[string]string{
		"base.part": "alpha",
		"trace.id":  "{{$uuid}}",
		"nested":    "{{trace.id}}-x",
		"all":       "{{base.part}}-{{$uuid}}-{{= 1+1 }}",
	}))
	resolver.SetDraws(NewDraws())
	called := false
	resolver.SetExprEval(func(string, ExprPos, Lookup, *Draw) (string, error) {
		called = true
		return "evaluated", nil
	})

	for name, want := range map[string]string{
		"all":    "alpha-{{$uuid}}-{{= 1+1 }}",
		"nested": "{{$uuid}}-x",
	} {
		got, ok, err := resolver.ResolveDeferred(name)
		if err != nil || !ok {
			t.Fatalf("ResolveDeferred(%q) = %v, %v", name, ok, err)
		}
		if got != want {
			t.Fatalf("ResolveDeferred(%q) = %q, want %q", name, got, want)
		}
	}
	if called {
		t.Fatal("deferred expansion evaluated an expression")
	}
	if _, err := resolver.ExpandTemplatesStatic("{{trace.id}}"); err == nil {
		t.Fatal("static expansion accepted a helper after a deferred expansion")
	}
}

func TestResolveDeferredStillReportsErrors(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewTemplateProvider("file", map[string]string{
		"a": "{{b}}",
		"b": "{{a}}",
		"c": "{{missing}}",
	}))
	if _, _, err := resolver.ResolveDeferred("c"); !errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("undefined name error = %v, want ErrUndefinedVariable", err)
	}
	if _, _, err := resolver.ResolveDeferred("a"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle error = %v, want a variable cycle", err)
	}
}

func TestExpandHelpersLeavesVariablesAndExpressions(t *testing.T) {
	t.Parallel()

	got, err := NewResolver().ExpandHelpers("{{api.token}}-{{= vars.get(\"x\") }}-{{$randomInt(7, 7)}}-{{$nope}}")
	if err != nil {
		t.Fatalf("ExpandHelpers() error = %v", err)
	}
	if want := "{{api.token}}-{{= vars.get(\"x\") }}-7-{{$nope}}"; got != want {
		t.Fatalf("ExpandHelpers() = %q, want %q", got, want)
	}
	if _, err := NewResolver().ExpandHelpers("{{$randomChoice()}}"); err == nil {
		t.Fatal("ExpandHelpers() accepted a misused helper")
	}
}

func TestExpandTemplatesKeepHelpersEvaluatesExpressions(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewTemplateProvider("file", map[string]string{
		"base": "alpha",
		"sum":  "{{= 6 * 7 }}",
	}))
	resolver.SetExprEval(func(expr string, _ ExprPos, _ Lookup, _ *Draw) (string, error) {
		if expr != "6 * 7" {
			t.Fatalf("expression = %q", expr)
		}
		return "42", nil
	})

	got, err := resolver.ExpandTemplatesKeepHelpers("{{base}}/{{sum}}/{{= 6 * 7 }}/{{$uuid}}")
	if err != nil {
		t.Fatalf("ExpandTemplatesKeepHelpers() error = %v", err)
	}
	if want := "alpha/42/42/{{$uuid}}"; got != want {
		t.Fatalf("ExpandTemplatesKeepHelpers() = %q, want %q", got, want)
	}
	if _, err := resolver.ExpandTemplatesKeepHelpers("{{missing}}"); !errors.Is(err, ErrUndefinedVariable) {
		t.Fatalf("undefined name error = %v, want ErrUndefinedVariable", err)
	}
}

func TestResolverExpandHelpersLetsVariablesWin(t *testing.T) {
	t.Parallel()

	resolver := NewResolver(NewMapProvider("file", map[string]string{"$uuid": "fixed"}))
	got, err := resolver.ExpandHelpers("{{$uuid}} {{$randomInt(7, 7)}} {{name}}")
	if err != nil {
		t.Fatalf("ExpandHelpers() error = %v", err)
	}
	if want := "{{$uuid}} 7 {{name}}"; got != want {
		t.Fatalf("ExpandHelpers() = %q, want %q", got, want)
	}
}

func TestResolverReadsTheOldValueOfAName(t *testing.T) {
	old := func(v Value) *Value { return &v }
	for name, tt := range map[string]struct {
		vals map[string]Value
		want string
		err  string
	}{
		"text":           {vals: map[string]Value{"a": {Text: "{{a}}+", Old: old(Value{Text: "1"})}}, want: "1+"},
		"data":           {vals: map[string]Value{"a": {Text: "{{a}}+", Old: old(Value{Text: "{{b}}", Final: true})}, "b": {Text: "x"}}, want: "{{b}}+"},
		"template":       {vals: map[string]Value{"a": {Text: "{{a}}+", Old: old(Value{Text: "{{b}}"})}, "b": {Text: "x"}}, want: "x+"},
		"read by others": {vals: map[string]Value{"a": {Text: "{{b}}{{b}}"}, "b": {Text: "{{b}}+", Old: old(Value{Text: "1"})}}, want: "1+1+"},
		"expression":     {vals: map[string]Value{"a": {Text: "{{= a }}+", Old: old(Value{Text: "1"})}}, want: "1+"},
		"no old value":   {vals: map[string]Value{"a": {Text: "{{a}}+"}}, err: "variable cycle: a -> a"},
		"through another": {
			vals: map[string]Value{"a": {Text: "{{b}}", Old: old(Value{Text: "1"})}, "b": {Text: "{{a}}"}},
			err:  "variable cycle: a -> b -> a",
		},
		"old one is a circle": {vals: map[string]Value{"a": {Text: "{{a}}+", Old: old(Value{Text: "{{a}}"})}}, err: "variable cycle"},
	} {
		t.Run(name, func(t *testing.T) {
			res := NewResolver(NewValueMapTemplateProvider("test", CollectNames(tt.vals)))
			res.SetExprEval(func(expr string, _ ExprPos, look Lookup, _ *Draw) (string, error) {
				val, _, err := look(expr)
				return val, err
			})
			for range 2 { // Exercise the cache on the second lookup.
				got, err := res.ExpandTemplates("{{a}}")
				if tt.err != "" {
					if err == nil || !strings.Contains(err.Error(), tt.err) {
						t.Fatalf("error = %v, want %q", err, tt.err)
					}
					continue
				}
				if err != nil || got != tt.want {
					t.Fatalf("got %q, %v, want %q", got, err, tt.want)
				}
			}
		})
	}
}

// A missing value hides the one below it, and its reader gets the reason if there is one.
func TestResolverReportsWhyAValueIsMissing(t *testing.T) {
	why := errors.New("no value yet")
	res := NewResolver(
		NewValueMapTemplateProvider("inner", CollectNames(map[string]Value{
			"a": {Missing: true, Err: why},
			"b": {Text: "{{a}}!"},
			"c": {Missing: true},
		})),
		NewValueMapTemplateProvider(
			"outer",
			CollectNames(map[string]Value{"a": {Text: "outer"}, "c": {Text: "outer"}}),
		),
	)
	for _, text := range []string{"{{a}}", "{{b}}"} {
		if got, err := res.ExpandTemplates(text); !errors.Is(err, why) {
			t.Errorf("%s = %q, %v, want the reason", text, got, err)
		}
	}
	if _, ok, err := res.ResolveExpr("a"); ok || !errors.Is(err, why) {
		t.Errorf("ResolveExpr(a) = %v, %v, want the reason", ok, err)
	}
	if _, ok, err := res.ResolveExpr("c"); ok || err != nil {
		t.Errorf("ResolveExpr(c) = %v, %v, want it undefined", ok, err)
	}
}

// The resolver adds a secret when it works it out, also inside another value.
func TestResolverCollectsSecretValues(t *testing.T) {
	provider := NewValueMapTemplateProvider("file", CollectNames(map[string]Value{
		"part":   {Text: "abc"},
		"secret": {Text: "sk-{{part}}", Secret: true},
		"plain":  {Text: "p-{{part}}"},
		"outer":  {Text: "Bearer {{secret}}"},
	}))
	for text, want := range map[string][]string{
		"{{part}} {{plain}}":   nil,
		"{{secret}}":           {"sk-abc"},
		"{{outer}}":            {"sk-abc"},
		"{{secret}}{{secret}}": {"sk-abc"},
	} {
		var got Secrets
		res := NewResolver(provider)
		res.SetSecrets(&got)
		if _, err := res.ExpandTemplates(text); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Values(), want) {
			t.Errorf("%s collected %q, want %q", text, got.Values(), want)
		}
	}
}
