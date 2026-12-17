package parser

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"

	h2 "github.com/pb33f/libopenapi/datamodel/high/v2"
	"github.com/pb33f/libopenapi/orderedmap"
	"go.yaml.in/yaml/v4"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	v2SchemeHTTP      = "http"
	v2SchemeHTTPS     = "https"
	v2ParamInBody     = "body"
	v2ParamInFormData = "formdata"
	v2TypeFile        = "file"
	v2FormatBinary    = "binary"
	v2SecurityBasic   = "basic"
	v2SecurityAPIKey  = "apikey"
	v2SecurityOAuth2  = "oauth2"
	v2KeySecurity     = "security"
	v2KeyConsumes     = "consumes"
	v2KeyProduces     = "produces"
	v2CollectionMulti = "multi"
	v2CollectionTSV   = "tsv"
)

func (c *converter) swagger2(ctx context.Context) (*model.Spec, error) {
	doc := c.doc.v2
	spec := &model.Spec{
		SpecVersion: c.doc.specVersion,
		Tags:        convertTags(doc.Tags),
		Servers:     convertV2Servers(doc.Schemes, doc.Host, doc.BasePath, c.srcURL),
	}
	applySpecInfo(spec, doc.Info)
	if doc.SecurityDefinitions != nil {
		spec.SecuritySchemes = c.v2SecuritySchemes(doc.SecurityDefinitions.Definitions)
	}

	ops, err := c.v2Operations(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateOps(ops, c.doc.specVersion); err != nil {
		return nil, fmt.Errorf("validate Swagger 2.0 spec: %w", err)
	}
	spec.Operations = ops
	return spec, nil
}

func effectiveV2Host(host string, srcURL *url.URL) string {
	if h := strings.TrimSpace(host); h != "" {
		return h
	}
	if srcURL != nil {
		return strings.TrimSpace(srcURL.Host)
	}
	return ""
}

func convertV2Servers(
	schemes []string,
	host, basePath string,
	srcURL *url.URL,
) []model.Server {
	host = effectiveV2Host(host, srcURL)
	basePath = strings.TrimSpace(basePath)
	if basePath != "" && !strings.HasPrefix(basePath, "/") {
		basePath = "/" + basePath
	}

	if host == "" {
		if basePath != "" {
			return []model.Server{{URL: basePath}}
		}
		return nil
	}

	httpSchemes := filterV2HTTPSchemes(schemes)
	if len(httpSchemes) == 0 {
		fallback := v2SchemeHTTPS
		if srcURL != nil &&
			(strings.EqualFold(srcURL.Scheme, v2SchemeHTTP) || strings.EqualFold(srcURL.Scheme, v2SchemeHTTPS)) {
			fallback = strings.ToLower(srcURL.Scheme)
		}
		httpSchemes = []string{fallback}
	}

	out := make([]model.Server, 0, len(httpSchemes))
	for _, sc := range httpSchemes {
		u := sc + "://" + host
		if basePath != "" && basePath != "/" {
			u += strings.TrimRight(basePath, "/")
		}
		out = append(out, model.Server{URL: u})
	}
	return out
}

func filterV2HTTPSchemes(schemes []string) []string {
	var hasHTTPS, hasHTTP bool
	for _, s := range schemes {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case v2SchemeHTTPS:
			hasHTTPS = true
		case v2SchemeHTTP:
			hasHTTP = true
		}
	}
	var out []string
	if hasHTTPS {
		out = append(out, v2SchemeHTTPS)
	}
	if hasHTTP {
		out = append(out, v2SchemeHTTP)
	}
	return out
}

func (c *converter) v2Operations(ctx context.Context) ([]model.Operation, error) {
	if c.doc.v2.Paths == nil {
		return nil, nil
	}
	var ops []model.Operation
	for path, item := range sorted(c.doc.v2.Paths.PathItems) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item == nil {
			continue
		}
		for _, ent := range collectV2PathOps(item) {
			if ent.op != nil {
				ops = append(ops, c.v2Operation(path, ent, item.Parameters))
			}
		}
	}
	return ops, nil
}

type v2OpEnt struct {
	method model.HTTPMethod
	op     *h2.Operation
	node   *yaml.Node
}

func collectV2PathOps(item *h2.PathItem) []v2OpEnt {
	low := item.GoLow()
	return []v2OpEnt{
		{method: model.MethodGet, op: item.Get, node: low.Get.ValueNode},
		{method: model.MethodPut, op: item.Put, node: low.Put.ValueNode},
		{method: model.MethodPost, op: item.Post, node: low.Post.ValueNode},
		{method: model.MethodDelete, op: item.Delete, node: low.Delete.ValueNode},
		{method: model.MethodOptions, op: item.Options, node: low.Options.ValueNode},
		{method: model.MethodHead, op: item.Head, node: low.Head.ValueNode},
		{method: model.MethodPatch, op: item.Patch, node: low.Patch.ValueNode},
	}
}

func (c *converter) v2Operation(path string, ent v2OpEnt, base []*h2.Parameter) model.Operation {
	doc, raw := c.doc.v2, ent.op
	op := model.Operation{
		ID:          raw.OperationId,
		Method:      ent.method,
		Path:        path,
		Summary:     raw.Summary,
		Description: raw.Description,
		Tags:        slices.Clone(raw.Tags),
		Deprecated:  raw.Deprecated,
	}

	if httpSchemes := filterV2HTTPSchemes(raw.Schemes); len(httpSchemes) > 0 {
		if host := effectiveV2Host(doc.Host, c.srcURL); host != "" {
			op.Servers = convertV2Servers(httpSchemes, host, doc.BasePath, c.srcURL)
		}
	}

	// libopenapi drops empty consumes, produces and security lists, so the YAML decides.
	consumes := resolveV2MediaList(raw.Consumes, doc.Consumes, hasYAMLKey(ent.node, v2KeyConsumes))
	produces := resolveV2MediaList(raw.Produces, doc.Produces, hasYAMLKey(ent.node, v2KeyProduces))

	op.Parameters, op.RequestBody = c.v2Parameters(string(ent.method)+" "+path, base, raw.Parameters, consumes)
	op.Responses = c.v2Responses(raw.Responses, produces)
	op.Security, op.SecurityOptional = resolveSecurity(raw.Security, doc.Security, hasYAMLKey(ent.node, v2KeySecurity))
	return op
}

func resolveV2MediaList(opList, docList []string, opDeclared bool) []string {
	src := docList
	if opDeclared {
		src = opList
	}
	if len(src) == 0 {
		return nil
	}
	out := make([]string, 0, len(src))
	for _, ct := range src {
		ct = strings.TrimSpace(ct)
		if ct == "" || slices.Contains(out, ct) {
			continue
		}
		out = append(out, ct)
	}
	return out
}

func hasYAMLKey(n *yaml.Node, key string) bool {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n == nil || n.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return true
		}
	}
	return false
}

func (c *converter) v2Parameters(
	op string,
	base, own []*h2.Parameter,
	consumes []string,
) ([]model.Parameter, *model.RequestBody) {
	merged := make(map[string]*h2.Parameter)
	headers := make(map[string]string)
	for _, p := range slices.Concat(base, own) {
		if p == nil {
			continue
		}
		loc := strings.ToLower(strings.TrimSpace(p.In))
		key := loc + ":" + p.Name
		switch loc {
		case v2ParamInBody:
			// Swagger 2.0 allows one body parameter, so the operation's wins whatever its name.
			key = v2ParamInBody + ":"
		case string(model.InHeader):
			// Header names ignore case, so a later one replaces one that differs only in case.
			lower := strings.ToLower(p.Name)
			delete(merged, headers[lower])
			headers[lower] = key
		}
		merged[key] = p
	}
	if len(merged) == 0 {
		return nil, nil
	}

	var params []model.Parameter
	var bodyParam *h2.Parameter
	var formParams []*h2.Parameter
	for _, k := range slices.Sorted(maps.Keys(merged)) {
		p := merged[k]
		switch strings.ToLower(strings.TrimSpace(p.In)) {
		case v2ParamInBody:
			bodyParam = p
		case v2ParamInFormData:
			if p.CollectionFormat != "" && !strings.EqualFold(p.CollectionFormat, v2CollectionMulti) {
				c.warn(
					"Swagger 2.0 compatibility: %s form field %q uses collectionFormat %s. Form bodies ignore it.",
					op,
					p.Name,
					p.CollectionFormat,
				)
			}
			formParams = append(formParams, p)
		default:
			if strings.EqualFold(p.CollectionFormat, v2CollectionTSV) {
				c.warn(
					"Swagger 2.0 compatibility: %s parameter %q uses collectionFormat tsv. Values are joined with commas.",
					op,
					p.Name,
				)
			}
			params = append(params, c.v2Param(p))
		}
	}

	switch {
	case bodyParam != nil:
		if len(formParams) > 0 {
			c.warn(
				"Swagger 2.0 compatibility: %s declares formData parameters next to a body parameter. They are ignored.",
				op,
			)
		}
		return params, c.v2BodyParam(bodyParam, consumes)
	case len(formParams) > 0:
		return params, c.v2FormParams(formParams, consumes)
	default:
		return params, nil
	}
}

func (c *converter) v2Param(p *h2.Parameter) model.Parameter {
	style, explode := mapV2CollectionFormat(p.CollectionFormat, p.In)
	schRef := c.v2ParamSchema(p)
	param := model.Parameter{
		Name:        p.Name,
		Location:    model.ParameterLocation(strings.ToLower(strings.TrimSpace(p.In))),
		Description: p.Description,
		Required:    boolVal(p.Required),
		Style:       style,
		Explode:     explode,
		Schema:      schRef,
	}
	if ex, ok := schemaExample(schRef); ok {
		param.Example = ex
	}
	return param
}

func (c *converter) v2ParamSchema(p *h2.Parameter) *model.SchemaRef {
	if p.Schema != nil {
		return c.schemaRef(p.Schema)
	}
	sch := &model.Schema{
		Description: p.Description,
		Format:      p.Format,
		Pattern:     p.Pattern,
		Enum:        c.decodeAll(p.Enum, "swagger2 parameter enum"),
	}
	if strings.EqualFold(strings.TrimSpace(p.Type), v2TypeFile) {
		sch.Types = []model.SchemaType{model.TypeString}
		sch.Format = v2FormatBinary
	} else {
		sch.Types = schemaTypes(p.Type)
	}
	if def, ok := c.decode(p.Default, "swagger2 parameter default"); ok {
		sch.Default = def
		sch.HasDefault = true
	}
	if p.Minimum != nil {
		v := float64(*p.Minimum)
		if boolVal(p.ExclusiveMinimum) {
			sch.ExclusiveMin = &v
		} else {
			sch.Min = &v
		}
	}
	if p.Maximum != nil {
		v := float64(*p.Maximum)
		if boolVal(p.ExclusiveMaximum) {
			sch.ExclusiveMax = &v
		} else {
			sch.Max = &v
		}
	}
	if p.Items != nil {
		sch.Items = c.v2Items(p.Items)
	}
	return &model.SchemaRef{Node: sch}
}

func (c *converter) v2Items(it *h2.Items) *model.SchemaRef {
	sch := &model.Schema{
		Types:   schemaTypes(it.Type),
		Format:  it.Format,
		Pattern: it.Pattern,
		Enum:    c.decodeAll(it.Enum, "swagger2 items enum"),
	}
	if def, ok := c.decode(it.Default, "swagger2 items default"); ok {
		sch.Default = def
		sch.HasDefault = true
	}
	if it.Items != nil {
		sch.Items = c.v2Items(it.Items)
	}
	return &model.SchemaRef{Node: sch}
}

func mapV2CollectionFormat(cf, in string) (style model.ParameterStyle, explode bool) {
	switch strings.ToLower(strings.TrimSpace(cf)) {
	case v2CollectionMulti:
		return model.StyleForm, true
	case "ssv":
		return model.StyleSpaceDelimited, false
	case "pipes":
		return model.StylePipeDelimited, false
	default:
		// Swagger 2.0 defaults collectionFormat to "csv" when omitted.
		if strings.EqualFold(strings.TrimSpace(in), string(model.InQuery)) {
			return model.StyleForm, false
		}
		return model.StyleSimple, false
	}
}

func (c *converter) v2BodyParam(p *h2.Parameter, consumes []string) *model.RequestBody {
	if len(consumes) == 0 {
		consumes = []string{model.MediaTypeJSON}
	}
	schRef := c.schemaRef(p.Schema)
	var exs []model.Example
	if ex, ok := schemaExample(schRef); ok {
		exs = []model.Example{ex}
	}

	mts := make([]model.MediaType, 0, len(consumes))
	for _, ct := range consumes {
		mts = append(mts, model.MediaType{
			ContentType: ct,
			Schema:      schRef,
			Examples:    slices.Clone(exs),
		})
	}
	return &model.RequestBody{
		Description: p.Description,
		Required:    boolVal(p.Required),
		MediaTypes:  mts,
	}
}

func (c *converter) v2FormParams(params []*h2.Parameter, consumes []string) *model.RequestBody {
	props := make(map[string]*model.SchemaRef, len(params))
	var required []string
	hasFile := false
	for _, p := range params {
		if strings.EqualFold(strings.TrimSpace(p.Type), v2TypeFile) {
			hasFile = true
		}
		if boolVal(p.Required) {
			required = append(required, p.Name)
		}
		props[p.Name] = c.v2ParamSchema(p)
	}

	ct := model.MediaTypeFormURLEncoded
	if hasFile {
		ct = model.MediaTypeMultipartForm
	} else {
		for _, m := range consumes {
			lc := strings.ToLower(m)
			if strings.HasPrefix(lc, model.MediaTypeMultipartForm) {
				ct = model.MediaTypeMultipartForm
				break
			}
			if strings.HasPrefix(lc, model.MediaTypeFormURLEncoded) {
				ct = model.MediaTypeFormURLEncoded
				break
			}
		}
	}

	return &model.RequestBody{
		Required: len(required) > 0,
		MediaTypes: []model.MediaType{{
			ContentType: ct,
			Schema: &model.SchemaRef{Node: &model.Schema{
				Types:      []model.SchemaType{model.TypeObject},
				Properties: props,
				Required:   required,
			}},
		}},
	}
}

func (c *converter) v2Responses(responses *h2.Responses, produces []string) []model.Response {
	if responses == nil {
		return nil
	}
	var out []model.Response
	for code, raw := range responseCodes(responses.Codes, responses.Default) {
		out = append(out, model.Response{
			StatusCode:  code,
			Description: raw.Description,
			Headers:     c.v2ResponseHeaders(raw.Headers),
			MediaTypes:  c.v2ResponseMedia(raw, produces),
		})
	}
	return out
}

func (c *converter) v2ResponseMedia(raw *h2.Response, produces []string) []model.MediaType {
	schRef := c.schemaRef(raw.Schema)
	var exampleMap map[string]model.Example
	if raw.Examples != nil && orderedmap.Len(raw.Examples.Values) > 0 {
		exampleMap = make(map[string]model.Example, orderedmap.Len(raw.Examples.Values))
		for ct, n := range raw.Examples.Values.FromOldest() {
			if val, ok := c.decode(n, "swagger2 response example "+ct); ok {
				exampleMap[ct] = model.Example{Value: val, HasValue: true}
			}
		}
	}

	if schRef == nil && len(exampleMap) == 0 {
		return nil
	}

	cts := slices.Clone(produces)
	for ct := range exampleMap {
		if !slices.Contains(cts, ct) {
			cts = append(cts, ct)
		}
	}
	if len(cts) == 0 {
		cts = []string{model.MediaTypeJSON}
	}
	slices.Sort(cts)

	out := make([]model.MediaType, 0, len(cts))
	for _, ct := range cts {
		ct = strings.TrimSpace(ct)
		if ct == "" {
			continue
		}
		mt := model.MediaType{
			ContentType: ct,
			Schema:      schRef,
		}
		if ex, ok := exampleMap[ct]; ok {
			mt.Examples = []model.Example{ex}
		} else if ex, ok := schemaExample(schRef); ok {
			mt.Examples = []model.Example{ex}
		}
		out = append(out, mt)
	}
	return out
}

func (c *converter) v2ResponseHeaders(headers *orderedmap.Map[string, *h2.Header]) []model.Header {
	var out []model.Header
	for name, raw := range sorted(headers) {
		if raw == nil {
			continue
		}
		var enumVals []any
		for i, item := range raw.Enum {
			n, _ := item.(*yaml.Node)
			if val, ok := c.decode(n, fmt.Sprintf("swagger2 response header %s enum[%d]", name, i)); ok {
				enumVals = append(enumVals, val)
			}
		}
		sch := &model.Schema{
			Description: raw.Description,
			Types:       schemaTypes(raw.Type),
			Format:      raw.Format,
			Pattern:     raw.Pattern,
			Enum:        enumVals,
		}
		def, _ := raw.Default.(*yaml.Node)
		if v, ok := c.decode(def, "swagger2 response header "+name+" default"); ok {
			sch.Default = v
			sch.HasDefault = true
		}
		if raw.Items != nil {
			sch.Items = c.v2Items(raw.Items)
		}
		ref := &model.SchemaRef{Node: sch}
		hdr := model.Header{
			Name:        name,
			Description: raw.Description,
			Schema:      ref,
		}
		if ex, ok := schemaExample(ref); ok {
			hdr.Example = ex
		}
		out = append(out, hdr)
	}
	return out
}

func (c *converter) v2SecuritySchemes(
	raw *orderedmap.Map[string, *h2.SecurityScheme],
) map[string]model.SecurityScheme {
	if orderedmap.Len(raw) == 0 {
		return nil
	}
	out := make(map[string]model.SecurityScheme, orderedmap.Len(raw))
	for name, sec := range raw.FromOldest() {
		if sec == nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(sec.Type)) {
		case v2SecurityBasic:
			out[name] = model.SecurityScheme{
				Type:        model.SecurityHTTP,
				Subtype:     v2SecurityBasic,
				Description: sec.Description,
			}
		case v2SecurityAPIKey:
			out[name] = model.SecurityScheme{
				Type:        model.SecurityAPIKey,
				Name:        sec.Name,
				In:          model.ParameterLocation(strings.ToLower(strings.TrimSpace(sec.In))),
				Description: sec.Description,
			}
		case v2SecurityOAuth2:
			var flows []model.OAuthFlow
			if flowType, ok := mapV2OAuthFlow(sec.Flow); ok {
				var scopes []string
				if sec.Scopes != nil {
					scopes = mapKeys(sec.Scopes.Values)
				}
				flows = []model.OAuthFlow{{
					Type:             flowType,
					AuthorizationURL: sec.AuthorizationUrl,
					TokenURL:         sec.TokenUrl,
					Scopes:           scopes,
				}}
			} else {
				c.warn(
					"Swagger 2.0 compatibility: oauth2 flow %q in security scheme %q is not supported; flow ignored.",
					sec.Flow,
					name,
				)
			}
			out[name] = model.SecurityScheme{
				Type:        model.SecurityOAuth2,
				Description: sec.Description,
				OAuthFlows:  flows,
			}
		default:
			out[name] = model.SecurityScheme{
				Type:        model.SecuritySchemeType(sec.Type),
				Description: sec.Description,
			}
		}
	}
	return out
}

func mapV2OAuthFlow(raw string) (model.OAuthFlowType, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "application":
		return model.OAuthFlowClientCredentials, true
	case "accesscode":
		return model.OAuthFlowAuthorizationCode, true
	case "password":
		return model.OAuthFlowPassword, true
	case "implicit":
		return model.OAuthFlowImplicit, true
	default:
		return "", false
	}
}
