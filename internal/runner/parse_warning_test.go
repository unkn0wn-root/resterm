package runner

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/unkn0wn-root/resterm/internal/parser"
)

const warnSource = `### one
# @name One
# @capture unsupported token $.token
# @sse max-event=5
GET http://127.0.0.1:1/unreachable
`

// Unknown options and other recoverable directive problems are warnings, so the
// run has to report them without turning into a failure of its own.
func TestRunPlanReportsParseWarnings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "warn.http")
	if err := os.WriteFile(path, []byte(warnSource), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	pl, err := Build(Options{FilePath: path, Select: Select{Request: "One"}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	rep, err := RunPlan(t.Context(), pl)
	if err != nil {
		t.Fatalf("RunPlan: %v", err)
	}
	if len(rep.Warnings) != 2 {
		t.Fatalf("warnings = %v, want 2", rep.Warnings)
	}
	for _, want := range []string{`@capture scope "unsupported"`, `unknown @sse option "max-event"`} {
		if !containsAny(rep.Warnings, want) {
			t.Fatalf("warnings %v do not mention %q", rep.Warnings, want)
		}
	}
	for _, warn := range rep.Warnings {
		if !strings.HasPrefix(warn, path+":") {
			t.Fatalf("warning %q does not start with the file location", warn)
		}
	}

	// The request cannot connect, so it fails on its own. The point is that the
	// warnings did not add to the count.
	if rep.Failed != 1 || rep.Passed != 0 {
		t.Fatalf("passed=%d failed=%d, want 0/1", rep.Passed, rep.Failed)
	}

	var text bytes.Buffer
	if err := rep.WriteText(&text); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	for _, warn := range rep.Warnings {
		if !strings.Contains(text.String(), warn) {
			t.Fatalf("text report omits %q:\n%s", warn, text.String())
		}
	}

	var js bytes.Buffer
	if err := rep.WriteJSON(&js); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	if !strings.Contains(js.String(), `"warnings"`) {
		t.Fatalf("json report omits warnings:\n%s", js.String())
	}
}

func TestRunPlanLeavesWarningsEmptyForACleanFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clean.http")
	src := "### one\n# @name One\nGET http://127.0.0.1:1/unreachable\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}

	pl, err := Build(Options{FilePath: path, Select: Select{Request: "One"}})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	rep, err := RunPlan(t.Context(), pl)
	if err != nil {
		t.Fatalf("RunPlan: %v", err)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", rep.Warnings)
	}
}

func TestBuildRejectsUnknownDirectiveInWorkflow(t *testing.T) {
	src := `# @workflow demo
# @step First using=First
# @stpe Omitted using=Omitted
# @step Last using=Last

### First
# @name First
GET https://example.com/first

### Last
# @name Last
GET https://example.com/last
`
	_, err := Build(Options{
		FilePath:    "workflow.http",
		FileContent: []byte(src),
		Select:      Select{Workflow: "demo"},
	})
	if err == nil {
		t.Fatal("Build succeeded, want the shortened workflow rejected before execution")
	}
	want := "@stpe is not a known Resterm directive in a workflow"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("Build error = %q, want %q", err, want)
	}
}

func TestBuildRejectsStepAfterALineThatStartsARequestInWorkflow(t *testing.T) {
	tests := []struct{ name, lines, cause string }{
		{"directive", "# @grpc-import-path protos\n", "@grpc-import-path on line 3"},
		{"URL", "https://a.test\n", "line 3"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := `# @workflow demo
# @step First using=First
` + tt.lines + `# @step Last using=Last

### First
# @name First
GET https://example.com/first

### Last
# @name Last
GET https://example.com/last
`
			_, err := Build(Options{
				FilePath:    "workflow.http",
				FileContent: []byte(src),
				Select:      Select{Workflow: "demo"},
			})
			if err == nil {
				t.Fatal("Build succeeded, want the shortened workflow rejected before execution")
			}
			want := "@step is outside the workflow because " + tt.cause + " starts a request"
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("Build error = %q, want %q", err, want)
			}
		})
	}
}

func containsAny(items []string, want string) bool {
	for _, item := range items {
		if strings.Contains(item, want) {
			return true
		}
	}
	return false
}

func TestRunPlanNDJSONTrailingNewlineAndWarning(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if len(body) == 0 || body[len(body)-1] != '\n' {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tests := []struct {
		name        string
		contentType string
		directive   string
		wantStatus  int
		wantWarn    bool
	}{
		{"x-ndjson auto-terminates without warning", "application/x-ndjson", "", http.StatusOK, false},
		{"ndjson auto-terminates without warning", "application/ndjson", "", http.StatusOK, false},
		{
			"x-ndjson explicit false omits newline without warning",
			"application/x-ndjson",
			"# @body trailing-newline false\n",
			http.StatusBadRequest,
			false,
		},
		{"jsonl preserves and warns by default", "application/jsonl", "", http.StatusBadRequest, true},
		{
			"jsonl explicit true appends lf without warning",
			"application/jsonl",
			"# @body trailing-newline\n",
			http.StatusOK,
			false,
		},
		{
			"jsonl explicit false silences warning",
			"application/jsonl",
			"# @body trailing-newline false\n",
			http.StatusBadRequest,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "### Bulk\n# @name Bulk\n" + tt.directive +
				"POST " + srv.URL + "/_bulk\n" +
				"Content-Type: " + tt.contentType + "\n\n" +
				"{\"index\":{\"_index\":\"users\"}}\n{\"name\":\"David\"}\n"
			pl, err := Build(Options{
				FilePath:    filepath.Join(t.TempDir(), "bulk.http"),
				FileContent: []byte(src),
				Select:      Select{Request: "Bulk"},
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			rep, err := RunPlan(t.Context(), pl)
			if err != nil {
				t.Fatalf("RunPlan: %v", err)
			}
			if len(rep.Results) != 1 || rep.Results[0].Response == nil {
				t.Fatalf("results = %+v, want 1 HTTP result", rep.Results)
			}
			if got := rep.Results[0].Response.StatusCode; got != tt.wantStatus {
				t.Fatalf("status = %d, want %d", got, tt.wantStatus)
			}
			if hasWarn := containsAny(rep.Warnings, "@body trailing-newline"); hasWarn != tt.wantWarn {
				t.Fatalf("warnings = %v, wantWarn = %v", rep.Warnings, tt.wantWarn)
			}
		})
	}
}

func TestRunPlanSSETrailingNewlineAndWarning(t *testing.T) {
	var gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		if len(body) == 0 || body[len(body)-1] != '\n' {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: ok\n\n")
	}))
	defer srv.Close()

	tests := []struct {
		name        string
		contentType string
		directive   string
		wantBody    string
		wantPass    bool
		wantWarn    bool
	}{
		{
			"sse x-ndjson auto-terminates without warning",
			"application/x-ndjson",
			"",
			"{\"id\":1}\n",
			true,
			false,
		},
		{
			"sse x-ndjson explicit false sends raw without warning",
			"application/x-ndjson",
			"# @body trailing-newline false\n",
			`{"id":1}`,
			false,
			false,
		},
		{
			"sse jsonl warns and sends raw by default",
			"application/jsonl",
			"",
			`{"id":1}`,
			false,
			true,
		},
		{
			"sse jsonl with trailing-newline appends lf cleanly",
			"application/jsonl",
			"# @body trailing-newline\n",
			"{\"id\":1}\n",
			true,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotBody = ""
			src := "### Events\n# @name Events\n" + tt.directive +
				"# @sse max-events=1\n" +
				"POST " + srv.URL + "/events\n" +
				"Content-Type: " + tt.contentType + "\n\n" +
				"{\"id\":1}\n"
			pl, err := Build(Options{
				FilePath:    filepath.Join(t.TempDir(), "sse.http"),
				FileContent: []byte(src),
				Select:      Select{Request: "Events"},
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			rep, err := RunPlan(t.Context(), pl)
			if err != nil {
				t.Fatalf("RunPlan: %v", err)
			}
			if gotBody != tt.wantBody {
				t.Fatalf("server received body = %q, want %q", gotBody, tt.wantBody)
			}
			if len(rep.Results) != 1 || rep.Results[0].Passed != tt.wantPass {
				t.Fatalf("passed = %v, want %v (results=%+v)", rep.Results[0].Passed, tt.wantPass, rep.Results)
			}
			if hasWarn := containsAny(rep.Warnings, "@body trailing-newline"); hasWarn != tt.wantWarn {
				t.Fatalf("warnings = %v, wantWarn = %v", rep.Warnings, tt.wantWarn)
			}
		})
	}
}

func TestRunPlanNDJSONEffectiveContentType(t *testing.T) {
	var gotCT, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCT = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tests := []struct {
		name     string
		src      string
		wantCT   string
		wantBody string
	}{
		{
			name: "templated content-type resolves before body termination",
			src: "### Bulk\n# @name Bulk\n# @request ct application/x-ndjson\n" +
				"POST " + srv.URL + "/_bulk\nContent-Type: {{ct}}\n\n{\"a\":1}\n",
			wantCT:   "application/x-ndjson",
			wantBody: "{\"a\":1}\n",
		},
		{
			name: "removing content-type in pre-request script skips auto-termination",
			src: "### Bulk\n# @name Bulk\n# @script pre-request\n> request.removeHeader(\"Content-Type\");\n" +
				"POST " + srv.URL + "/test\nContent-Type: application/x-ndjson\n\n{\"a\":1}\n",
			wantCT:   "",
			wantBody: "{\"a\":1}",
		},
		{
			name: "rewriting content-type from ndjson to json in pre-request script skips auto-termination",
			src: "### Bulk\n# @name Bulk\n# @script pre-request\n" +
				"> request.setHeader(\"Content-Type\", \"application/json\");\n" +
				"POST " + srv.URL + "/test\nContent-Type: application/x-ndjson\n\n{\"a\":1}\n",
			wantCT:   "application/json",
			wantBody: "{\"a\":1}",
		},
		{
			name: "rewriting content-type from json to ndjson in pre-request script auto-terminates",
			src: "### Bulk\n# @name Bulk\n# @script pre-request\n" +
				"> request.setHeader(\"Content-Type\", \"application/x-ndjson\");\n" +
				"POST " + srv.URL + "/_bulk\nContent-Type: application/json\n\n{\"a\":1}\n",
			wantCT:   "application/x-ndjson",
			wantBody: "{\"a\":1}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCT, gotBody = "", ""
			pl, err := Build(Options{
				FilePath:    filepath.Join(t.TempDir(), "ct.http"),
				FileContent: []byte(tt.src),
				Select:      Select{Request: "Bulk"},
			})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			rep, err := RunPlan(t.Context(), pl)
			if err != nil {
				t.Fatalf("RunPlan: %v", err)
			}
			if len(rep.Warnings) != 0 {
				t.Fatalf("warnings = %v, want none", rep.Warnings)
			}
			if gotCT != tt.wantCT || gotBody != tt.wantBody {
				t.Fatalf("server got ct=%q body=%q, want ct=%q body=%q", gotCT, gotBody, tt.wantCT, tt.wantBody)
			}
		})
	}
}

func TestWarningsAndWarningsFor(t *testing.T) {
	if got := Warnings(nil); got != nil {
		t.Fatalf("Warnings(nil) = %v, want nil", got)
	}
	if got := WarningsFor(nil, Select{}); got != nil {
		t.Fatalf("WarningsFor(nil) = %v, want nil", got)
	}

	const src = "### Curl\ncurl https://example.com/c\n\n### One\n# @name One\n# @nosuch x\nGET https://example.com/one\n"
	doc := parser.Parse("a.http", []byte(src))

	matched := WarningsFor(doc, Select{Request: "One"})
	if !containsAny(matched, "@nosuch") {
		t.Fatalf("matched warnings = %v, want parse warning", matched)
	}
	if containsAny(matched, "only the editor") {
		t.Fatalf("matched warnings = %v, should omit editor-only notice", matched)
	}

	missed := WarningsFor(doc, Select{Request: "Missing"})
	if !containsAny(missed, "only the editor") {
		t.Fatalf("missed warnings = %v, want editor-only notice", missed)
	}

	whole := WarningsFor(doc, Select{All: true})
	if !containsAny(whole, "only the editor") {
		t.Fatalf("whole-file warnings = %v, want editor-only notice", whole)
	}
}
