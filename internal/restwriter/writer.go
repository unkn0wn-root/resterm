package restwriter

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/fsx"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
)

type Options struct {
	OverwriteExisting bool
	HeaderComment     string
}

func WriteDocument(ctx context.Context, doc *restfile.Document, dst string, opts Options) error {
	if doc == nil {
		return errors.New("writer: document is nil")
	}
	if strings.TrimSpace(dst) == "" {
		return errors.New("writer: destination path is empty")
	}

	content, err := Render(doc, opts)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeFile(dst, content, opts.OverwriteExisting)
}

const (
	writerDirPerm  = 0o755
	writerFilePerm = 0o600
)

func writeFile(dst, content string, overwrite bool) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, writerDirPerm); err != nil {
		return fmt.Errorf("writer: create directory: %w", err)
	}
	if overwrite {
		if err := fsx.WriteAtomic(dst, []byte(content), writerFilePerm); err != nil {
			return fmt.Errorf("writer: write file %s: %w", dst, err)
		}
		return nil
	}
	if err := fsx.WriteAtomicExclusive(dst, []byte(content), writerFilePerm); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("writer: destination %s already exists: %w", dst, fs.ErrExist)
		}
		return fmt.Errorf("writer: write file %s: %w", dst, err)
	}
	return nil
}

func Render(doc *restfile.Document, opts Options) (string, error) {
	var b output
	w := directiveWriter{b: &b}

	renderHeader(w.b, opts.HeaderComment)
	renderScopeVariables(w, doc.Variables)
	renderScopeVariables(w, doc.Globals)
	renderSettings(w, doc.Settings)
	if err := renderPatches(w, doc.Patches); err != nil {
		return "", err
	}
	if err := renderAuthProfiles(w, doc.Auth); err != nil {
		return "", err
	}

	// Without this the preamble reads as part of the block below it.
	if len(doc.Variables)+len(doc.Globals)+len(doc.Settings)+len(doc.Patches)+len(doc.Auth) > 0 {
		b.WriteString("\n")
	}

	idx := 0
	for _, req := range doc.Requests {
		if req == nil {
			continue
		}
		if idx > 0 {
			b.blankLine()
		}
		if err := renderRequest(w, req); err != nil {
			return "", err
		}
		idx++
	}
	for _, mock := range doc.Mocks {
		if mock == nil {
			continue
		}
		if idx > 0 {
			b.blankLine()
		}
		if err := renderMock(w, mock); err != nil {
			return "", err
		}
		idx++
	}
	// A request or mock block runs to the next separator, so a workflow after one needs its own.
	if idx > 0 && len(doc.Workflows) > 0 {
		b.blankLine()
		b.WriteString("###\n")
	}
	for _, wf := range doc.Workflows {
		if idx > 0 {
			b.WriteString("\n")
		}
		b.WriteString(RenderWorkflow(wf, "workflow"))
		b.WriteString("\n")
		idx++
	}
	b.closeBody()

	if b.err != nil {
		return "", b.err
	}
	return b.String(), nil
}

// Header text can carry spec text, so a line that reads as a directive gets a
// second # to stay a comment. A character the editor drops could hide one.
func renderHeader(b *output, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	for line := range strings.FieldsFuncSeq(text, isLineBreak) {
		line = strings.TrimSpace(strings.Map(func(r rune) rune {
			if editorDrops(r) {
				return -1
			}
			return r
		}, line))
		if line == "" {
			continue
		}
		if _, ok := directive.Parse(line); ok {
			b.WriteString("#")
		}
		b.WriteString("# " + line + "\n")
	}
	b.WriteString("\n")
}

// A global variable has a directive of its own, where file and request scope
// share @var and name their scope in the first word.
func renderScopeVariables(w directiveWriter, vars []restfile.Variable) {
	for _, v := range vars {
		arg := nameValue(v.Name, strings.TrimSpace(v.Value))
		if v.Scope == directive.ScopeGlobal {
			name := directive.Global
			if v.Secret {
				name = directive.GlobalSecret
			}
			w.line(name, arg)
			continue
		}
		w.line(directive.Var, scopeToken(v.Scope, v.Secret)+" "+arg)
	}
}

// The parser reads a leading = or : as the separator after the name, so a value
// that starts with one is written after an explicit =.
func nameValue(name, val string) string {
	if strings.HasPrefix(val, "=") || strings.HasPrefix(val, ":") {
		return name + " = " + val
	}
	return name + " " + val
}

func renderRequest(w directiveWriter, req *restfile.Request) error {
	title := req.Metadata.Name
	if title == "" {
		title = fmt.Sprintf("%s %s", strings.ToUpper(req.Method), req.URL)
	}
	w.title(title)

	if req.Metadata.Name != "" {
		w.line(directive.RequestName, req.Metadata.Name)
	}
	renderDescription(w, req.Metadata.Description)
	renderTags(w, req.Metadata.Tags)
	renderLoggingDirectives(w, req.Metadata)
	if err := renderAuth(w, req.Metadata.Auth); err != nil {
		return err
	}
	renderSettings(w, req.Settings)
	renderRequestVariables(w, req.Variables)
	writeEach(w, req.RunVars, runVarArg)
	writeOne(w, req.Metadata.When, conditionArg)
	writeOne(w, req.Metadata.ForEach, forEachArg)
	writeEach(w, req.Metadata.Applies, applyArg)
	writeEach(w, req.Metadata.Captures, captureArg)
	writeEach(w, req.Metadata.Asserts, assertArg)
	renderBodyOptions(w, req)

	writeReqLine(w.b, req)
	renderHeaders(w.b, req.Headers)
	w.b.WriteString("\n")
	if req.Body.FilePath != "" {
		w.b.oneLine("body file", req.Body.FilePath)
		w.b.WriteString("< " + strings.TrimSpace(req.Body.FilePath) + "\n")
	} else if strings.TrimSpace(req.Body.Text) != "" {
		w.b.writeBody(req.Body.Text)
	}
	return nil
}

func renderBodyOptions(w directiveWriter, req *restfile.Request) {
	if req.Body.Options.ExpandTemplates {
		w.line(directive.Body, "expand")
	}
	if req.Body.Options.ForceInline || bodyTextNeedsInlineDirective(req) {
		w.line(directive.Body, "inline")
	}
	switch req.Body.Options.Includes {
	case restfile.BodyIncludesDisabled:
		w.line(directive.Body, "includes false")
	case restfile.BodyIncludesEscaped:
		w.line(directive.Body, "includes escaped")
	}
	if trailing, ok := req.Body.Options.TrailingNewline.Get(); ok {
		if trailing {
			w.line(directive.Body, "trailing-newline")
		} else {
			w.line(directive.Body, "trailing-newline false")
		}
	}
}

// An inline body whose first line reads as a file reference needs the directive
// to survive the trip back through the parser.
func bodyTextNeedsInlineDirective(req *restfile.Request) bool {
	if strings.TrimSpace(req.Body.FilePath) != "" {
		return false
	}
	text := strings.TrimSpace(req.Body.Text)
	if text == "" {
		return false
	}
	line, _, _ := strings.Cut(text, "\n")
	_, ok := bodyref.Parse(line, false)
	return ok
}

func renderDescription(w directiveWriter, desc string) {
	for line := range strings.FieldsFuncSeq(desc, isLineBreak) {
		if t := strings.TrimSpace(line); t != "" {
			w.line(directive.Description, t)
		}
	}
}

func renderTags(w directiveWriter, tags []string) {
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		t := strings.TrimSpace(tag)
		if t == "" {
			continue
		}
		// The parser keeps one of tags that differ only in case.
		if !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, t) }) {
			out = append(out, t)
		}
	}
	if len(out) > 0 {
		w.line(directive.Tag, strings.Join(out, " "))
	}
}

func renderLoggingDirectives(w directiveWriter, meta restfile.RequestMetadata) {
	if meta.NoLog {
		w.line(directive.NoLog, "")
	}
	if meta.AllowSensitiveHeaders {
		w.line(directive.LogSensitiveHeaders, "true")
	}
}

func renderAuth(w directiveWriter, auth *restfile.AuthSpec) error {
	if auth == nil {
		return nil
	}
	args, err := AuthArgs(*auth)
	if err != nil {
		return err
	}
	w.line(directive.Auth, args)
	return nil
}

// AuthArgs returns the text that follows @auth.
func AuthArgs(auth restfile.AuthSpec) (string, error) {
	args, err := authArgs(auth)
	return strings.Join(args, " "), err
}

func renderAuthProfiles(w directiveWriter, profs []restfile.AuthProfile) error {
	for _, p := range profs {
		if p.Scope != directive.ScopeFile && p.Scope != directive.ScopeGlobal {
			return fmt.Errorf("writer: @auth profile %q scope must be file or global", p.Name)
		}
		args, err := authArgs(p.Spec)
		if err != nil {
			return err
		}
		if p.Name != "" {
			if p.Spec.Kind() != restfile.AuthCommand {
				return fmt.Errorf("writer: @auth %s cannot be named %q", p.Spec.Kind(), p.Name)
			}
			args = slices.Insert(args, 1, "name="+p.Name)
		}
		w.line(directive.Auth, p.Scope.String()+" "+strings.Join(args, " "))
	}
	return nil
}

// Every form names itself first and then its parameters in the order @auth
// reads them back. A form with no case here fails the render rather than being
// dropped, because dropping it would send the request unauthenticated.
func authArgs(auth restfile.AuthSpec) ([]string, error) {
	p := auth.Params
	if auth.Err != nil {
		return nil, fmt.Errorf("writer: @auth line was rejected: %w", auth.Err)
	}
	if bad := auth.UnknownParams(); len(bad) > 0 {
		return nil, fmt.Errorf("writer: @auth cannot write unknown option %s", strings.Join(bad, ", "))
	}
	if auth.Use != "" {
		params, err := formatOrderedParams(p, restfile.AuthUseParams)
		if err != nil {
			return nil, err
		}
		return append([]string{"use=" + auth.Use}, params...), nil
	}
	switch kind := auth.Kind(); kind {
	case restfile.AuthBasic, restfile.AuthDigest:
		user, ok := directive.FieldValue(p["username"])
		if !ok {
			return nil, fmt.Errorf("writer: @auth %s username cannot be written", kind)
		}
		pass, ok := directive.FieldValue(p["password"])
		if !ok {
			return nil, fmt.Errorf("writer: @auth %s password cannot be written", kind)
		}
		return []string{string(kind), user, pass}, nil
	case restfile.AuthBearer:
		return []string{"bearer", strings.TrimSpace(p["token"])}, nil
	case restfile.AuthAPIKey:
		place := cmp.Or(strings.TrimSpace(p["placement"]), string(restfile.APIKeyHeader))
		name := cmp.Or(strings.TrimSpace(p["name"]), restfile.DefaultAPIKeyName)
		return []string{"apikey", place, name, strings.TrimSpace(p["value"])}, nil
	case restfile.AuthHeader:
		name := strings.TrimSpace(p["header"])
		value := strings.TrimSpace(p["value"])
		switch {
		case name == "":
			return nil, fmt.Errorf("writer: @auth custom header form has no header name")
		case value == "":
			// The bare form needs both words. One word alone reads as a type.
			return nil, fmt.Errorf("writer: @auth custom header %q has no value", name)
		case restfile.ReservedAuthWord(name):
			return nil, fmt.Errorf("writer: @auth custom header %q would be read back as a different form", name)
		}
		return []string{name, value}, nil
	case restfile.AuthOAuth2:
		return authFormArgs(kind, p, oauthParamOrder)
	case restfile.AuthCommand:
		return authFormArgs(kind, p, restfile.AuthCommandParams)
	default:
		return nil, fmt.Errorf("writer: @auth type %q cannot be written", auth.Type)
	}
}

// A form that resolved to no parameters at all would be written as a bare name
// the parser rejects.
func authFormArgs(kind restfile.AuthKind, params map[string]string, order []string) ([]string, error) {
	parts, err := formatOrderedParams(params, order)
	if err != nil {
		return nil, err
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("writer: @auth %s has no parameters", kind)
	}
	return append([]string{kind.String()}, parts...), nil
}

func renderSettings(w directiveWriter, set map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		if val := strings.TrimSpace(set[key]); val != "" {
			w.line(directive.Setting, key+" "+val)
		}
	}
}

var oauthParamOrder = []string{
	"token_url",
	"auth_url",
	"redirect_uri",
	"client_id",
	"client_secret",
	"scope",
	"audience",
	"resource",
	"grant",
	"username",
	"password",
	"client_auth",
	"cache_key",
	"code_verifier",
	"code_challenge_method",
	"state",
}

func formatOrderedParams(params map[string]string, ordered []string) ([]string, error) {
	if len(params) == 0 {
		return nil, nil
	}

	seen := make(map[string]struct{}, len(ordered))

	var parts []string
	for _, key := range ordered {
		val := strings.TrimSpace(params[key])
		if val == "" {
			continue
		}
		part, err := formatAuthParam(key, val)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part)
		seen[key] = struct{}{}
	}

	var extra []string
	for key, raw := range params {
		if _, ok := seen[key]; ok {
			continue
		}
		val := strings.TrimSpace(raw)
		if val == "" {
			continue
		}
		part, err := formatAuthParam(key, val)
		if err != nil {
			return nil, err
		}
		extra = append(extra, part)
	}
	if len(extra) > 0 {
		sort.Strings(extra)
		parts = append(parts, extra...)
	}
	return parts, nil
}

func formatAuthParam(key, val string) (string, error) {
	if opt, ok := directive.FieldOption(key, val); ok {
		return opt, nil
	}
	return "", fmt.Errorf("writer: @auth %s value cannot be written so it reads back the same", key)
}

func renderRequestVariables(w directiveWriter, vars []restfile.Variable) {
	for _, v := range vars {
		if v.Scope != directive.ScopeRequest {
			continue
		}
		arg := v.Name
		if val := strings.TrimSpace(v.Value); val != "" {
			arg = nameValue(v.Name, val)
		}
		w.line(directive.Var, scopeToken(v.Scope, v.Secret)+" "+arg)
	}
}

func requestMethod(req *restfile.Request) string {
	m := strings.ToUpper(strings.TrimSpace(req.Method))
	if m == "" {
		return "GET"
	}
	return m
}

func requestLine(req *restfile.Request) string {
	return requestMethod(req) + " " + strings.TrimSpace(req.URL)
}

func writeReqLine(b *output, req *restfile.Request) {
	line := requestLine(req)
	b.oneLine("request line", line)
	b.WriteString(line)
	b.WriteString("\n")
}

func renderHeaders(b *output, hdr http.Header) {
	if len(hdr) == 0 {
		return
	}
	for _, name := range slices.Sorted(maps.Keys(hdr)) {
		for _, val := range hdr[name] {
			b.oneLine("header", name+": "+val)
			b.WriteString(name)
			b.WriteString(":")
			if val != "" {
				b.WriteString(" ")
				b.WriteString(val)
			}
			b.WriteString("\n")
		}
	}
}
