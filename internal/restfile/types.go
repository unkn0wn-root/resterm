package restfile

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/unkn0wn-root/resterm/internal/delay"
	"github.com/unkn0wn-root/resterm/internal/diag"
	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/http/header"
)

type LineRange struct {
	Start int
	End   int
}

type Variable struct {
	Name   string
	Value  string
	Scope  directive.Scope
	Line   int
	Secret bool
	// Authored distinguishes declarations from values produced during a run.
	Authored bool
}

// SetRuntimeValue replaces the declaration with runtime data.
func (v *Variable) SetRuntimeValue(value string) {
	v.Value = value
	v.Authored = false
}

type RunVar struct {
	Name  string
	Value string
	Line  int
	Col   int
}

type Constant struct {
	Name     string
	Value    string
	Line     int
	Authored bool
}

type AuthSpec struct {
	Type   AuthKind
	Params map[string]string
	// Use names the definition this request refers to. Params holds only
	// overrides until the definition is resolved.
	Use string
	// Profile names the definition used to resolve this request's auth.
	Profile string
	// Err holds the parse error so invalid auth blocks the request.
	Err error
	// SourcePath and Line locate errors. SourcePath also sets the command's
	// working directory to the definition's directory.
	SourcePath string
	Line       int
	// Written marks params a patch set while the request ran. They are data.
	Written bool
}

type AuthProfile struct {
	Scope      directive.Scope
	Name       string
	Spec       AuthSpec
	Line       int
	SourcePath string
}

type ScriptBlock struct {
	Kind       ScriptKind
	Lang       ScriptLang
	Name       string
	Body       string
	FilePath   string
	SourcePath string       `json:"-"`
	Lines      []ScriptLine `json:"-"`
}

// ScriptLine maps one stored script body line back to its source file position.
type ScriptLine struct {
	Line int
	Col  int
}

type UseSpec struct {
	Path  string
	Alias string
	Line  int
}

type ConditionSpec struct {
	Expression string
	Line       int
	Col        int
	Negate     bool
}

// Directive returns the directive the condition was written with.
func (c ConditionSpec) Directive() directive.Name {
	if c.Negate {
		return directive.SkipIf
	}
	return directive.When
}

type ForEachSpec struct {
	Expression string
	Var        string
	Line       int
	Col        int
}

type BodySource struct {
	Text     string
	FilePath string
	MimeType string
	GraphQL  *GraphQLBody
	Options  BodyOptions
	// Lines maps each line of Text to its original file line.
	// Gaps come from removed comments.
	Lines []int
}

// IncludeFiles reports whether standalone "@path" lines in b are expanded as
// file includes at send time.
func (b BodySource) IncludeFiles() bool {
	return b.Options.Includes != BodyIncludesDisabled
}

// TrailingNewline reports whether b terminates with '\n' for the effective
// outgoing contentType. Inline NDJSON bodies (application/x-ndjson,
// application/ndjson) default to true; external files and other media types
// keep their bytes unless explicitly opted in.
func (b BodySource) TrailingNewline(contentType string) bool {
	return b.Options.TrailingNewline.Or(b.FilePath == "" && IsNDJSONMime(contentType))
}

type HeaderLine struct {
	Name  string
	Value string
	Line  int
	Col   int
}

// Scenarios that share a method and path merge into one route when compiled.
type Mock struct {
	Title       string
	Name        string
	Sequence    string
	SequenceKey MockSequenceKey
	Method      string
	Path        string
	Latency     delay.Spec
	Default     bool
	Match       MockMatch
	Expectation *MockExpectation
	Responses   []MockResponse
	// DisableInterpolation preserves response templates as literal text.
	DisableInterpolation bool
	LineRange            LineRange
}

type MockSequenceKeySource uint8

const (
	MockSequenceKeySourceUnknown MockSequenceKeySource = iota
	MockSequenceKeySourcePath
	MockSequenceKeySourceQuery
	MockSequenceKeySourceHeader
	MockSequenceKeySourceCookie
)

type MockSequenceKey struct {
	Source MockSequenceKeySource
	Name   string
	// Keep the original spelling so redaction can match it in errors.
	raw string
}

func (k MockSequenceKey) IsZero() bool {
	return k.Source == MockSequenceKeySourceUnknown && k.Name == ""
}

type MockExpectation struct {
	Calls uint64
	Line  int
}

// MockMatchOp is the operator of one @match rule. New operators belong at the
// end because the operand table is indexed by this value. Each matcher field
// declares the operators it takes.
type MockMatchOp uint8

const (
	MockOpUnknown MockMatchOp = iota
	MockOpExact
	MockOpPrefix
	MockOpPresent
	MockOpAbsent
	MockOpContains
	MockOpRegex
	MockOpOneOf
	MockOpGT
	MockOpGTE
	MockOpLT
	MockOpLTE
)

// MockRule is one @match condition. Values holds the operand, which is the full
// expected sequence for exact, the allowed values for oneOf, a single string for
// prefix, contains and regex, the JSON number as written for gt, gte, lt and
// lte, and nothing for present and absent.
type MockRule struct {
	Op     MockMatchOp
	Values []string
}

// Separate types so a rule only one field accepts cannot be stored in, or
// written back to, the other.
type (
	MockHeaderRule MockRule
	MockQueryRule  MockRule
)

// StringList decodes a JSON string or string array, the operand shape both
// matcher shorthands share.
type StringList []string

// MockMatch keeps body conditions as JSON because the mock package compiles them.
type MockMatch struct {
	Query     map[string]MockQueryRule
	Headers   map[string]MockHeaderRule
	JSON      []byte
	JSONRules []byte
}

type MockResponse struct {
	Status  int
	Headers http.Header
	Body    BodySource
}

// BodyIncludeMode controls how standalone "@path" lines in a request body are handled.
type BodyIncludeMode uint8

const (
	// BodyIncludesDefault expands standalone "@path" lines as file includes.
	BodyIncludesDefault BodyIncludeMode = iota
	// BodyIncludesDisabled treats every "@path" line as literal body text.
	BodyIncludesDisabled
	// BodyIncludesEscaped expands "@path" lines as file includes and strips one
	// leading "\" from escaped lines such as "\@path" to emit literal text.
	BodyIncludesEscaped
)

type BodyOptions struct {
	ExpandTemplates bool
	ForceInline     bool
	Includes        BodyIncludeMode
	// TrailingNewline controls whether a non-empty HTTP body ends with '\n'.
	// When unset, inline NDJSON bodies (application/x-ndjson, application/ndjson)
	// append '\n' automatically, while other types and external files keep their
	// bytes. Setting false opts out and hides JSON Lines missing-newline warnings.
	TrailingNewline Opt[bool]
}

type GraphQLBody struct {
	Query         string
	QueryFile     string
	Variables     string
	VariablesFile string
	OperationName string
}

// Opt keeps a value together with whether it was explicitly set.
type Opt[T any] struct {
	Val T
	Set bool
}

func OptOf[T any](val T) Opt[T] {
	return Opt[T]{Val: val, Set: true}
}

func (o Opt[T]) Get() (T, bool) {
	return o.Val, o.Set
}

func (o Opt[T]) Or(def T) T {
	if o.Set {
		return o.Val
	}
	return def
}

type SSHOpt[T any] = Opt[T]

type K8sOpt[T any] = Opt[T]

type SSHProfile struct {
	Scope        directive.Scope
	Name         string
	Line         int
	Host         string
	Port         int
	PortStr      string
	User         string
	Pass         string
	Key          string
	KeyPass      string
	Agent        Opt[bool]
	KnownHosts   string
	Strict       Opt[bool]
	Persist      Opt[bool]
	Timeout      Opt[time.Duration]
	TimeoutStr   string
	KeepAlive    Opt[time.Duration]
	KeepAliveStr string
	Retries      Opt[int]
	RetriesStr   string
	Err          error
}

type SSHSpec struct {
	Use    string
	Inline *SSHProfile
}

type K8sProfile struct {
	Scope        directive.Scope
	Name         string
	Line         int
	Namespace    string
	Target       string
	Pod          string
	Port         int
	PortStr      string
	Context      string
	Kubeconfig   string
	Container    string
	Address      string
	LocalPort    int
	LocalPortStr string
	Persist      Opt[bool]
	PodWait      Opt[time.Duration]
	PodWaitStr   string
	Retries      Opt[int]
	RetriesStr   string
	Err          error
}

type K8sSpec struct {
	Use    string
	Inline *K8sProfile
}

type MetadataPair struct {
	Key   string
	Value string
}

type GRPCRequest struct {
	Target        string
	Package       string
	Service       string
	Method        string
	FullMethod    string
	DescriptorSet string
	ProtoFiles    []string
	ImportPaths   []string
	UseReflection bool
	Plaintext     Opt[bool]
	Authority     string
	Message       string
	MessageFile   string
	// MessageExpanded caches the expanded message file until the body changes.
	MessageExpanded Opt[string]
	Metadata        []MetadataPair
}

type RequestMetadata struct {
	Name                  string
	Description           string
	Tags                  []string
	NoLog                 bool
	AllowSensitiveHeaders bool
	Auth                  *AuthSpec
	AuthDisabled          bool
	Scripts               []ScriptBlock
	Uses                  []UseSpec
	Applies               []ApplySpec
	When                  *ConditionSpec
	ForEach               *ForEachSpec
	Asserts               []AssertSpec
	Captures              []CaptureSpec
	Poll                  *PollSpec
	Retry                 *RetrySpec
	Profile               *ProfileSpec
	Trace                 *TraceSpec
	Compare               *CompareSpec
}

type ResponsePredicate struct {
	Expression string
	Line       int
	Col        int
}

type PollSpec struct {
	Every   time.Duration
	Timeout time.Duration
	Until   ResponsePredicate
	Line    int
}

type RetrySpec struct {
	Count   int
	When    *ResponsePredicate
	Backoff ExponentialBackoffSpec
	Line    int
}

type ExponentialBackoffSpec struct {
	Initial       time.Duration
	Max           time.Duration
	JitterPercent float64
}

const DefaultProfileCount = 10

type ProfileSpec struct {
	Count  int
	Warmup int
	Delay  time.Duration
	Line   int
}

type TraceSpec struct {
	Enabled bool
	Budgets TraceBudget
}

type TraceBudget struct {
	Total     time.Duration
	Tolerance time.Duration
	Phases    map[string]time.Duration
}

type CompareSpec struct {
	Environments []string
	Baseline     string
	Group        string
}

type CaptureExprMode uint8

const (
	CaptureExprModeAuto CaptureExprMode = iota
	CaptureExprModeTemplate
	CaptureExprModeRTS
)

type CaptureSpec struct {
	Scope      directive.Scope
	Name       string
	Expression string
	Mode       CaptureExprMode
	Secret     bool
	Line       int
	Col        int
}

type AssertSpec struct {
	Expression string
	Message    string
	Line       int
	Col        int
}

type ApplySpec struct {
	Uses       []string
	Expression string
	Line       int
	Col        int
}

type PatchProfile struct {
	Scope      directive.Scope
	Name       string
	Expression string
	Line       int
	Col        int
	SourcePath string
}

type Request struct {
	Metadata     RequestMetadata
	Method       string
	URL          string
	Headers      http.Header
	Body         BodySource
	Variables    []Variable
	RunVars      []RunVar
	Settings     map[string]string
	LineRange    LineRange
	SourcePath   string
	OriginalText string
	URLLine      int
	URLCol       int
	HeaderLines  []HeaderLine
	GRPC         *GRPCRequest
	SSE          *SSERequest
	WebSocket    *WebSocketRequest
	SSH          *SSHSpec
	K8s          *K8sSpec
	Written      Written
}

// Written lists the parts a script or patch set while the request ran. They
// are data, so they are sent as written instead of being expanded.
type Written struct {
	URL  bool
	Body bool
	// headers counts the written values of each header. They follow the ones from the file.
	headers map[string]int
}

func (w Written) Clone() Written {
	w.headers = maps.Clone(w.headers)
	return w
}

func (w Written) declared(name string, values []string) int {
	return len(values) - w.headers[http.CanonicalHeaderKey(name)]
}

// SetWrittenHeader replaces name with values made while the request ran.
func (req *Request) SetWrittenHeader(name string, values ...string) {
	req.DelHeader(name)
	req.AddWrittenHeader(name, values...)
}

// MarkAllHeadersWritten prevents replay from expanding templates in saved headers.
func (req *Request) MarkAllHeadersWritten() {
	if req == nil || len(req.Headers) == 0 {
		return
	}
	if req.Written.headers == nil {
		req.Written.headers = make(map[string]int, len(req.Headers))
	}
	for name, vals := range req.Headers {
		req.Written.headers[http.CanonicalHeaderKey(name)] = len(vals)
	}
}

// A header that is sent only once keeps the last value.
func (req *Request) AddWrittenHeader(name string, values ...string) {
	if len(values) == 0 {
		return
	}
	if header.SentOnce(name) {
		req.DelHeader(name)
		values = values[len(values)-1:]
	}
	if req.Headers == nil {
		req.Headers = make(http.Header)
	}
	if req.Written.headers == nil {
		req.Written.headers = make(map[string]int)
	}
	for _, v := range values {
		req.Headers.Add(name, v)
	}
	req.Written.headers[http.CanonicalHeaderKey(name)] += len(values)
	if strings.EqualFold(name, "Content-Type") {
		req.Body.MimeType = header.Value(req.Headers, "Content-Type")
	}
}

func (req *Request) DelHeader(name string) {
	req.Headers.Del(name)
	delete(req.Written.headers, http.CanonicalHeaderKey(name))
	if strings.EqualFold(name, "Content-Type") {
		req.Body.MimeType = ""
	}
}

func (req *Request) ExpandHeader(name string, expand func(value string) (string, error)) (string, error) {
	vals := req.Headers.Values(name)
	if req.Written.declared(name, vals) <= 0 {
		return req.Headers.Get(name), nil
	}
	return expand(vals[0])
}

func (req *Request) ExpandHeaders(expand func(name, value string) (string, error)) (http.Header, error) {
	out := req.Headers.Clone()
	for name, vals := range out {
		for i := range req.Written.declared(name, vals) {
			v, err := expand(name, vals[i])
			if err != nil {
				return nil, err
			}
			vals[i] = v
		}
	}
	return out, nil
}

func (req *Request) Origin() string {
	if req == nil {
		return ""
	}
	return origin(req.SourcePath, req.LineRange.Start)
}

func (req *Request) URLPos() diag.Pos {
	if req.URLLine <= 0 {
		return diag.Pos{}
	}
	return diag.Pos{Path: req.SourcePath, Line: req.URLLine, Col: req.URLCol}
}

func (req *Request) LocateBody(line, col int) diag.Pos {
	if line < 1 || line > len(req.Body.Lines) {
		return diag.Pos{}
	}
	return diag.Pos{Path: req.SourcePath, Line: req.Body.Lines[line-1], Col: col}
}

// Match by name and value because scripts can change or reorder headers.
func (req *Request) HeaderPos(name, value string) diag.Pos {
	for _, h := range req.HeaderLines {
		if h.Value == value && strings.EqualFold(h.Name, name) {
			return diag.Pos{Path: req.SourcePath, Line: h.Line, Col: h.Col}
		}
	}
	return diag.Pos{}
}

func (req *Request) SetURL(url string) {
	req.URL = url
	req.URLLine, req.URLCol = 0, 0
}

func (req *Request) SetBodyText(text string) {
	req.Body = BodySource{Text: text, MimeType: req.Body.MimeType, Options: req.Body.Options}
}

// RepeatUnsupported returns the protocol name when @poll or @retry cannot be used.
func (req *Request) RepeatUnsupported() string {
	switch {
	case req.GRPC != nil:
		return "gRPC"
	case req.SSE != nil:
		return "SSE"
	case req.WebSocket != nil:
		return "WebSocket"
	}
	return ""
}

// InteractiveWebSocket reports whether the request opens a WebSocket for the
// user to drive, because it has no steps or GraphQL operation to run.
func (req *Request) InteractiveWebSocket() bool {
	return req.WebSocket != nil && len(req.WebSocket.Steps) == 0 && req.Body.GraphQL == nil
}

// UsesHTTPBody reports whether the request sends a raw HTTP payload rather than
// a structured protocol payload such as gRPC, GraphQL, or WebSocket.
func (req *Request) UsesHTTPBody() bool {
	return req != nil && req.GRPC == nil && req.Body.GraphQL == nil && req.WebSocket == nil
}

// ContentType returns the request's effective Content-Type header value.
func (req *Request) ContentType() string {
	if req == nil {
		return ""
	}
	return header.Value(req.Headers, "Content-Type")
}

type SSERequest struct {
	Options SSEOptions
}

type SSEOptions struct {
	TotalTimeout  time.Duration
	IdleTimeout   time.Duration
	MaxEvents     int
	MaxBytes      int64
	MaxLineBytes  int64
	MaxEventBytes int64
}

type WebSocketRequest struct {
	Options WebSocketOptions
	Steps   []WebSocketStep
}

// GraphQLWSProtocol is the only WebSocket subprotocol a GraphQL request speaks.
const GraphQLWSProtocol = "graphql-transport-ws"

type WebSocketOptions struct {
	HandshakeTimeout time.Duration
	IdleTimeout      time.Duration
	MaxMessageBytes  int64
	Subprotocols     []string
	Compression      Opt[bool]
}

type WebSocketStepType string

const (
	WebSocketStepSendText   WebSocketStepType = "send_text"
	WebSocketStepSendJSON   WebSocketStepType = "send_json"
	WebSocketStepSendBase64 WebSocketStepType = "send_base64"
	WebSocketStepSendFile   WebSocketStepType = "send_file"
	WebSocketStepPing       WebSocketStepType = "ping"
	WebSocketStepPong       WebSocketStepType = "pong"
	WebSocketStepWait       WebSocketStepType = "wait"
	WebSocketStepClose      WebSocketStepType = "close"
)

type WebSocketStep struct {
	Type     WebSocketStepType
	Value    string
	File     string
	Duration time.Duration
	Code     int
	Reason   string
}

const (
	HistoryMethodWorkflow = "WORKFLOW"
	HistoryMethodCompare  = "COMPARE"
)

type Document struct {
	Path      string
	Detached  bool // Path resolves relative files, but Raw comes from elsewhere
	Variables []Variable
	Globals   []Variable
	Constants []Constant
	Auth      []AuthProfile
	SSH       []SSHProfile
	K8s       []K8sProfile
	Patches   []PatchProfile
	Settings  map[string]string
	Uses      []UseSpec
	Requests  []*Request
	Mocks     []*Mock
	Workflows []Workflow
	Inline    []Inline
	Unused    []Variable // retained for secret masking only
	Errors    []ParseDiagnostic
	Warnings  []ParseDiagnostic
	Raw       []byte
}

// Inline holds either a curl command or a bare HTTP URL for the editor.
type Inline struct {
	Curl      string
	Request   *Request
	LineRange LineRange
}

// FindRequest returns the index of the unique case-insensitive match for name.
func (d *Document) FindRequest(name string) (int, error) {
	name = strings.TrimSpace(name)
	if d == nil || name == "" {
		return -1, fmt.Errorf("request %q not found", name)
	}
	at, n := -1, 0
	for i, req := range d.Requests {
		if req != nil && strings.EqualFold(strings.TrimSpace(req.Metadata.Name), name) {
			at = i
			n++
		}
	}
	switch n {
	case 0:
		return -1, fmt.Errorf("request %q not found", name)
	case 1:
		return at, nil
	default:
		return -1, fmt.Errorf("request %q matched %d entries", name, n)
	}
}

// SecretValues are unresolved, as written in the file.
func (d *Document) SecretValues() []string {
	if d == nil {
		return nil
	}
	var out []string
	add := func(vs []Variable) {
		for _, v := range vs {
			if v.Secret {
				out = append(out, v.Value)
			}
		}
	}
	add(d.Variables)
	add(d.Globals)
	add(d.Unused)
	for _, req := range d.Requests {
		if req != nil {
			add(req.Variables)
		}
	}
	return out
}

type WorkflowFailureMode string

const (
	WorkflowOnFailureStop     WorkflowFailureMode = "stop"
	WorkflowOnFailureContinue WorkflowFailureMode = "continue"
)

type Workflow struct {
	Name             string
	Description      string
	Tags             []string
	DefaultOnFailure WorkflowFailureMode
	Options          map[string]string
	RunVars          []RunVar
	Steps            []WorkflowStep
	LineRange        LineRange
}

type WorkflowStepKind string

const (
	WorkflowStepKindRequest WorkflowStepKind = "step"
	WorkflowStepKindIf      WorkflowStepKind = "if"
	WorkflowStepKindSwitch  WorkflowStepKind = "switch"
	WorkflowStepKindForEach WorkflowStepKind = "for-each"
)

type WorkflowStep struct {
	Kind      WorkflowStepKind
	Name      string
	Using     string
	OnFailure WorkflowFailureMode
	Expect    WorkflowExpect
	Vars      map[string]string
	Options   map[string]string
	Line      int
	When      *ConditionSpec
	If        *WorkflowIf
	Switch    *WorkflowSwitch
	ForEach   *WorkflowForEach
}

// ConditionPerItem reports whether When is checked for each item of the step's
// own @for-each. Otherwise it is checked once, before any loop on the request.
func (s WorkflowStep) ConditionPerItem() bool {
	return s.Kind == WorkflowStepKindForEach
}

// Without an explicit name, use the request target or branch directive so the
// UI still has something useful to show.
func (s WorkflowStep) Label() string {
	if s.Name != "" {
		return s.Name
	}
	switch s.Kind {
	case WorkflowStepKindIf:
		return directive.If.Tag()
	case WorkflowStepKindSwitch:
		return directive.Switch.Tag()
	case WorkflowStepKindForEach:
		if s.Using != "" {
			return s.Using
		}
		return directive.ForEach.Tag()
	default:
		return s.Using
	}
}

// WorkflowExpect holds a step's status checks. A response must match
// Status and one of StatusCodes when both are set.
type WorkflowExpect struct {
	Status      string
	StatusCodes []int
}

func (e WorkflowExpect) HasStatus() bool {
	return e.Status != "" || len(e.StatusCodes) > 0
}

func (e WorkflowExpect) Empty() bool {
	return !e.HasStatus()
}

// WorkflowVarKeys returns the request and workflow scoped variable keys for a
// loop variable name. wfKey is empty unless wf is true.
func WorkflowVarKeys(name string, wf bool) (reqKey, wfKey string) {
	if name == "" {
		return "", ""
	}
	reqKey = "vars.request." + name
	if wf {
		wfKey = "vars.workflow." + name
	}
	return reqKey, wfKey
}

// IsWorkflowScopedVar reports whether key names a workflow scoped variable.
func IsWorkflowScopedVar(key string) bool {
	return strings.HasPrefix(key, "vars.workflow.")
}

type WorkflowIf struct {
	Cond  string
	Then  WorkflowIfBranch
	Elifs []WorkflowIfBranch
	Else  *WorkflowIfBranch
	Line  int
}

type WorkflowIfBranch struct {
	Cond string
	Run  string
	Fail string
	Line int
}

type WorkflowSwitch struct {
	Expr    string
	Cases   []WorkflowSwitchCase
	Default *WorkflowSwitchCase
	Line    int
}

type WorkflowSwitchCase struct {
	Expr string
	Run  string
	Fail string
	Line int
}

type WorkflowForEach struct {
	Expr string
	Var  string
	Line int
}

// Span and Labels use one-based lines and UTF-8 byte columns with exclusive
// ends. A span without columns covers its whole line.
type ParseDiagnostic struct {
	ID      diag.ID
	Message string
	Span    diag.Span
	Labels  []diag.Label
	// Secret hides only the source line. Keep credentials out of the message.
	Secret bool
	// Mock marks an error in a mock, or one that can hide a mock, so the mock
	// compiler can reject a document without matching on message text.
	Mock bool
}

func (e ParseDiagnostic) Error() string {
	return e.Message
}

type DocumentIndex struct {
	Requests []*IndexedRequest
}

type IndexedRequest struct {
	Request *Request
	Range   LineRange
	Index   int
}
