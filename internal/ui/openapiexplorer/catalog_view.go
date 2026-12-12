package openapiexplorer

import (
	"cmp"
	"slices"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

type browseFocus uint8

const (
	focusCatalog browseFocus = iota
	focusInspector
)

type catalogRowKind uint8

const (
	rowTag catalogRowKind = iota
	rowOp
)

type catalogRow struct {
	kind    catalogRowKind
	tag     string
	tagDesc string
	tagOps  int
	op      model.Operation
}

const (
	catalogChromeRows = 3
)

var methodOrder = [...]model.HTTPMethod{
	model.MethodGet,
	model.MethodPost,
	model.MethodPut,
	model.MethodPatch,
	model.MethodDelete,
	model.MethodHead,
	model.MethodOptions,
	model.MethodTrace,
	model.MethodQuery,
}

type browseScreen struct {
	source            string
	spec              *model.Spec
	warnings          []string
	catalog           openapi.Catalog
	rows              []catalogRow
	collapsed         map[string]bool
	selected          openapi.OperationSet
	cursor            int
	scrollTop         int
	focus             browseFocus
	searchActive      bool
	searchInput       textinput.Model
	methodFilterIdx   int
	availableMethods  []model.HTTPMethod
	includeDeprecated bool
	genMode           generator.Mode
	paramScope        generator.ParamScope
	serverIdx         int
	baseVar           string
	inspector         viewport.Model
	inspectedKey      string
}

func newBrowseScreen(initOpts generator.Options, includeDeprecated bool, baseVar string) browseScreen {
	searchIn := textinput.New()
	searchIn.Placeholder = "Filter by method, path, tag, summary, operationId..."
	searchIn.CharLimit = searchInputCharLimit

	return browseScreen{
		collapsed:         make(map[string]bool),
		selected:          make(openapi.OperationSet),
		searchInput:       searchIn,
		includeDeprecated: includeDeprecated,
		genMode:           cmp.Or(initOpts.Mode, generator.ModeRequests),
		paramScope:        cmp.Or(initOpts.ParamScope, generator.ParamScopeAll),
		serverIdx:         max(initOpts.PreferredServerIndex, 0),
		baseVar:           baseVar,
		inspector:         viewport.New(defaultInspectorWidth, defaultInspectorHeight),
	}
}

func (b *browseScreen) applySpec(src string, spec *model.Spec, warnings []string) {
	b.source = src
	b.spec = spec
	b.warnings = slices.Clone(warnings)
	b.selected = make(openapi.OperationSet)
	b.collapsed = make(map[string]bool)
	b.cursor = 0
	b.scrollTop = 0
	b.focus = focusCatalog
	b.searchActive = false
	b.searchInput.SetValue("")
	b.searchInput.Blur()
	b.methodFilterIdx = 0
	b.availableMethods = specMethods(spec)
	if b.serverIdx < 0 || b.serverIdx >= len(spec.Servers) {
		b.serverIdx = 0
	}
}

func specMethods(spec *model.Spec) []model.HTTPMethod {
	var out []model.HTTPMethod
	for _, op := range spec.Operations {
		if op.Method != "" && !slices.Contains(out, op.Method) {
			out = append(out, op.Method)
		}
	}
	rank := func(m model.HTTPMethod) int {
		if i := slices.Index(methodOrder[:], m); i >= 0 {
			return i
		}
		return len(methodOrder)
	}
	slices.SortFunc(out, func(a, b model.HTTPMethod) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
	return out
}

func (b *browseScreen) countSelected(ops []model.Operation) int {
	n := 0
	for _, op := range ops {
		if b.selected.Has(op) {
			n++
		}
	}
	return n
}
