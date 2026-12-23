package scripts

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/unkn0wn-root/resterm/internal/binaryview"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/filelookup"
	"github.com/unkn0wn-root/resterm/internal/http/header"
	"github.com/unkn0wn-root/resterm/internal/prerequest"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/scriptapi"
	"github.com/unkn0wn-root/resterm/internal/str"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type Runner struct {
	fs      filelookup.FileSystem
	timeout time.Duration
}

func (r *Runner) scriptTimeout() time.Duration {
	return cmp.Or(r.timeout, DefaultScriptTimeout)
}

func NewRunner(fs filelookup.FileSystem) *Runner {
	if fs == nil {
		fs = filelookup.OSFileSystem{}
	}
	return &Runner{fs: fs}
}

type TestInput struct {
	Response  *Response
	Variables map[string]string
	Globals   vars.Globals
	BaseDir   string
	Stream    *StreamInfo
	Trace     *TraceInput
	Secrets   *vars.Secrets
	Reread    vars.RereadFunc
}

func (r *Runner) RunPreRequest(
	scripts []restfile.ScriptBlock,
	input prerequest.Input,
) (prerequest.Output, error) {
	ctx := input.Context
	if ctx == nil {
		ctx = context.Background()
	}

	result := prerequest.Output{
		Headers: make(http.Header),
		Query:   make(map[string]*string),
	}
	// Keep one API for the whole batch so each block sees earlier changes.
	api := newPreRequestAPI(&result, input)

	for idx, block := range scripts {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		if !block.Is(restfile.ScriptKindPreRequest, restfile.ScriptLangJS) {
			continue
		}

		src, err := r.loadScript(block, input.BaseDir)
		if err != nil {
			return result, diag.WrapAsf(diag.ClassScript, err, "pre-request script %d", idx+1)
		}
		if strings.TrimSpace(src.text) == "" {
			continue
		}

		if err := r.executePreRequestScript(ctx, src, api); err != nil {
			return result, diag.WrapAsf(diag.ClassScript, err, "pre-request script %d", idx+1)
		}
	}

	prerequest.Normalize(&result)

	return result, nil
}

func (r *Runner) RunTests(
	ctx context.Context,
	scripts []restfile.ScriptBlock,
	input TestInput,
) ([]scriptapi.TestResult, vars.Globals, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var aggregated []scriptapi.TestResult
	var changes vars.Globals

	for idx, block := range scripts {
		if !block.Is(restfile.ScriptKindTest, restfile.ScriptLangJS) {
			continue
		}
		if ctx.Err() != nil {
			return aggregated, changes, context.Cause(ctx)
		}

		src, err := r.loadScript(block, input.BaseDir)
		if err != nil {
			return aggregated, changes, diag.WrapAsf(diag.ClassScript, err, "test script %d", idx+1)
		}
		if strings.TrimSpace(src.text) == "" {
			continue
		}

		results, globals, err := r.executeTestScript(ctx, src, input, changes)
		if err != nil {
			return aggregated, changes, diag.WrapAsf(diag.ClassScript, err, "test script %d", idx+1)
		}

		aggregated = append(aggregated, results...)
		changes = globals
	}

	return aggregated, changes, nil
}

func (r *Runner) executePreRequestScript(
	ctx context.Context,
	src source,
	api *preRequestAPI,
) error {
	vm := goja.New()
	stopGuard := guardVM(ctx, vm, r.scriptTimeout())
	defer stopGuard()

	if err := bindCommon(vm); err != nil {
		return diag.WrapAs(diag.ClassScript, err, "bind console api")
	}

	// Skip the Go setter to find the line of the JavaScript call.
	at := func() diag.Pos { return src.at(vm.CaptureCallStack(2, nil)) }
	if err := vm.Set("request", api.requestAPI(at)); err != nil {
		return diag.WrapAs(diag.ClassScript, err, "bind request api")
	}

	if err := vm.Set("vars", jsVarsAPI(api.vars)); err != nil {
		return diag.WrapAs(diag.ClassScript, err, "bind vars api")
	}

	if _, err := vm.RunString(src.text); err != nil {
		if reason := stopReason(ctx, err); reason != nil {
			return reason
		}
		return diag.WrapAs(diag.ClassScript, src.exception(err), "execute pre-request script")
	}
	return nil
}

// executeTestScript runs one test script on top of the global changes of the
// scripts before it, and returns those changes with its own.
func (r *Runner) executeTestScript(
	ctx context.Context,
	src source,
	input TestInput,
	changes vars.Globals,
) ([]scriptapi.TestResult, vars.Globals, error) {
	vm := goja.New()
	stopGuard := guardVM(ctx, vm, r.scriptTimeout())
	defer stopGuard()

	streamInfo := input.Stream.Clone()
	tester := newTestAPI(input, streamInfo, changes)
	tester.vm = vm
	streamBinding := newStreamAPI(vm, streamInfo)

	if err := bindCommon(vm); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind console api")
	}

	if err := vm.Set("tests", tester.testsAPI()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind tests api")
	}

	if err := vm.Set("client", tester.clientAPI()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind client api")
	}

	if err := vm.Set("resterm", tester.clientAPI()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind resterm alias")
	}

	if err := vm.Set("response", tester.responseAPI()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind response api")
	}

	if err := vm.Set("vars", jsVarsAPI(tester.vars)); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind vars api")
	}

	if err := vm.Set("stream", streamBinding.object()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind stream api")
	}

	if err := vm.Set("trace", tester.traceAPI()); err != nil {
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, err, "bind trace api")
	}

	if _, err := vm.RunString(src.text); err != nil {
		if reason := stopReason(ctx, err); reason != nil {
			return nil, vars.Globals{}, reason
		}
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, src.exception(err), "execute test script")
	}

	if err := streamBinding.replay(); err != nil {
		if reason := stopReason(ctx, err); reason != nil {
			return nil, vars.Globals{}, reason
		}
		return nil, vars.Globals{}, diag.WrapAs(diag.ClassScript, src.exception(err), "execute stream callbacks")
	}
	return tester.results(), tester.writes.Globals, nil
}

func bindCommon(vm *goja.Runtime) error {
	console := map[string]func(goja.FunctionCall) goja.Value{
		"log":   func(call goja.FunctionCall) goja.Value { return goja.Undefined() },
		"warn":  func(call goja.FunctionCall) goja.Value { return goja.Undefined() },
		"error": func(call goja.FunctionCall) goja.Value { return goja.Undefined() },
	}
	return vm.Set("console", console)
}

type source struct {
	text  string
	path  string
	lines []restfile.ScriptLine
	file  bool
}

func (s source) pos(line, col int) diag.Pos {
	switch {
	case s.file:
		return diag.Pos{Path: s.path, Line: line, Col: col}
	case line <= len(s.lines):
		l := s.lines[line-1]
		return diag.Pos{Path: s.path, Line: l.Line, Col: l.Col + col - 1}
	}
	return diag.Pos{}
}

// Go function frames have no line, so the first frame with one is script code.
func (s source) at(frames []goja.StackFrame) diag.Pos {
	for _, f := range frames {
		if p := f.Position(); p.Line > 0 {
			return s.pos(p.Line, p.Column)
		}
	}
	return diag.Pos{}
}

// goja's error text names Go functions, so build the error from the exception.
func (s source) exception(err error) error {
	var exc *goja.Exception
	if !errors.As(err, &exc) {
		return err
	}
	return diag.FromReport(diag.Report{Items: []diag.Diagnostic{{
		Class:    diag.ClassScript,
		Severity: diag.SeverityError,
		Message:  jsMessage(exc),
		Span:     diag.Span{Start: s.at(exc.Stack())},
	}}}, exc.Unwrap())
}

func jsMessage(exc *goja.Exception) string {
	if err := exc.Unwrap(); err != nil {
		return err.Error()
	}
	return exc.Value().String()
}

func (r *Runner) loadScript(block restfile.ScriptBlock, baseDir string) (source, error) {
	if block.FilePath == "" {
		return source{text: block.Body, path: block.SourcePath, lines: block.Lines}, nil
	}

	path := block.FilePath
	if !filepath.IsAbs(path) && baseDir != "" {
		path = filepath.Join(baseDir, path)
	}

	data, err := r.fs.ReadFile(path)
	if err != nil {
		return source{}, diag.WrapAsf(diag.ClassFilesystem, err, "read script file %s", path)
	}
	return source{text: string(data), path: path, file: true}, nil
}

// jsVarsAPI builds the vars object shared by pre-request and test scripts.
func jsVarsAPI(sc *vars.ScriptScope) map[string]any {
	return map[string]any{
		"get": func(name string) string {
			v, _ := sc.Var(name)
			return v
		},
		"has": func(name string) bool {
			_, ok := sc.Var(name)
			return ok
		},
		"set": sc.SetVar,
		"interpolate": func(text string) (string, error) {
			out, err := vars.Interpolate(text, func(name string) (string, bool, error) {
				v, ok := sc.Var(name)
				return v, ok, nil
			}, vars.InterpolateOptions{})
			if err != nil {
				return "", fmt.Errorf("vars.interpolate: %w", err)
			}
			return out, nil
		},
		"global": jsGlobalAPI(sc),
	}
}

func jsGlobalAPI(sc *vars.ScriptScope) map[string]any {
	return map[string]any{
		"get": func(name string) string {
			v, _ := sc.Global(name)
			return v
		},
		"set": func(call goja.FunctionCall) goja.Value {
			if len(call.Arguments) < 2 {
				return goja.Undefined()
			}
			secret := false
			if len(call.Arguments) >= 3 {
				secret = parseGlobalSecret(call.Arguments[2])
			}
			sc.SetGlobal(call.Arguments[0].String(), call.Arguments[1].String(), secret)
			return goja.Undefined()
		},
		"has": func(name string) bool {
			_, ok := sc.Global(name)
			return ok
		},
		"delete": sc.DelGlobal,
	}
}

type preRequestAPI struct {
	request requestView
	output  *prerequest.Output
	vars    *vars.ScriptScope
	expand  func(string) (string, error)
}

// Scripts read from a copy that is updated after each mutation. Query parameters
// are excluded because they are merged into the URL after the scripts finish.
// written marks values set at run time. Getters expand the others, which are
// authored templates.
type requestView struct {
	method  string
	url     string
	headers http.Header
	written restfile.Written
}

func newPreRequestAPI(output *prerequest.Output, input prerequest.Input) *preRequestAPI {
	return &preRequestAPI{
		request: newRequestView(input.Request),
		output:  output,
		vars: vars.NewScriptScope(vars.ScriptInput{
			Variables: input.Variables,
			Globals:   input.Globals,
			Secrets:   input.Secrets,
			Reread:    input.Reread,
		}, &output.Writes),
		expand: input.Expand.Bind(&output.Writes),
	}
}

func newRequestView(req *restfile.Request) requestView {
	v := requestView{headers: make(http.Header)}
	if req == nil {
		return v
	}
	v.method, v.url, v.written = req.Method, req.URL, req.Written.Clone()
	maps.Copy(v.headers, req.Headers.Clone())
	return v
}

func (api *preRequestAPI) render(fn, text string) (string, error) {
	if api.expand == nil {
		return text, nil
	}
	out, err := api.expand(text)
	if err != nil {
		return "", fmt.Errorf("request.%s: %w", fn, err)
	}
	return out, nil
}

func (api *preRequestAPI) requestAPI(at func() diag.Pos) map[string]any {
	setHeader := func(name, value string) {
		api.output.SetHeader(at(), name, value)
		api.request.headers.Set(name, value)
		api.request.written.SetHeader(name, value)
	}
	return map[string]any{
		"getURL": func() (string, error) {
			if api.request.written.URL {
				return api.request.url, nil
			}
			return api.render("getURL", api.request.url)
		},
		"getMethod": func() string {
			return api.request.method
		},
		"getHeader": func(name string) (string, error) {
			v := api.request.headers.Get(name)
			if api.request.written.Declared(name, api.request.headers.Values(name)) == 0 {
				return v, nil
			}
			return api.render("getHeader", v)
		},
		"setHeader": setHeader,
		"addHeader": func(name, value string) {
			if header.SentOnce(name) {
				setHeader(name, value)
				return
			}
			api.output.AddHeader(at(), name, value)
			api.request.headers.Add(name, value)
			api.request.written.AddHeader(name, value)
		},
		"removeHeader": func(name string) {
			api.output.DelHeader(name)
			api.request.headers.Del(name)
			api.request.written.Headers.Del(name)
		},
		"setQueryParam": func(name, value string) {
			api.output.SetQuery(at(), name, value)
		},
		"setURL": func(url string) {
			val := strings.TrimSpace(url)
			api.output.SetURL(at(), val)
			api.request.url = val
			api.request.written.URL = true
		},
		"setMethod": func(method string) {
			val := str.UpperTrim(method)
			api.output.Method = &val
			api.request.method = val
		},
		"setBody": func(body string) {
			api.output.SetBody(at(), body)
		},
	}
}

func parseGlobalSecret(value goja.Value) bool {
	switch exported := value.Export().(type) {
	case bool:
		return exported
	case map[string]any:
		if secret, ok := exported["secret"].(bool); ok {
			return secret
		}
	}
	return false
}

type testAPI struct {
	response *Response
	vars     *vars.ScriptScope
	writes   vars.Writes
	cases    []scriptapi.TestResult
	stream   *StreamInfo
	trace    *traceBinding
	vm       *goja.Runtime
}

func newTestAPI(in TestInput, stream *StreamInfo, changes vars.Globals) *testAPI {
	api := &testAPI{
		response: in.Response,
		writes:   vars.Writes{Globals: changes.Clone()},
		stream:   stream,
		trace:    newTraceBinding(in.Trace),
	}
	api.vars = vars.NewScriptScope(vars.ScriptInput{
		Variables: in.Variables,
		Globals:   in.Globals,
		Secrets:   in.Secrets,
		Reread:    in.Reread,
	}, &api.writes)
	return api
}

type streamAPI struct {
	vm            *goja.Runtime
	info          *StreamInfo
	eventHandlers []goja.Callable
	closeHandlers []goja.Callable
}

func newStreamAPI(vm *goja.Runtime, info *StreamInfo) *streamAPI {
	clone := info.Clone()
	return &streamAPI{vm: vm, info: clone}
}

func (api *streamAPI) object() map[string]any {
	enabled := api.info != nil
	return map[string]any{
		"enabled": func() bool { return enabled },
		"kind": func() string {
			if api.info == nil {
				return ""
			}
			return api.info.Kind
		},
		"summary": func() map[string]any {
			return jsStreamSummary(api.info)
		},
		"events": func() []map[string]any {
			return jsStreamEvents(api.info)
		},
		"onEvent": api.registerEventHandler,
		"onClose": api.registerCloseHandler,
	}
}

func (api *streamAPI) registerEventHandler(call goja.FunctionCall) goja.Value {
	if len(call.Arguments) == 0 {
		return goja.Undefined()
	}

	fn, ok := goja.AssertFunction(call.Arguments[0])
	if ok {
		api.eventHandlers = append(api.eventHandlers, fn)
	}
	return goja.Undefined()
}

func (api *streamAPI) registerCloseHandler(call goja.FunctionCall) goja.Value {
	if len(call.Arguments) == 0 {
		return goja.Undefined()
	}

	fn, ok := goja.AssertFunction(call.Arguments[0])
	if ok {
		api.closeHandlers = append(api.closeHandlers, fn)
	}
	return goja.Undefined()
}

func (api *streamAPI) replay() error {
	if api.info == nil {
		return nil
	}
	for _, evt := range jsStreamEvents(api.info) {
		val := api.vm.ToValue(evt)
		for _, handler := range api.eventHandlers {
			if _, err := handler(goja.Undefined(), val); err != nil {
				return err
			}
		}
	}
	var summary any
	if api.info.Summary != nil {
		summary = jsStreamMap(api.info.Summary)
	}
	summaryVal := api.vm.ToValue(summary)
	for _, handler := range api.closeHandlers {
		if _, err := handler(goja.Undefined(), summaryVal); err != nil {
			return err
		}
	}
	return nil
}

func (api *testAPI) testsAPI() map[string]any {
	return map[string]any{
		"assert": api.assert,
		"fail":   api.fail,
	}
}

func (api *testAPI) clientAPI() map[string]any {
	return map[string]any{
		"test": api.namedTest,
	}
}

func (api *testAPI) traceAPI() map[string]any {
	if api.trace == nil {
		return newTraceBinding(nil).object()
	}
	return api.trace.object()
}

func (api *testAPI) responseAPI() map[string]any {
	body := ""
	status := ""
	code := 0
	url := ""
	seconds := 0.0
	headers := map[string]string{}
	kind := ""
	ct := ""
	wireCT := ""
	disposition := ""
	var meta binaryview.Meta
	if r := api.response; r != nil {
		body = string(r.Body)
		status = r.Status
		code = r.Code
		url = r.URL
		seconds = r.Time.Seconds()
		kind = string(r.Kind)
		ct = strings.TrimSpace(r.ContentType)
		headerCT := ""
		if r.Header != nil {
			headerCT = strings.TrimSpace(r.Header.Get("Content-Type"))
		}
		if ct == "" {
			ct = headerCT
		}
		wireCT = strings.TrimSpace(r.WireContentType)
		if wireCT == "" {
			wireCT = ct
		}
		disposition = r.Header.Get("Content-Disposition")
		metaSrc := r.Wire
		if len(metaSrc) == 0 {
			metaSrc = r.Body
		}
		metaCT := wireCT
		if strings.TrimSpace(metaCT) == "" {
			metaCT = ct
		}
		meta = binaryview.Analyze(metaSrc, metaCT)
		for name, values := range r.Header {
			headers[strings.ToLower(name)] = strings.Join(values, ", ")
		}
	}

	headerLookup := func(name string) string {
		if api.response == nil || api.response.Header == nil {
			return ""
		}
		return api.response.Header.Get(name)
	}

	headerHas := func(name string) bool {
		if api.response == nil || api.response.Header == nil {
			return false
		}
		if _, ok := api.response.Header[name]; ok {
			return true
		}
		_, ok := api.response.Header[http.CanonicalHeaderKey(name)]
		return ok
	}

	return map[string]any{
		"kind":        kind,
		"status":      status,
		"statusCode":  code,
		"url":         url,
		"duration":    seconds,
		"body":        body,
		"contentType": ct,
		"isBinary":    meta.Kind == binaryview.KindBinary,
		"json": func() any {
			if api.response == nil {
				return nil
			}
			var js any
			if err := json.Unmarshal(api.response.Body, &js); err != nil {
				return nil
			}
			return js
		},
		"base64": func() string {
			if api.response == nil {
				return ""
			}
			src := api.response.Wire
			if len(src) == 0 {
				src = api.response.Body
			}
			return base64.StdEncoding.EncodeToString(src)
		},
		"arrayBuffer": func() []byte {
			if api.response == nil {
				return nil
			}
			src := api.response.Wire
			if len(src) == 0 {
				src = api.response.Body
			}
			return append([]byte(nil), src...)
		},
		"bytes": func() []byte {
			if api.response == nil {
				return nil
			}
			src := api.response.Wire
			if len(src) == 0 {
				src = api.response.Body
			}
			return append([]byte(nil), src...)
		},
		"filename": func() string {
			nameCT := wireCT
			if strings.TrimSpace(nameCT) == "" {
				nameCT = ct
			}
			return binaryview.Body{ContentType: nameCT, Disposition: disposition, URL: url}.Name()
		},
		"saveBody": func(path string) bool {
			if api.response == nil {
				return false
			}
			trimmed := strings.TrimSpace(path)
			if trimmed == "" {
				return false
			}
			src := api.response.Wire
			if len(src) == 0 {
				src = api.response.Body
			}
			if err := os.WriteFile(trimmed, src, 0o644); err != nil {
				panic(api.vm.NewGoError(err))
			}
			return true
		},
		"headers": map[string]any{
			"get": headerLookup,
			"has": headerHas,
			"all": headers,
		},
		"stream": func() map[string]any {
			if api.stream == nil {
				return map[string]any{"enabled": false}
			}
			return map[string]any{
				"enabled": true,
				"kind":    api.stream.Kind,
				"summary": jsStreamSummary(api.stream),
				"events":  jsStreamEvents(api.stream),
			}
		},
	}
}

func (api *testAPI) assert(condition bool, message string) {
	api.cases = append(api.cases, scriptapi.TestResult{Name: cmp.Or(message, "assert"), Passed: condition})
}

func (api *testAPI) fail(message string) {
	api.cases = append(api.cases, scriptapi.TestResult{Name: cmp.Or(message, "fail")})
}

func (api *testAPI) namedTest(name string, callable goja.Callable) {
	start := time.Now()
	passed := true
	message := ""

	defer func() {
		if r := recover(); r != nil {
			passed = false
			message = fmt.Sprintf("panic: %v", r)
		}
		api.cases = append(api.cases, scriptapi.TestResult{
			Name:    name,
			Message: message,
			Passed:  passed,
			Elapsed: time.Since(start),
		})
	}()

	if callable == nil {
		passed = false
		message = "client.test requires a function argument"
		return
	}

	if _, err := callable(goja.Undefined()); err != nil {
		passed = false
		message = err.Error()
		var exc *goja.Exception
		if errors.As(err, &exc) {
			message = jsMessage(exc)
		}
	}
}

func (api *testAPI) results() []scriptapi.TestResult {
	return append([]scriptapi.TestResult(nil), api.cases...)
}

func jsStreamSummary(info *StreamInfo) map[string]any {
	if info == nil || len(info.Summary) == 0 {
		return map[string]any{}
	}
	return jsStreamMap(info.Summary)
}

func jsStreamEvents(info *StreamInfo) []map[string]any {
	if info == nil || len(info.Events) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, len(info.Events))
	for i, evt := range info.Events {
		if evt == nil {
			continue
		}
		out[i] = jsStreamMap(evt)
	}
	return out
}

func jsStreamMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = jsStreamValue(v)
	}
	return out
}

func jsStreamValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if f, err := x.Float64(); err == nil || errors.Is(err, strconv.ErrRange) {
			return f
		}
		return x.String()
	case map[string]any:
		return jsStreamMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = jsStreamValue(item)
		}
		return out
	default:
		return v
	}
}
