package collection

import (
	"cmp"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/unkn0wn-root/resterm/internal/curl"
	"github.com/unkn0wn-root/resterm/internal/eol"
	"github.com/unkn0wn-root/resterm/internal/parser/bodyref"
	"github.com/unkn0wn-root/resterm/internal/restfile"
	"github.com/unkn0wn-root/resterm/internal/rts"
	"github.com/unkn0wn-root/resterm/internal/vars"
)

type ref struct {
	Path         string
	Role         FileRole
	Optional     bool
	ScanRTS      bool
	ScanTPL      bool
	ScanIncludes bool
	Line         int
	Shadows      []string
}

type dynamicKind uint8

const (
	dynamicJSONFile dynamicKind = iota
	dynamicBodyInclude
	unreadableCurl
)

func (k dynamicKind) warningText() string {
	switch k {
	case dynamicBodyInclude:
		return "dynamic @ include path cannot be bundled automatically"
	case unreadableCurl:
		return "curl command cannot be read, so files it uses are not bundled"
	default:
		return "dynamic json.file() path cannot be bundled automatically"
	}
}

type dynamicRef struct {
	Line int
	Kind dynamicKind
}

type docRefs struct {
	Files   []ref
	Dynamic []dynamicRef
}

type useAliasResolver func(path string) string

func collectRefs(doc *restfile.Document, resolveUseAlias useAliasResolver) docRefs {
	if doc == nil {
		return docRefs{}
	}
	c := refCollector{doc: doc, resolveUseAlias: resolveUseAlias}
	c.collectDoc()
	return c.out
}

type refCollector struct {
	doc             *restfile.Document
	resolveUseAlias useAliasResolver
	out             docRefs
}

func (c *refCollector) collectDoc() {
	docShadows := c.useAliases(c.doc.Uses)
	for _, u := range c.doc.Uses {
		c.addFile(ref{Path: u.Path, Role: RoleScript, ScanRTS: true, Line: u.Line})
	}
	for _, p := range c.doc.Patches {
		c.expr(p.Expression, p.Line, docShadows)
	}
	c.collectTemplateVars(c.doc.Variables, docShadows)
	c.collectTemplateVars(c.doc.Globals, docShadows)
	for _, k := range c.doc.Constants {
		c.templates(k.Value, k.Line, docShadows)
	}
	c.collectTemplateMap(c.doc.Settings, 0, docShadows)
	for _, a := range c.doc.Auth {
		c.collectTemplateMap(a.Spec.Params, a.Line, docShadows)
	}

	for _, req := range c.doc.Requests {
		c.collectReq(req, docShadows)
	}
	for _, item := range c.doc.Inline {
		req, err := curl.InlineRequest(item)
		if err != nil {
			c.out.Dynamic = append(c.out.Dynamic, dynamicRef{Line: item.LineRange.Start, Kind: unreadableCurl})
			continue
		}
		c.collectReq(req, docShadows)
	}
	for _, mock := range c.doc.Mocks {
		if mock == nil {
			continue
		}
		for _, resp := range mock.Responses {
			c.addFile(ref{Path: resp.Body.FilePath, Role: RoleAsset, Line: mock.LineRange.Start})
		}
	}
	for _, wf := range c.doc.Workflows {
		c.collectWorkflow(wf, docShadows)
	}
}

func (c *refCollector) collectReq(req *restfile.Request, docShadows []string) {
	if req == nil {
		return
	}
	line := req.LineRange.Start
	reqShadows := appendShadows(docShadows, c.useAliases(req.Metadata.Uses)...)
	loopShadows := reqShadows
	if req.Metadata.ForEach != nil && strings.TrimSpace(req.Metadata.ForEach.Var) != "" {
		loopShadows = appendShadows(reqShadows, req.Metadata.ForEach.Var)
	}

	for _, u := range req.Metadata.Uses {
		c.addFile(ref{Path: u.Path, Role: RoleScript, ScanRTS: true, Line: u.Line})
	}
	for _, s := range req.Metadata.Scripts {
		isRTS := s.Lang == restfile.ScriptLangRTS
		c.addFile(ref{
			Path:    s.FilePath,
			Role:    RoleScript,
			ScanRTS: isRTS,
			Line:    scriptLine(s, line),
			Shadows: loopShadows,
		})
		if isRTS && strings.TrimSpace(s.Body) != "" {
			c.inlineRTS(s, line, loopShadows)
		}
	}

	c.addFile(ref{
		Path:         req.Body.FilePath,
		Role:         RoleAsset,
		ScanTPL:      req.Body.Options.ExpandTemplates,
		ScanIncludes: req.Body.Options.ExpandTemplates && req.Body.IncludeFiles(),
		Line:         line,
		Shadows:      loopShadows,
	})
	if req.Body.IncludeFiles() {
		for inc := range bodyIncludes(req.Body.Text) {
			incLine := cmp.Or(req.LocateBody(inc.Line, 1).Line, line)
			if inc.Dynamic {
				c.out.Dynamic = append(c.out.Dynamic, dynamicRef{Line: incLine, Kind: dynamicBodyInclude})
				continue
			}
			c.addFile(ref{Path: inc.Path, Role: RoleAsset, Line: incLine})
		}
	}
	c.templates(req.URL, cmp.Or(req.URLLine, line), loopShadows)
	for _, hl := range req.HeaderLines {
		c.templates(hl.Value, hl.Line, loopShadows)
	}
	if len(req.HeaderLines) == 0 {
		for _, k := range slices.Sorted(maps.Keys(req.Headers)) {
			for _, v := range req.Headers[k] {
				c.templates(v, line, loopShadows)
			}
		}
	}
	c.bodyTemplates(req, line, loopShadows)
	c.collectTemplateVars(req.Variables, loopShadows)
	for _, rv := range req.RunVars {
		c.templates(rv.Value, rv.Line, loopShadows)
	}
	c.collectTemplateMap(req.Settings, line, loopShadows)
	if req.Metadata.Auth != nil {
		c.collectTemplateMap(req.Metadata.Auth.Params, req.Metadata.Auth.Line, loopShadows)
	}

	if gql := req.Body.GraphQL; gql != nil {
		c.addFile(ref{Path: gql.QueryFile, Role: RoleAsset, ScanTPL: true, Line: line, Shadows: loopShadows})
		c.addFile(ref{Path: gql.VariablesFile, Role: RoleAsset, ScanTPL: true, Line: line, Shadows: loopShadows})
		c.templates(gql.Query, line, loopShadows)
		c.templates(gql.Variables, line, loopShadows)
		c.templates(gql.OperationName, line, loopShadows)
	}
	if grpc := req.GRPC; grpc != nil {
		c.addFile(ref{Path: grpc.DescriptorSet, Role: RoleAsset, Line: line})
		c.addFile(ref{
			Path:    grpc.MessageFile,
			Role:    RoleAsset,
			ScanTPL: req.Body.Options.ExpandTemplates,
			Line:    line,
			Shadows: loopShadows,
		})
		c.templates(grpc.Target, line, loopShadows)
		c.templates(grpc.Message, line, loopShadows)
		c.templates(grpc.Authority, line, loopShadows)
		c.templates(grpc.DescriptorSet, line, loopShadows)
		for _, p := range grpc.ProtoFiles {
			c.templates(p, line, loopShadows)
		}
		for _, p := range grpc.ImportPaths {
			c.templates(p, line, loopShadows)
		}
		for _, md := range grpc.Metadata {
			c.templates(md.Value, line, loopShadows)
		}
	}
	if ws := req.WebSocket; ws != nil {
		for _, step := range ws.Steps {
			if step.Type == restfile.WebSocketStepSendFile {
				c.addFile(ref{Path: step.File, Role: RoleAsset, Line: line})
			}
			c.templates(step.Value, line, loopShadows)
			c.templates(step.File, line, loopShadows)
			c.templates(step.Reason, line, loopShadows)
		}
	}

	c.collectMeta(req.Metadata, reqShadows, loopShadows)
}

func (c *refCollector) collectMeta(meta restfile.RequestMetadata, reqShadows, loopShadows []string) {
	if meta.When != nil {
		c.expr(meta.When.Expression, meta.When.Line, reqShadows)
	}
	if meta.ForEach != nil {
		c.expr(meta.ForEach.Expression, meta.ForEach.Line, reqShadows)
	}
	for _, spec := range meta.Asserts {
		c.expr(spec.Expression, spec.Line, loopShadows)
	}
	for _, spec := range meta.Applies {
		if len(spec.Uses) == 0 {
			c.expr(spec.Expression, spec.Line, loopShadows)
		}
	}
	for _, spec := range meta.Captures {
		if spec.Mode == restfile.CaptureExprModeTemplate {
			c.templates(spec.Expression, spec.Line, loopShadows)
		} else {
			c.expr(spec.Expression, spec.Line, loopShadows)
		}
	}
	if meta.Poll != nil {
		c.expr(meta.Poll.Until.Expression, meta.Poll.Until.Line, loopShadows)
	}
	if meta.Retry != nil && meta.Retry.When != nil {
		c.expr(meta.Retry.When.Expression, meta.Retry.When.Line, loopShadows)
	}
}

func (c *refCollector) collectWorkflow(wf restfile.Workflow, docShadows []string) {
	for _, rv := range wf.RunVars {
		c.templates(rv.Value, rv.Line, docShadows)
	}
	for _, step := range wf.Steps {
		stepShadows := docShadows
		if step.ForEach != nil && strings.TrimSpace(step.ForEach.Var) != "" {
			stepShadows = appendShadows(docShadows, step.ForEach.Var)
		}
		if step.When != nil {
			whenShadows := docShadows
			if step.ConditionPerItem() {
				whenShadows = stepShadows
			}
			c.expr(step.When.Expression, step.When.Line, whenShadows)
		}
		if step.ForEach != nil {
			c.expr(step.ForEach.Expr, step.ForEach.Line, docShadows)
		}
		if step.If != nil {
			c.expr(step.If.Cond, step.If.Line, docShadows)
			for _, br := range step.If.Elifs {
				c.expr(br.Cond, br.Line, docShadows)
			}
			if step.If.Else != nil {
				c.expr(step.If.Else.Cond, step.If.Else.Line, docShadows)
			}
		}
		if step.Switch != nil {
			c.expr(step.Switch.Expr, step.Switch.Line, docShadows)
			for _, cs := range step.Switch.Cases {
				c.expr(cs.Expr, cs.Line, docShadows)
			}
		}
		c.collectTemplateMap(step.Vars, step.Line, stepShadows)
	}
}

func (c *refCollector) collectTemplateVars(vs []restfile.Variable, shadows []string) {
	for _, v := range vs {
		c.templates(v.Value, v.Line, shadows)
	}
}

func (c *refCollector) collectTemplateMap(m map[string]string, line int, shadows []string) {
	for _, k := range slices.Sorted(maps.Keys(m)) {
		c.templates(m[k], line, shadows)
	}
}

func (c *refCollector) templates(input string, baseLine int, shadows []string) {
	for expr, lineOff := range vars.TemplateExprs(input) {
		ln := baseLine
		if baseLine > 0 {
			ln = baseLine + lineOff
		}
		c.expr(expr, ln, shadows)
	}
}

func (c *refCollector) bodyTemplates(req *restfile.Request, fallbackLine int, shadows []string) {
	for expr, lineOff := range vars.TemplateExprs(req.Body.Text) {
		ln := fallbackLine
		if pos := req.LocateBody(lineOff+1, 1); pos.Line > 0 {
			ln = pos.Line
		}
		c.expr(expr, ln, shadows)
	}
}

func (c *refCollector) expr(src string, line int, shadows []string) {
	pos := rts.Pos{Line: line}
	c.recordRTSRefs(rts.FileRefsInExpr(src, pos, shadows...), line)
}

func (c *refCollector) inlineRTS(s restfile.ScriptBlock, fallback int, shadows []string) {
	startLine := scriptLine(s, fallback)
	refs := rts.FileRefsInModule(rts.NewFile(c.doc.Path, []byte(s.Body)), shadows...)
	for _, r := range refs {
		ln := startLine
		if r.Pos.Line >= 1 && r.Pos.Line <= len(s.Lines) && s.Lines[r.Pos.Line-1].Line > 0 {
			ln = s.Lines[r.Pos.Line-1].Line
		} else if startLine > 0 && r.Pos.Line > 0 {
			ln = startLine + r.Pos.Line - 1
		}
		c.recordRTSRef(r, ln)
	}
}

func (c *refCollector) recordRTSRefs(refs []rts.FileRef, fallbackLine int) {
	for _, r := range refs {
		ln := r.Pos.Line
		if ln <= 0 {
			ln = fallbackLine
		}
		c.recordRTSRef(r, ln)
	}
}

func (c *refCollector) recordRTSRef(r rts.FileRef, line int) {
	if r.Static {
		c.addFile(ref{Path: r.Path, Role: RoleAsset, Optional: true, Line: line})
		return
	}
	c.out.Dynamic = append(c.out.Dynamic, dynamicRef{Line: line, Kind: dynamicJSONFile})
}

func (c *refCollector) addFile(r ref) {
	r.Path = strings.TrimSpace(r.Path)
	if r.Path == "" {
		return
	}
	c.out.Files = append(c.out.Files, r)
}

func (c *refCollector) useAliases(uses []restfile.UseSpec) []string {
	var out []string
	for _, u := range uses {
		alias := strings.TrimSpace(u.Alias)
		if alias == "" && c.resolveUseAlias != nil {
			alias = strings.TrimSpace(c.resolveUseAlias(u.Path))
		}
		if alias != "" {
			out = append(out, alias)
		}
	}
	return out
}

func appendShadows(base []string, extra ...string) []string {
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	for _, name := range extra {
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

func scriptLine(s restfile.ScriptBlock, fallback int) int {
	if len(s.Lines) > 0 && s.Lines[0].Line > 0 {
		return s.Lines[0].Line
	}
	return fallback
}

type bodyInclude struct {
	Line    int
	Path    string
	Dynamic bool
}

// bodyIncludes yields "@path" include lines outside multiline template
// placeholders, matching httpx's runtime include scanner.
func bodyIncludes(body string) iter.Seq[bodyInclude] {
	return func(yield func(bodyInclude) bool) {
		phs := vars.Placeholders(body)
		off, lineNum := 0, 1
		for line, term := range eol.Lines(body) {
			for len(phs) > 0 && phs[0][1] <= off {
				phs = phs[1:]
			}
			inside := len(phs) > 0 && phs[0][0] < off
			if !inside {
				if p, ok := bodyref.IncludeLine(line); ok {
					inc := bodyInclude{
						Line:    lineNum,
						Path:    p,
						Dynamic: len(vars.Placeholders(p)) > 0,
					}
					if !yield(inc) {
						return
					}
				}
			}
			off += len(line) + len(term)
			lineNum++
		}
	}
}
