package openapiexplorer

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi/model"
)

const (
	maxInspectSchemaDepth = 4
	maxEnumPreviewValues  = 4
	paramLocColWidth      = 6
	paramNameColWidth     = 18
)

func (m *Model) refreshInspector(force bool) {
	op, ok := m.highlightedOperation()
	if !ok {
		m.browse.inspectedKey = ""
		m.browse.inspector.SetContent(m.st.muted.Render("Select an operation to inspect its details."))
		m.browse.inspector.GotoTop()
		return
	}
	key := op.Key()
	if !force && key == m.browse.inspectedKey {
		return
	}
	m.browse.inspectedKey = key
	m.browse.inspector.SetContent(m.formatOperationDetails(op))
	m.browse.inspector.GotoTop()
}

func (m *Model) renderInspectorPane(w, h int) string {
	border := m.st.paneBorder
	titleSt := m.st.paneTitle
	if m.browse.focus == focusInspector {
		border = m.st.paneFocus
		titleSt = m.st.paneTitleFocus
	}
	boxInnerW := max(w-paneBorderWidth, 1)
	boxInnerH := max(h-paneBorderHeight, 1)
	innerW := max(w-paneInnerHorizontalPad, 1)
	header := titleSt.Render(ansi.Truncate("Operation Details", innerW, truncEllipsis))
	content := header
	if boxInnerH > 1 {
		vpView := clampDimensions(m.browse.inspector.View(), innerW, boxInnerH-1)
		content += "\n" + vpView
	}
	return border.Width(boxInnerW).
		Height(boxInnerH).
		MaxWidth(max(w, 1)).
		MaxHeight(max(h, 1)).
		Padding(0, panePadX).
		Render(content)
}

func (m *Model) formatOperationDetails(op model.Operation) string {
	var b strings.Builder

	b.WriteString(m.st.methodBadge(string(op.Method)))
	b.WriteString(" ")
	b.WriteString(m.st.title.Render(op.Path))
	if op.Deprecated {
		b.WriteString("  ")
		b.WriteString(m.st.badgeWarn.Render("DEPRECATED"))
	}
	b.WriteString("\n")

	if op.ID != "" {
		fmt.Fprintf(&b, "%s %s\n", m.st.label.Render("Operation ID:"), m.st.value.Render(op.ID))
	}
	if len(op.Tags) > 0 {
		fmt.Fprintf(&b, "%s %s\n", m.st.label.Render("Tags:"), m.st.value.Render(strings.Join(op.Tags, ", ")))
	}
	if srv := m.effectiveServerURL(op); srv != "" {
		fmt.Fprintf(&b, "%s %s\n", m.st.label.Render("Server:"), m.st.value.Render(srv))
	}
	if op.Summary != "" {
		fmt.Fprintf(&b, "\n%s\n", m.st.value.Render(strings.TrimSpace(op.Summary)))
	}
	if op.Description != "" && strings.TrimSpace(op.Description) != strings.TrimSpace(op.Summary) {
		fmt.Fprintf(&b, "%s\n", m.st.muted.Render(strings.TrimSpace(op.Description)))
	}

	if len(op.Security) > 0 || op.SecurityOptional {
		b.WriteString("\n" + m.st.sectionTitle.Render("Authentication") + "\n")
		if op.SecurityOptional {
			b.WriteString("  " + m.st.muted.Render("(authentication is optional)") + "\n")
		}
		for _, set := range op.Security {
			if len(set) == 0 {
				continue
			}
			parts := make([]string, 0, len(set))
			for _, req := range set {
				desc := req.SchemeName
				if sch, ok := m.browse.spec.SecuritySchemes[req.SchemeName]; ok {
					detail := string(sch.Type)
					if sch.Subtype != "" {
						detail += "/" + sch.Subtype
					}
					if sch.In != "" && sch.Name != "" {
						detail += fmt.Sprintf(" (%s: %s)", sch.In, sch.Name)
					}
					if sch.OpenIDConnectURL != "" {
						detail += " " + sch.OpenIDConnectURL
					}
					desc = fmt.Sprintf("%s [%s]", req.SchemeName, detail)
				}
				if len(req.Scopes) > 0 {
					desc += " scopes: " + strings.Join(req.Scopes, ", ")
				}
				parts = append(parts, desc)
			}
			b.WriteString("  - " + m.st.value.Render(strings.Join(parts, " + ")) + "\n")
		}
	}

	if len(op.Parameters) > 0 {
		b.WriteString("\n" + m.st.sectionTitle.Render("Parameters") + "\n")
		for _, loc := range []model.ParameterLocation{model.InPath, model.InQuery, model.InHeader, model.InCookie} {
			for _, p := range op.Parameters {
				if p.Location != loc {
					continue
				}
				reqMark := " "
				if p.Required || p.Location == model.InPath {
					reqMark = "*"
				}
				typeStr := describeSchemaShort(p.Schema)
				line := fmt.Sprintf(
					"  %s %-*s %-*s %s",
					reqMark,
					paramLocColWidth,
					string(p.Location),
					paramNameColWidth,
					p.Name,
					typeStr,
				)
				if p.Example.HasValue {
					line += fmt.Sprintf(" (ex: %v)", p.Example.Value)
				}
				b.WriteString(m.st.value.Render(line) + "\n")
				if p.Description != "" {
					b.WriteString("      " + m.st.muted.Render(singleLineText(p.Description)) + "\n")
				}
			}
		}
	}

	if op.RequestBody != nil && len(op.RequestBody.MediaTypes) > 0 {
		reqLabel := "Request Body"
		if op.RequestBody.Required {
			reqLabel += " (required)"
		}
		b.WriteString("\n" + m.st.sectionTitle.Render(reqLabel) + "\n")
		if op.RequestBody.Description != "" {
			b.WriteString("  " + m.st.muted.Render(singleLineText(op.RequestBody.Description)) + "\n")
		}
		for _, mt := range op.RequestBody.MediaTypes {
			b.WriteString("  " + m.st.label.Render(mt.ContentType) + "\n")
			if mt.Schema != nil {
				writeSchemaTree(&b, mt.Schema, "    ", 0, make(map[*model.Schema]bool))
			}
		}
	}

	if len(op.Responses) > 0 {
		b.WriteString("\n" + m.st.sectionTitle.Render("Responses") + "\n")
		for _, resp := range op.Responses {
			desc := singleLineText(resp.Description)
			fmt.Fprintf(&b, "  %s %s\n", m.st.label.Render(resp.StatusCode), m.st.value.Render(desc))
			if len(resp.Headers) > 0 {
				hdrNames := make([]string, 0, len(resp.Headers))
				for _, h := range resp.Headers {
					hdrNames = append(hdrNames, h.Name)
				}
				b.WriteString("    " + m.st.muted.Render("headers: "+strings.Join(hdrNames, ", ")) + "\n")
			}
			for _, mt := range resp.MediaTypes {
				summary := describeSchemaShort(mt.Schema)
				fmt.Fprintf(&b, "    %s %s\n", m.st.label.Render(mt.ContentType), m.st.muted.Render(summary))
				if hasExpandableSchema(mt.Schema) {
					writeSchemaTree(&b, mt.Schema, "      ", 0, make(map[*model.Schema]bool))
				}
			}
		}
	}

	return b.String()
}

func (m *Model) effectiveServerURL(op model.Operation) string {
	if u := op.OverrideServerURL(); u != "" {
		return u + " (operation override)"
	}
	return m.browse.spec.ServerURL(m.browse.serverIdx)
}

func hasExpandableSchema(ref *model.SchemaRef) bool {
	if ref == nil || ref.Node == nil {
		return false
	}
	sch := ref.Node
	if len(sch.Properties) > 0 || len(sch.AllOf) > 0 {
		return true
	}
	return sch.Items != nil && sch.Items.Node != nil &&
		(len(sch.Items.Node.Properties) > 0 || len(sch.Items.Node.AllOf) > 0)
}

func describeSchemaShort(ref *model.SchemaRef) string {
	return describeSchemaShortDepth(ref, 0, make(map[*model.Schema]bool))
}

func describeSchemaShortDepth(ref *model.SchemaRef, depth int, seen map[*model.Schema]bool) string {
	if ref == nil || ref.Node == nil {
		return "any"
	}
	sch := ref.Node
	if depth >= maxInspectSchemaDepth {
		return "..."
	}
	if seen[sch] {
		return "recursive"
	}
	seen[sch] = true
	defer delete(seen, sch)

	info := sch.InferType("")
	t := string(info.PrimaryType)
	if t == "" {
		switch {
		case len(sch.OneOf) > 0:
			t = fmt.Sprintf("oneOf(%d)", len(sch.OneOf))
		case len(sch.AnyOf) > 0:
			t = fmt.Sprintf("anyOf(%d)", len(sch.AnyOf))
		case len(sch.AllOf) > 0:
			t = fmt.Sprintf("allOf(%d)", len(sch.AllOf))
		default:
			t = "any"
		}
	}
	if t == string(model.TypeArray) && sch.Items != nil {
		t = "[]" + describeSchemaShortDepth(sch.Items, depth+1, seen)
	}
	if sch.Format != "" {
		t += "(" + sch.Format + ")"
	}
	if info.Nullable {
		t += "?"
	}
	if sch.HasConst {
		t += fmt.Sprintf(" = %v", sch.Const)
	} else if len(sch.Enum) > 0 {
		limit := min(len(sch.Enum), maxEnumPreviewValues)
		vals := make([]string, 0, limit)
		for _, v := range sch.Enum[:limit] {
			vals = append(vals, fmt.Sprint(v))
		}
		suffix := ""
		if len(sch.Enum) > maxEnumPreviewValues {
			suffix = ", ..."
		}
		t += " [" + strings.Join(vals, "|") + suffix + "]"
	}
	return t
}

func writeSchemaTree(
	b *strings.Builder,
	ref *model.SchemaRef,
	indent string,
	depth int,
	seen map[*model.Schema]bool,
) {
	if ref == nil || ref.Node == nil {
		return
	}
	sch := ref.Node
	if depth >= maxInspectSchemaDepth {
		b.WriteString(indent + "...\n")
		return
	}
	if seen[sch] {
		b.WriteString(indent + "(recursive)\n")
		return
	}
	seen[sch] = true
	defer delete(seen, sch)

	if len(sch.AllOf) > 0 {
		for _, sub := range sch.AllOf {
			writeSchemaTree(b, sub, indent, depth+1, seen)
		}
	}

	if len(sch.Properties) > 0 {
		reqSet := make(map[string]bool, len(sch.Required))
		for _, r := range sch.Required {
			reqSet[r] = true
		}
		for _, name := range slices.Sorted(maps.Keys(sch.Properties)) {
			prop := sch.Properties[name]
			mark := " "
			if reqSet[name] {
				mark = "*"
			}
			fmt.Fprintf(b, "%s%s %s: %s\n", indent, mark, name, describeSchemaShort(prop))
			if prop != nil && prop.Node != nil && (len(prop.Node.Properties) > 0 || len(prop.Node.AllOf) > 0) {
				writeSchemaTree(b, prop, indent+"  ", depth+1, seen)
			}
		}
		return
	}

	if sch.Items != nil && sch.Items.Node != nil && len(sch.Items.Node.Properties) > 0 {
		fmt.Fprintf(b, "%s[]item:\n", indent)
		writeSchemaTree(b, sch.Items, indent+"  ", depth+1, seen)
		return
	}

	if depth == 0 {
		fmt.Fprintf(b, "%s%s\n", indent, describeSchemaShort(ref))
	}
}

func singleLineText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
