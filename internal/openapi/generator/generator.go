package generator

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/directive"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
	httpbuilder "github.com/unkn0wn-root/resterm/internal/parser/builder/http"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/restwriter"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type genSession struct {
	globals  map[string]restfile.Variable
	creds    map[credKey]string
	names    uniqueNames
	warnings []string
	warned   map[string]bool
}

func Generate(ctx context.Context, spec *model.Spec, opts Options) (*Result, error) {
	mode := cmp.Or(opts.Mode, ModeRequests)
	sess := &genSession{
		globals: make(map[string]restfile.Variable),
		creds:   credentialVars(spec.SecuritySchemes),
		warned:  make(map[string]bool),
	}

	includeRequests := mode.WritesRequests()
	includeMocks := mode == ModeMocks || mode == ModeBoth

	baseVar := cmp.Or(opts.BaseURLVariable, DefaultBaseURLVariable)
	doc := &restfile.Document{}
	baseURL := ""
	if includeRequests {
		var err error
		baseURL, err = DeclaredBaseURL(spec, opts.PreferredServerIndex)
		if err != nil {
			sess.noteWarning(err.Error())
		}
		if baseURL != "" {
			doc.Variables = append(doc.Variables, restfile.Variable{
				Name:     baseVar,
				Value:    baseURL,
				Scope:    directive.ScopeFile,
				Authored: true,
			})
		}
	}

	for _, op := range spec.Operations {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if op.Path == "" {
			continue
		}
		if includeRequests {
			// The request parser drops a line whose method it does not know, so
			// only a method it reads back as written becomes a request.
			ml, ok, _ := httpbuilder.ParseMethodLine(string(op.Method) + " /")
			if !ok || ml.Method != string(op.Method) {
				sess.noteWarning(fmt.Sprintf(
					"operation %q %q uses a method request files cannot send. Skipped",
					op.Method,
					op.Path,
				))
			} else {
				rb := requestBuilder{
					sess:        sess,
					op:          op,
					spec:        spec,
					baseVarName: baseVar,
					globalBase:  baseURL,
					paramScope:  opts.ParamScope,
					headers:     make(http.Header),
				}
				doc.Requests = append(doc.Requests, rb.build())
			}
		}
		if includeMocks {
			doc.Mocks = append(doc.Mocks, sess.buildMocks(op)...)
		}
	}

	for _, name := range slices.Sorted(maps.Keys(sess.globals)) {
		doc.Globals = append(doc.Globals, sess.globals[name])
	}

	return &Result{
		Document: doc,
		Warnings: sess.warnings,
	}, nil
}

func (s *genSession) registerGlobal(name, value string, secret bool) {
	if _, exists := s.globals[name]; exists {
		return
	}
	s.globals[name] = restfile.Variable{
		Name:     name,
		Value:    value,
		Scope:    directive.ScopeGlobal,
		Secret:   secret,
		Authored: true,
	}
}

// Claimed names ignore case, since run picks a request by name and resterm matches
// variables that way too. So getAB and getAb must differ by more.
type uniqueNames struct {
	taken map[string]bool
}

func (u *uniqueNames) claim(base string) string {
	if u.taken == nil {
		u.taken = make(map[string]bool)
	}
	v := base
	for n := 2; u.taken[vars.NameKey(v)]; n++ {
		v = fmt.Sprintf("%s_%d", base, n)
	}
	u.taken[vars.NameKey(v)] = true
	return v
}

func (s *genSession) noteWarning(message string) {
	if s.warned[message] {
		return
	}
	s.warned[message] = true
	s.warnings = append(s.warnings, message)
}

type requestBuilder struct {
	sess           *genSession
	op             model.Operation
	spec           *model.Spec
	baseVarName    string
	globalBase     string
	paramScope     ParamScope
	headers        http.Header
	varNames       uniqueNames
	variables      []restfile.Variable
	queryParams    []paramBinding
	headerParams   []paramBinding
	cookieParams   []paramBinding
	pathParams     []paramBinding
	authAPIKeys    []model.Parameter
	authQueryKeys  []authKeyBinding
	authCookieKeys []authKeyBinding
}

type authKeyBinding struct {
	name    string
	varName string
}

func (rb *requestBuilder) build() *restfile.Request {
	req := &restfile.Request{
		Metadata:  rb.buildMetadata(),
		Method:    string(rb.op.Method),
		Headers:   rb.headers,
		Settings:  make(map[string]string),
		Variables: nil,
	}

	rb.applySecurity(req)
	// A parameter variable with the base name would hide the base URL.
	rb.varNames.claim(rb.baseVarName)
	rb.processParameters()
	req.URL = rb.composeURL()

	rb.applyHeaderParameters()
	rb.applyRequestBody(req)
	rb.applyAcceptHeader(req)
	rb.applyCookieParameters()

	if len(rb.variables) > 0 {
		req.Variables = append(req.Variables, rb.variables...)
	}
	return req
}

func (rb *requestBuilder) buildMetadata() restfile.RequestMetadata {
	meta := restfile.RequestMetadata{
		Name: rb.sess.names.claim(singleLine(rb.op.EffectiveID())),
	}
	if desc := composeDescription(rb.op.Summary, rb.op.Description); desc != "" {
		meta.Description = desc
	}
	// A request file splits tags at spaces, so the words of a tag are joined with hyphens.
	for _, tag := range rb.op.Tags {
		meta.Tags = append(meta.Tags, strings.Join(strings.Fields(tag), "-"))
	}
	return meta
}

// composePath swaps each {name} of a path parameter for its variable in one
// pass, so a variable can never be read as part of a later placeholder.
func (rb *requestBuilder) composePath() string {
	refs := make(map[string]string, len(rb.pathParams))
	for _, binding := range rb.pathParams {
		refs[binding.Param.Name] = varRef(binding.VarName)
	}
	var b strings.Builder
	for path := rb.op.Path; path != ""; {
		if path[0] == '{' {
			if name, rest, ok := strings.Cut(path[1:], "}"); ok {
				if ref, found := refs[name]; found {
					b.WriteString(ref)
					path = rest
					continue
				}
			}
		}
		path = path[writeEscaped(&b, path, pathSpecial):]
	}
	return b.String()
}

func (rb *requestBuilder) composeURL() string {
	path := rb.composePath()

	if query := buildQueryString(rb.queryParams, rb.authQueryKeys); query != "" {
		path = fmt.Sprintf("%s?%s", path, query)
	}

	override := rb.op.OverrideServerURL()
	// An explicit / overrides the document server. Trimming it first would
	// make it indistinguishable from an absent override.
	if override == "/" {
		return rootRelativePath(path)
	}
	override, err := declaredServerURL(override)
	if err != nil {
		rb.sess.noteWarning(err.Error())
	}
	operationBase := cmp.Or(override, rb.globalBase)
	switch {
	case rb.globalBase != "":
		url := joinBaseAndPath(varRef(rb.baseVarName), path)
		if operationBase != "" && operationBase != rb.globalBase {
			rb.variables = append(rb.variables, restfile.Variable{
				Name:     rb.baseVarName,
				Value:    operationBase,
				Scope:    directive.ScopeRequest,
				Authored: true,
			})
		}
		return url
	case operationBase != "":
		return joinBaseAndPath(operationBase, path)
	default:
		return rootRelativePath(path)
	}
}

func (rb *requestBuilder) applyHeaderParameters() {
	for _, binding := range rb.headerParams {
		rb.headers.Add(binding.Param.Name, varRef(binding.VarName))
	}
}

func (rb *requestBuilder) applyCookieParameters() {
	parts := make([]string, 0, len(rb.cookieParams)+len(rb.authCookieKeys))
	for _, binding := range rb.cookieParams {
		parts = append(parts, fmt.Sprintf("%s=%s", binding.Param.Name, varRef(binding.VarName)))
	}
	for _, key := range rb.authCookieKeys {
		parts = append(parts, key.name+"="+varRef(key.varName))
	}
	if len(parts) == 0 {
		return
	}
	rb.headers.Add(headerCookie, strings.Join(parts, "; "))
}

func (rb *requestBuilder) applyRequestBody(req *restfile.Request) {
	body := rb.op.RequestBody
	if body == nil || len(body.MediaTypes) == 0 {
		return
	}

	media := selectRequestMedia(body.MediaTypes)
	if media == nil {
		return
	}

	example, ok := rb.resolveMediaExample(media)
	if !ok {
		return
	}
	contentType, validContentType := safeContentType(media.ContentType)
	if !validContentType {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s has an invalid content type %q; Content-Type was omitted",
			rb.op.EffectiveID(),
			media.ContentType,
		))
	}

	text, headerCT, ok := rb.encodeBody(media, contentType, example)
	if !ok {
		return
	}
	if kind, unsafe := unsafeBodyText(text); unsafe {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %q body example has a %s. Example ignored",
			rb.op.EffectiveID(),
			kind,
		))
		return
	}
	text, err := restwriter.CheckRequestBody(text, cmp.Or(req.Headers.Get(headerContentType), headerCT))
	if err != nil {
		rb.sess.noteWarning(fmt.Sprintf("request %q %v. Example ignored", rb.op.EffectiveID(), err))
		return
	}
	req.Body = restfile.BodySource{
		Text:     text,
		MimeType: headerCT,
	}

	if req.Headers.Get(headerContentType) == "" && headerCT != "" {
		req.Headers.Set(headerContentType, headerCT)
	}
}

func (rb *requestBuilder) applyAcceptHeader(req *restfile.Request) {
	if req.Headers.Get(headerAccept) != "" {
		return
	}
	rawContentType, ok := selectResponseContentType(rb.op.Responses)
	if !ok {
		return
	}
	contentType, valid := safeContentType(rawContentType)
	if !valid {
		rb.sess.noteWarning(fmt.Sprintf(
			"request %s has an invalid response content type %q; Accept was omitted",
			rb.op.EffectiveID(),
			rawContentType,
		))
		return
	}
	if contentType == "" {
		return
	}
	req.Headers.Set(headerAccept, contentType)
}

func (rb *requestBuilder) resolveMediaExample(media *model.MediaType) (model.Example, bool) {
	if len(media.Examples) > 0 && media.Examples[0].HasValue {
		return media.Examples[0], true
	}
	value, ok := sample(media.Schema, sampleRequest)
	if !ok {
		return model.Example{}, false
	}
	return model.Example{Value: value, HasValue: true}, true
}

func selectRequestMedia(media []model.MediaType) *model.MediaType {
	if len(media) == 0 {
		return nil
	}
	bestIdx := 0
	bestRank := requestMediaRank[classifyMedia(media[0].ContentType)]
	for i := 1; i < len(media); i++ {
		rank := requestMediaRank[classifyMedia(media[i].ContentType)]
		if rank < bestRank {
			bestRank = rank
			bestIdx = i
		}
	}
	return &media[bestIdx]
}

func selectResponseContentType(responses []model.Response) (string, bool) {
	if len(responses) == 0 {
		return "", false
	}
	bestScore := -1
	selected := ""
	for _, resp := range responses {
		if len(resp.MediaTypes) == 0 {
			continue
		}
		statusScore := responseStatusScore(resp.StatusCode)
		for _, mt := range resp.MediaTypes {
			score := statusScore + responseMediaBonus[classifyMedia(mt.ContentType)]
			if score > bestScore {
				bestScore = score
				selected = mt.ContentType
			}
		}
	}
	if selected == "" {
		return "", false
	}
	return selected, true
}

// Lower 2xx codes score higher, so 200 wins over 201.
func responseStatusScore(code string) int {
	if code == defaultResponseCode {
		return statusScoreDefault
	}
	if len(code) == statusCodeLen {
		if numeric, err := strconv.Atoi(code); err == nil {
			if numeric >= http.StatusOK && numeric < http.StatusMultipleChoices {
				return statusScore2xxBase + (http.StatusMultipleChoices - numeric)
			}
			return statusScoreNon2xx
		}
	}
	return 0
}

func rootRelativePath(path string) string {
	// A leading // replaces the host during URL resolution. A dot segment
	// keeps both slashes in the path and resolves away.
	if strings.HasPrefix(path, "//") {
		return "/." + path
	}
	return path
}

func joinBaseAndPath(base, path string) string {
	if base == "" {
		return path
	}
	trimmedBase := strings.TrimRight(base, "/")
	if path == "" {
		return trimmedBase
	}
	if strings.HasPrefix(path, "/") {
		return trimmedBase + path
	}
	return trimmedBase + "/" + path
}

func composeDescription(summary, description string) string {
	summary = strings.TrimSpace(summary)
	description = strings.TrimSpace(description)
	switch {
	case summary == "":
		return description
	case description == "":
		return summary
	default:
		return summary + "\n" + description
	}
}

// DeclaredBaseURL returns the value a file with requests declares for the base URL
// variable, and requests reference the variable only when it is not "". The error is
// the warning for a server the file must ignore.
func DeclaredBaseURL(spec *model.Spec, serverIdx int) (string, error) {
	return declaredServerURL(spec.ServerURL(serverIdx))
}

func declaredServerURL(u string) (string, error) {
	// The path supplies its own slash, so a server of / needs no prefix.
	u = strings.TrimRight(u, "/")
	if !declarable(u) {
		return "", fmt.Errorf("server URL %q %s. Server ignored", u, notDeclarable)
	}
	return u, nil
}

// notDeclarable ends the warning for a value declarable refuses.
const notDeclarable = "has a template, an env: reference or a line break"

// declarable reports whether a spec value can go into the file as written. The
// file expands {{ }} when it sends a request, reads a declared env: value from
// the OS, and ends a line at a line break.
func declarable(v string) bool {
	_, env := vars.EnvRefKey(v)
	return !env && !vars.HasPlaceholder(v) && !strings.ContainsAny(v, "\r\n")
}

func stringifySample(value any, pretty bool) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		// Sprint writes large and small floats with an exponent, which a URL
		// or form field would carry as written.
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int, int64, uint64, bool:
		return fmt.Sprint(v)
	}

	var data []byte
	var err error
	if pretty {
		data, err = json.MarshalIndent(value, "", prettyIndent)
	} else {
		data, err = json.Marshal(value)
	}
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}
