package parser

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	hbase "github.com/pb33f/libopenapi/datamodel/high/base"
	h3 "github.com/pb33f/libopenapi/datamodel/high/v3"
	"github.com/pb33f/libopenapi/orderedmap"
	yaml "go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	defaultResponseCode     = "default"
	oasMinMajorOptionalResp = 3
	oasMinMinorOptionalResp = 1
)

type Options struct {
	ResolveExternalRefs bool
	Headers             http.Header
}

type Result struct {
	Spec     *model.Spec
	Warnings []string
}

type Loader struct {
	Client *http.Client
}

func (l Loader) Parse(ctx context.Context, src string, opts Options) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	srcURL, _ := ParseSpecURL(src)
	doc, finalURL, err := l.loadDoc(ctx, src, srcURL, opts)
	if err != nil {
		return nil, fmt.Errorf("load OpenAPI spec: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c := &converter{
		doc:     doc,
		srcURL:  finalURL,
		schemas: make(map[*yaml.Node]*model.SchemaRef),
	}
	var spec *model.Spec
	if doc.v2 != nil {
		spec, err = c.swagger2(ctx)
	} else {
		spec, err = c.openAPI3(ctx)
	}
	if err != nil {
		return nil, err
	}

	if finalURL != nil {
		resolveRelativeServers(spec, finalURL)
	}
	return &Result{Spec: spec, Warnings: c.warnings}, nil
}

type converter struct {
	doc      parsedDoc
	srcURL   *url.URL
	schemas  map[*yaml.Node]*model.SchemaRef
	warnings []string
}

func (c *converter) warn(format string, args ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

func (c *converter) openAPI3(ctx context.Context) (*model.Spec, error) {
	doc := c.doc.v3
	spec := &model.Spec{
		SpecVersion: c.doc.specVersion,
		Tags:        convertTags(doc.Tags),
		Servers:     convertServers(doc.Servers),
	}
	applySpecInfo(spec, doc.Info)
	if doc.Components != nil {
		spec.SecuritySchemes = c.securitySchemes(doc.Components.SecuritySchemes)
	}
	ops, err := c.operations(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateOps(ops, c.doc.specVersion); err != nil {
		return nil, fmt.Errorf("validate OpenAPI spec: %w", err)
	}
	spec.Operations = ops
	return spec, nil
}

func applySpecInfo(spec *model.Spec, info *hbase.Info) {
	if info == nil {
		return
	}
	spec.Title = info.Title
	spec.Version = info.Version
	spec.Description = info.Description
}

func convertTags(tags []*hbase.Tag) []model.Tag {
	if len(tags) == 0 {
		return nil
	}
	out := make([]model.Tag, 0, len(tags))
	for _, t := range tags {
		if t == nil || strings.TrimSpace(t.Name) == "" {
			continue
		}
		out = append(out, model.Tag{
			Name:        strings.TrimSpace(t.Name),
			Description: t.Description,
		})
	}
	return out
}

func validateOps(ops []model.Operation, specVersion string) error {
	if isOAS31OrNewer(specVersion) {
		return nil
	}
	var errs []error
	for _, op := range ops {
		if len(op.Responses) > 0 {
			continue
		}
		errs = append(
			errs,
			fmt.Errorf("%s %s: operation must define at least one response", op.Method, op.Path),
		)
	}
	return errors.Join(errs...)
}

func isOAS31OrNewer(specVersion string) bool {
	majStr, rest, ok := strings.Cut(strings.TrimSpace(specVersion), ".")
	if !ok {
		return false
	}
	minStr, _, _ := strings.Cut(rest, ".")
	major, err1 := strconv.Atoi(majStr)
	minor, err2 := strconv.Atoi(minStr)
	if err1 != nil || err2 != nil {
		return false
	}
	return major > oasMinMajorOptionalResp ||
		(major == oasMinMajorOptionalResp && minor >= oasMinMinorOptionalResp)
}

func (c *converter) operations(ctx context.Context) ([]model.Operation, error) {
	if c.doc.v3.Paths == nil {
		return nil, nil
	}
	var ops []model.Operation
	for path, item := range sorted(c.doc.v3.Paths.PathItems) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item == nil {
			continue
		}
		for _, ent := range collectPathOps(item) {
			if ent.op != nil {
				ops = append(ops, c.operation(path, ent.method, ent.op, item))
			}
		}
	}
	return ops, nil
}

type opEnt struct {
	method model.HTTPMethod
	op     *h3.Operation
}

func collectPathOps(item *h3.PathItem) []opEnt {
	out := []opEnt{
		{method: model.MethodGet, op: item.Get},
		{method: model.MethodPut, op: item.Put},
		{method: model.MethodPost, op: item.Post},
		{method: model.MethodDelete, op: item.Delete},
		{method: model.MethodOptions, op: item.Options},
		{method: model.MethodHead, op: item.Head},
		{method: model.MethodPatch, op: item.Patch},
		{method: model.MethodTrace, op: item.Trace},
		{method: model.MethodQuery, op: item.Query},
	}

	// libopenapi leaves PathItem.AdditionalOperations empty, so they come from the low model.
	extra := make(map[string]*h3.Operation)
	for key, ref := range item.GoLow().AdditionalOperations.Value.FromOldest() {
		name := strings.ToUpper(strings.TrimSpace(key.Value))
		if name == "" || ref.Value == nil {
			continue
		}
		if _, ok := extra[name]; !ok {
			extra[name] = h3.NewOperation(ref.Value)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		out = append(out, opEnt{method: model.HTTPMethod(name), op: extra[name]})
	}
	return out
}

func (c *converter) operation(
	path string,
	method model.HTTPMethod,
	raw *h3.Operation,
	item *h3.PathItem,
) model.Operation {
	// Document servers stay on Spec.Servers, so only real overrides land here.
	servers := raw.Servers
	if len(servers) == 0 {
		servers = item.Servers
	}
	op := model.Operation{
		ID:          raw.OperationId,
		Method:      method,
		Path:        path,
		Summary:     raw.Summary,
		Description: raw.Description,
		Tags:        slices.Clone(raw.Tags),
		Deprecated:  boolVal(raw.Deprecated),
		Servers:     convertServers(servers),
		Parameters:  c.parameters(item.Parameters, raw.Parameters),
		RequestBody: c.requestBody(raw.RequestBody),
		Responses:   c.responses(raw.Responses),
	}
	op.Security, op.SecurityOptional = resolveSecurity(raw.Security, c.doc.v3.Security, raw.Security != nil)
	return op
}

func convertServers(servers []*h3.Server) []model.Server {
	if len(servers) == 0 {
		return nil
	}

	out := make([]model.Server, 0, len(servers))
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		out = append(out, model.Server{
			URL:         resolveServerURL(srv),
			Description: srv.Description,
		})
	}
	return out
}

func resolveServerURL(server *h3.Server) string {
	out := server.URL
	for key, v := range sorted(server.Variables) {
		if v == nil {
			continue
		}
		rep := strings.TrimSpace(v.Default)
		if rep == "" && len(v.Enum) > 0 {
			rep = v.Enum[0]
		}
		out = strings.ReplaceAll(out, "{"+key+"}", rep)
	}
	return out
}

func (c *converter) parameters(base, own []*h3.Parameter) []model.Parameter {
	merged := make(map[string]model.Parameter)
	headers := make(map[string]string)
	for _, p := range slices.Concat(base, own) {
		if p == nil || isReservedHeaderParam(p.In, p.Name) {
			continue
		}
		loc := strings.ToLower(p.In)
		key := loc + ":" + p.Name
		if loc == string(model.InHeader) {
			// Header names ignore case, so a later one replaces one that differs only in case.
			lower := strings.ToLower(p.Name)
			delete(merged, headers[lower])
			headers[lower] = key
		}
		merged[key] = c.parameter(p)
	}

	if len(merged) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(merged))
	out := make([]model.Parameter, 0, len(keys))
	for _, key := range keys {
		out = append(out, merged[key])
	}
	return out
}

// isReservedHeaderParam reports the header parameters OpenAPI 3 says to ignore.
func isReservedHeaderParam(in, name string) bool {
	if !strings.EqualFold(strings.TrimSpace(in), string(model.InHeader)) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "accept", "content-type", "authorization":
		return true
	default:
		return false
	}
}

func (c *converter) parameter(p *h3.Parameter) model.Parameter {
	loc := model.ParameterLocation(p.In)
	style := parameterStyle(p.Style, loc)
	param := model.Parameter{
		Name:        p.Name,
		Location:    loc,
		Description: p.Description,
		Required:    boolVal(p.Required),
		Style:       style,
		Explode:     style == model.StyleForm,
		Example:     c.example(p.Example, p.Examples, "parameter"),
	}
	if p.Explode != nil {
		param.Explode = *p.Explode
	}

	if p.Schema != nil {
		param.Schema = c.schemaRef(p.Schema)
		if !param.Example.HasValue {
			if ex, ok := schemaExample(param.Schema); ok {
				param.Example = ex
			}
		}
		return param
	}

	for ct, mt := range sorted(p.Content) {
		if media, ok := c.mediaType(ct, mt); ok {
			param.ContentType = media.ContentType
			param.Schema = media.Schema
			if !param.Example.HasValue && len(media.Examples) > 0 {
				param.Example = media.Examples[0]
			}
			break
		}
	}
	return param
}

func parameterStyle(raw string, loc model.ParameterLocation) model.ParameterStyle {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		if loc == model.InPath || loc == model.InHeader {
			return model.StyleSimple
		}
		return model.StyleForm
	case "form":
		return model.StyleForm
	case "simple":
		return model.StyleSimple
	case "deepobject":
		return model.StyleDeepObject
	case "spacedelimited":
		return model.StyleSpaceDelimited
	case "pipedelimited":
		return model.StylePipeDelimited
	default:
		return model.ParameterStyle(strings.TrimSpace(raw))
	}
}

func (c *converter) example(
	exp *yaml.Node,
	exs *orderedmap.Map[string, *hbase.Example],
	ctx string,
) model.Example {
	if examples := c.examples(exp, exs, ctx); len(examples) > 0 {
		return examples[0]
	}
	return model.Example{}
}

func (c *converter) examples(
	exp *yaml.Node,
	exs *orderedmap.Map[string, *hbase.Example],
	ctx string,
) []model.Example {
	if exp != nil {
		if val, ok := c.decode(exp, ctx+" explicit example"); ok {
			return []model.Example{{Value: val, HasValue: true}}
		}
	}
	if orderedmap.Len(exs) == 0 {
		return nil
	}

	out := make([]model.Example, 0, orderedmap.Len(exs))
	for name, ex := range exs.FromOldest() {
		if ex == nil {
			continue
		}
		example, ok := c.exampleObject(ex, ctx+" example "+name)
		if !ok {
			if ex.ExternalValue != "" {
				c.warn("OpenAPI compatibility: %s example %q uses externalValue; example ignored", ctx, name)
			}
			continue
		}
		example.Name = name
		example.Summary = ex.Summary
		out = append(out, example)
	}
	return out
}

func (c *converter) exampleObject(ex *hbase.Example, ctx string) (model.Example, bool) {
	switch {
	case ex.Value != nil:
		value, ok := c.decode(ex.Value, ctx+" example value")
		return model.Example{Value: value, HasValue: ok}, ok
	case ex.DataValue != nil:
		value, ok := c.decode(ex.DataValue, ctx+" data value")
		return model.Example{Value: value, HasValue: ok}, ok
	case ex.SerializedValue != "":
		return model.Example{Value: ex.SerializedValue, HasValue: true, Serialized: true}, true
	default:
		return model.Example{}, false
	}
}

func schemaExample(ref *model.SchemaRef) (model.Example, bool) {
	if ref == nil || ref.Node == nil {
		return model.Example{}, false
	}
	return ref.Node.ExplicitExample()
}

func (c *converter) requestBody(rb *h3.RequestBody) *model.RequestBody {
	if rb == nil {
		return nil
	}
	out := &model.RequestBody{
		Description: rb.Description,
		Required:    boolVal(rb.Required),
	}
	for ct, mt := range sorted(rb.Content) {
		if media, ok := c.mediaType(ct, mt); ok {
			out.MediaTypes = append(out.MediaTypes, media)
		}
	}
	return out
}

func (c *converter) mediaType(contentType string, mt *h3.MediaType) (model.MediaType, bool) {
	if mt == nil {
		return model.MediaType{}, false
	}

	media := model.MediaType{
		ContentType: contentType,
		Examples:    c.examples(mt.Example, mt.Examples, "media type"),
	}
	sch := mt.Schema
	if sch == nil {
		sch = mt.ItemSchema
	}
	if sch != nil {
		media.Schema = c.schemaRef(sch)
		if len(media.Examples) == 0 {
			if ex, ok := schemaExample(media.Schema); ok {
				media.Examples = []model.Example{ex}
			}
		}
	}
	return media, true
}

func (c *converter) responses(responses *h3.Responses) []model.Response {
	if responses == nil {
		return nil
	}
	var out []model.Response
	for code, raw := range responseCodes(responses.Codes, responses.Default) {
		resp := model.Response{
			StatusCode:  code,
			Description: raw.Description,
			Headers:     c.responseHeaders(raw.Headers),
		}
		for ct, mt := range sorted(raw.Content) {
			if media, ok := c.mediaType(ct, mt); ok {
				resp.MediaTypes = append(resp.MediaTypes, media)
			}
		}
		out = append(out, resp)
	}
	return out
}

func (c *converter) responseHeaders(headers *orderedmap.Map[string, *h3.Header]) []model.Header {
	var out []model.Header
	for name, raw := range sorted(headers) {
		if raw == nil {
			continue
		}
		header := model.Header{
			Name:        name,
			Description: raw.Description,
			Example:     c.example(raw.Example, raw.Examples, "response header "+name),
		}
		if raw.Schema != nil {
			header.Schema = c.schemaRef(raw.Schema)
			if !header.Example.HasValue {
				if ex, ok := schemaExample(header.Schema); ok {
					header.Example = ex
				}
			}
		} else {
			for ct, mt := range sorted(raw.Content) {
				if media, ok := c.mediaType(ct, mt); ok {
					header.Schema = media.Schema
					if !header.Example.HasValue && len(media.Examples) > 0 {
						header.Example = media.Examples[0]
					}
					break
				}
			}
		}
		out = append(out, header)
	}
	return out
}

func resolveSecurity(
	opSec, docSec []*hbase.SecurityRequirement,
	opDeclared bool,
) ([]model.SecurityRequirementSet, bool) {
	src := docSec
	if opDeclared {
		src = opSec
	}
	var out []model.SecurityRequirementSet
	optional := false
	for _, req := range src {
		if req == nil || orderedmap.Len(req.Requirements) == 0 {
			optional = true
			continue
		}
		set := make(model.SecurityRequirementSet, 0, orderedmap.Len(req.Requirements))
		for name, scopes := range sorted(req.Requirements) {
			set = append(set, model.SecurityRequirement{
				SchemeName: name,
				Scopes:     slices.Clone(scopes),
			})
		}
		out = append(out, set)
	}
	return out, optional
}

func (c *converter) securitySchemes(
	raw *orderedmap.Map[string, *h3.SecurityScheme],
) map[string]model.SecurityScheme {
	if orderedmap.Len(raw) == 0 {
		return nil
	}

	out := make(map[string]model.SecurityScheme, orderedmap.Len(raw))
	for name, sec := range raw.FromOldest() {
		if sec == nil {
			continue
		}
		entry := model.SecurityScheme{
			Type:             model.SecuritySchemeType(sec.Type),
			Subtype:          strings.ToLower(sec.Scheme),
			Name:             sec.Name,
			In:               model.ParameterLocation(strings.ToLower(sec.In)),
			Description:      sec.Description,
			OpenIDConnectURL: sec.OpenIdConnectUrl,
		}
		if strings.EqualFold(sec.Type, string(model.SecurityOAuth2)) {
			entry.OAuthFlows = convertOAuthFlows(sec.Flows)
			if sec.Flows != nil && sec.Flows.Device != nil {
				c.warn(
					"OpenAPI compatibility: oauth2 device flow in security scheme %q is not supported; flow ignored.",
					name,
				)
			}
		}
		out[name] = entry
	}
	return out
}

func convertOAuthFlows(flows *h3.OAuthFlows) []model.OAuthFlow {
	if flows == nil {
		return nil
	}

	var out []model.OAuthFlow
	add := func(flow *h3.OAuthFlow, typ model.OAuthFlowType) {
		if flow == nil {
			return
		}
		out = append(out, model.OAuthFlow{
			Type:             typ,
			AuthorizationURL: flow.AuthorizationUrl,
			TokenURL:         flow.TokenUrl,
			Scopes:           mapKeys(flow.Scopes),
		})
	}

	add(flows.Implicit, model.OAuthFlowImplicit)
	add(flows.Password, model.OAuthFlowPassword)
	add(flows.ClientCredentials, model.OAuthFlowClientCredentials)
	add(flows.AuthorizationCode, model.OAuthFlowAuthorizationCode)
	return out
}

func mapKeys[V any](m *orderedmap.Map[string, V]) []string {
	return slices.Sorted(m.KeysFromOldest())
}

// sorted yields m by key, so the output does not depend on file order.
func sorted[V any](m *orderedmap.Map[string, V]) iter.Seq2[string, V] {
	return func(yield func(string, V) bool) {
		for _, k := range mapKeys(m) {
			if !yield(k, m.GetOrZero(k)) {
				return
			}
		}
	}
}

func responseCodes[R any](codes *orderedmap.Map[string, *R], def *R) iter.Seq2[string, *R] {
	return func(yield func(string, *R) bool) {
		keys := mapKeys(codes)
		if def != nil {
			keys = append(keys, defaultResponseCode)
			slices.Sort(keys)
		}
		for _, code := range keys {
			raw := def
			if code != defaultResponseCode {
				raw = codes.GetOrZero(code)
			}
			if raw != nil && !yield(code, raw) {
				return
			}
		}
	}
}

func boolVal(ptr *bool) bool {
	if ptr == nil {
		return false
	}
	return *ptr
}
