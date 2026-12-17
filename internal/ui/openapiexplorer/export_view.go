package openapiexplorer

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
)

const (
	compactCardHeightThreshold = 26
	cardTitleRows              = 1
	cardHintRows               = 1
	cardSepRows                = 1
	exportCardMaxWidth         = 96
	destInputCharLimit         = 512
	baseVarInputCharLimit      = 128
	maxDestInputWidth          = 76
	maxBaseVarInputWidth       = 40
	fieldChromeCompact         = 6
	fieldChromeRegular         = 8
)

type exportTarget uint8

const (
	targetInsert exportTarget = iota
	targetFile
	targetSplit
)

type exportField uint8

const (
	exportFieldTarget exportField = iota
	exportFieldDest
	exportFieldBaseVar
	exportFieldOverwrite
	exportFieldOpenAfter
)

type exportScreen struct {
	targets      []exportTarget
	targetIdx    int
	field        exportField
	destInput    textinput.Model
	baseInput    textinput.Model
	overwriteFor string
	openAfter    bool
	inFlight     bool
	err          string
}

func newExportScreen(baseVar string, openAfter, insert bool) exportScreen {
	destIn := textinput.New()
	destIn.CharLimit = destInputCharLimit

	baseIn := textinput.New()
	baseIn.SetValue(baseVar)
	baseIn.CharLimit = baseVarInputCharLimit

	targets := []exportTarget{targetFile, targetSplit}
	if insert {
		targets = slices.Insert(targets, 0, targetInsert)
	}
	return exportScreen{
		targets:   targets,
		destInput: destIn,
		baseInput: baseIn,
		openAfter: openAfter,
	}
}

func (m *Model) syncExportLayout() {
	fieldExtra := fieldChromeCompact
	if !m.compactExport() {
		fieldExtra = fieldChromeRegular
	}
	inW := max(m.exportFrame().contentW-fieldExtra, 1)

	resizeInput(&m.export.destInput, min(inW, maxDestInputWidth))
	resizeInput(&m.export.baseInput, min(inW, maxBaseVarInputWidth))
}

func (e *exportScreen) blur() {
	e.destInput.Blur()
	e.baseInput.Blur()
}

func (e *exportScreen) syncFocus() {
	e.blur()
	switch e.field {
	case exportFieldDest:
		e.destInput.Focus()
	case exportFieldBaseVar:
		e.baseInput.Focus()
	}
}

func (e *exportScreen) updateInputs(msg tea.Msg) tea.Cmd {
	var c1, c2 tea.Cmd
	e.destInput, c1 = e.destInput.Update(msg)
	e.baseInput, c2 = e.baseInput.Update(msg)
	return tea.Batch(c1, c2)
}

func (e *exportScreen) destValue() string {
	return strings.TrimSpace(e.destInput.Value())
}

// Consent covers the path it was given for, so any change to the path drops it.
func (e *exportScreen) overwrite() bool {
	return e.overwriteFor != "" && e.overwriteFor == e.destValue()
}

func (e *exportScreen) toggleOverwrite() {
	if e.overwrite() {
		e.overwriteFor = ""
		return
	}
	e.overwriteFor = e.destValue()
}

func (e *exportScreen) clearOverwrite() {
	e.overwriteFor = ""
}

func (e *exportScreen) currentTarget() exportTarget {
	return e.targets[e.targetIdx]
}

func (m *Model) openExportDialog() tea.Cmd {
	if len(m.browse.selected) == 0 {
		if row, ok := m.currentCatalogRow(); ok {
			if row.kind == rowOp {
				m.browse.selected.Add(row.op)
			} else {
				m.statusErr = "Select operations with Space (or press a for all) before exporting."
				return nil
			}
		}
	}
	if len(m.browse.selected) == 0 {
		m.statusErr = "Select at least one operation to export."
		return nil
	}

	m.export.err = ""
	m.export.inFlight = false
	m.export.field = exportFieldTarget
	m.export.baseInput.SetValue(m.browse.baseVar)
	m.export.openAfter = m.cfg.OpenAfter && !m.cfg.Dirty
	m.syncExportDestinationDefault()
	m.export.syncFocus()
	m.mode = modeExport
	return textinput.Blink
}

func (m *Model) syncExportDestinationDefault() {
	m.export.clearOverwrite()
	switch m.export.currentTarget() {
	case targetFile:
		dst := cmp.Or(
			strings.TrimSpace(m.cfg.DefaultOutput),
			openapi.DefaultOutputFilename(m.browse.source, m.browse.spec),
		)
		m.export.destInput.SetValue(dst)
		m.export.destInput.Placeholder = "output.http"
	case targetSplit:
		dir := cmp.Or(
			strings.TrimSpace(m.cfg.DefaultSplitDir),
			openapi.DefaultSplitDir(m.browse.source, m.browse.spec),
		)
		m.export.destInput.SetValue(dir)
		m.export.destInput.Placeholder = "output-directory"
	case targetInsert:
		m.export.destInput.SetValue("")
	}
}

func (m *Model) activeExportFields() []exportField {
	if m.export.currentTarget() == targetInsert {
		return []exportField{exportFieldTarget, exportFieldBaseVar}
	}
	fields := []exportField{exportFieldTarget, exportFieldDest, exportFieldBaseVar, exportFieldOverwrite}
	if m.cfg.OpenAfter {
		fields = append(fields, exportFieldOpenAfter)
	}
	return fields
}

func (m *Model) handleExportKey(msg tea.KeyMsg) tea.Cmd {
	fields := m.activeExportFields()
	curIdx := max(slices.Index(fields, m.export.field), 0)

	switch msg.String() {
	case "esc":
		m.mode = modeBrowse
		m.export.err = ""
		m.export.blur()
		return nil
	case "ctrl+c":
		return emitClose()
	case "tab", "down":
		m.export.field = fields[stepIndex(curIdx, len(fields), 1)]
		m.export.syncFocus()
		return nil
	case "shift+tab", "up":
		m.export.field = fields[stepIndex(curIdx, len(fields), -1)]
		m.export.syncFocus()
		return nil
	case "left", "h":
		if m.export.field == exportFieldTarget && len(m.export.targets) > 1 {
			m.export.targetIdx = stepIndex(m.export.targetIdx, len(m.export.targets), -1)
			m.export.err = ""
			m.syncExportDestinationDefault()
			return nil
		}
	case "right", "l":
		if m.export.field == exportFieldTarget && len(m.export.targets) > 1 {
			m.export.targetIdx = stepIndex(m.export.targetIdx, len(m.export.targets), 1)
			m.export.err = ""
			m.syncExportDestinationDefault()
			return nil
		}
	case " ":
		switch m.export.field {
		case exportFieldTarget:
			if len(m.export.targets) > 1 {
				m.export.targetIdx = stepIndex(m.export.targetIdx, len(m.export.targets), 1)
				m.export.err = ""
				m.syncExportDestinationDefault()
			}
			return nil
		case exportFieldOverwrite:
			m.export.toggleOverwrite()
			m.export.err = ""
			return nil
		case exportFieldOpenAfter:
			if !m.cfg.Dirty {
				m.export.openAfter = !m.export.openAfter
			}
			return nil
		}
	case "enter":
		return m.submitExport()
	}

	m.export.err = ""
	var cmd tea.Cmd
	switch m.export.field {
	case exportFieldDest:
		m.export.destInput, cmd = m.export.destInput.Update(msg)
	case exportFieldBaseVar:
		m.export.baseInput, cmd = m.export.baseInput.Update(msg)
	}
	return cmd
}

func (m *Model) submitExport() tea.Cmd {
	target := m.export.currentTarget()
	dest := m.export.destValue()
	if target != targetInsert {
		if dest == "" {
			m.export.err = "Enter a destination path."
			return nil
		}
		dest = m.joinDir(dest)
	}

	baseVar := cmp.Or(strings.TrimSpace(m.export.baseInput.Value()), generator.DefaultBaseURLVariable)
	if err := generator.ValidateBaseURLVariable(baseVar); err != nil {
		m.export.err = err.Error()
		return nil
	}
	m.browse.baseVar = baseVar

	openAfter := m.export.openAfter
	layout := openapi.LayoutSingleFile
	if target == targetSplit {
		layout = openapi.LayoutSplitByTag
	}
	opts := openapi.ExportOptions{
		Layout:        layout,
		DestPath:      dest,
		SourcePath:    m.browse.source,
		Overwrite:     m.export.overwrite(),
		HeaderComment: m.cfg.HeaderComment,
		SpecWarnings:  m.browse.warnings,
		Filter: openapi.OperationFilter{
			IncludeDeprecated: m.browse.includeDeprecated,
			SelectedKeys:      m.browse.selected.Clone(),
		},
		Generator: generator.Options{
			BaseURLVariable:      baseVar,
			PreferredServerIndex: m.browse.serverIdx,
			Mode:                 m.browse.genMode,
			ParamScope:           m.browse.paramScope,
		},
	}

	m.export.err = ""
	m.export.inFlight = true
	from, id, spec := m, m.id, m.browse.spec
	seq, ctx, cancel := m.exportSlot.start()
	return func() tea.Msg {
		defer cancel()
		if target == targetInsert {
			doc, warnings, err := openapi.Generate(ctx, spec, opts)
			done := InsertMsg{From: from, Document: doc, Warnings: warnings}
			return exportedMsg{id: id, seq: seq, done: done, err: err}
		}
		summary, err := openapi.Export(ctx, spec, opts)
		done := ExportedMsg{From: from, Layout: layout, Summary: summary, OpenAfter: openAfter}
		return exportedMsg{id: id, seq: seq, done: done, err: err}
	}
}

func (m *Model) compactExport() bool {
	return m.cfg.Embedded || m.height <= compactCardHeightThreshold
}

func (m *Model) exportFrame() modalFrame {
	w := min(m.availableCardWidth(), exportCardMaxWidth)
	if !m.cfg.Embedded {
		w -= paneBorderWidth
	}
	return newModalFrame(w, !m.compactExport())
}

func (m *Model) exportFits(body string) bool {
	// Keep room for status even before an error appears.
	rows := cardTitleRows + cardHintRows + statusLineRows
	if !m.cfg.Embedded {
		rows += paneBorderHeight
	}
	if !m.compactExport() {
		rows += 3*cardSepRows + 2*modalSpaciousPadY
	}
	return lipgloss.Height(body)+rows <= m.height
}

func (m *Model) renderFieldInput(content string, focused, compact bool) string {
	innerW := m.exportFrame().contentW
	if compact {
		prefix := cursorBlank
		st := m.st.row
		if focused {
			prefix = m.st.rowSel.Render(cursorPrefix)
			st = m.st.rowSel
		}
		return ansi.Truncate(prefix+st.Render(content), innerW, "")
	}
	st := m.st.paneBorder.MaxWidth(innerW).Padding(0, panePadX)
	if focused {
		st = m.st.paneFocus.MaxWidth(innerW).Padding(0, panePadX)
	}
	return st.Render(content)
}

func (m *Model) renderToggleLine(text string, focused bool) string {
	maxW := max(m.exportFrame().contentW-len(cursorBlank), 1)
	text = ansi.Truncate(text, maxW, truncEllipsis)
	if focused {
		return m.st.rowSel.Render(cursorPrefix + text)
	}
	return m.st.row.Render(cursorBlank + text)
}

func (m *Model) renderExportCard(title, body, status, hints string) string {
	compact := m.compactExport()
	frame := m.exportFrame()
	innerW := frame.contentW

	switch {
	case !m.exportFits(body):
		body = m.st.muted.Render(ansi.Truncate(tooSmallNotice, innerW, truncEllipsis))
	case status != "" && compact:
		body += "\n" + status
	case status != "":
		body += "\n\n" + status
	}

	titleLine := m.st.title.Render(ansi.Truncate(title, innerW, truncEllipsis))
	hintLine := m.st.hint.Render(ansi.Truncate(hints, innerW, truncEllipsis))

	var parts []string
	if compact {
		parts = []string{titleLine, body, hintLine}
	} else {
		parts = []string{titleLine, "", body, "", hintLine}
	}
	content := lipgloss.JoinVertical(lipgloss.Left, parts...)

	return m.frameModalCard(content, frame)
}

func (m *Model) exportBody() string {
	compact := m.compactExport()
	innerW := m.exportFrame().contentW
	target := m.export.currentTarget()

	summary := fmt.Sprintf(
		"Selected: %d operation(s) · mode: %s · params: %s",
		len(m.browse.selected),
		m.browse.genMode,
		m.browse.paramScope,
	)

	var targetPills []string
	for i, t := range m.export.targets {
		label := exportTargetLabel(t, m.cfg.InsertFile, compact)
		if i == m.export.targetIdx {
			targetPills = append(targetPills, m.st.pillActive.Render(label))
		} else {
			targetPills = append(targetPills, m.st.pillInactive.Render(label))
		}
	}

	pillSep := "  "
	if compact {
		pillSep = " "
	}
	targetLine := strings.Join(targetPills, pillSep)
	if m.export.field == exportFieldTarget {
		targetLine = m.st.rowSel.Render(cursorPrefix) + targetLine
	} else {
		targetLine = cursorBlank + targetLine
	}
	targetLine = ansi.Truncate(targetLine, innerW, truncEllipsis)

	var lines []string
	appendSep := func() {
		if !compact {
			lines = append(lines, "")
		}
	}

	lines = append(lines, m.st.subtitle.Render(ansi.Truncate(summary, innerW, truncEllipsis)))
	appendSep()
	lines = append(lines,
		m.st.label.Render(ansi.Truncate("Export Target (←/→ or Space):", innerW, truncEllipsis)),
		targetLine,
	)

	if target != targetInsert {
		destLabel := "Output .http File Path:"
		if target == targetSplit {
			destLabel = "Output Directory (split by tag):"
		}
		appendSep()
		lines = append(lines,
			m.st.label.Render(ansi.Truncate(destLabel, innerW, truncEllipsis)),
			m.renderFieldInput(m.export.destInput.View(), m.export.field == exportFieldDest, compact),
		)
	}

	appendSep()
	lines = append(lines,
		m.st.label.Render(ansi.Truncate("Base URL Variable:", innerW, truncEllipsis)),
		m.renderFieldInput(m.export.baseInput.View(), m.export.field == exportFieldBaseVar, compact),
	)

	if target != targetInsert {
		appendSep()
		lines = append(lines, m.renderToggleLine(
			checkGlyph(m.export.overwrite())+" Overwrite existing file(s)",
			m.export.field == exportFieldOverwrite,
		))

		if m.cfg.OpenAfter {
			label := checkGlyph(m.export.openAfter) +
				" Open generated file after write"
			if m.cfg.Dirty {
				if compact {
					label += " (disabled: dirty buffer)"
				} else {
					label += " (disabled: unsaved changes in current buffer)"
				}
			}
			lines = append(lines, m.renderToggleLine(
				label,
				m.export.field == exportFieldOpenAfter,
			))
		}
	}

	return strings.Join(lines, "\n")
}

func (m *Model) renderExportView() string {
	innerW := m.exportFrame().contentW
	var status string
	if m.export.inFlight {
		status = m.st.subtitle.Render(ansi.Truncate("Exporting...", innerW, truncEllipsis))
	} else if m.export.err != "" {
		status = m.st.errText.Render(ansi.Truncate("Error: "+m.export.err, innerW, truncEllipsis))
	}

	hints := "Tab Next Field · ←/→ Target · Space Toggle · Enter Export · Esc Back"
	return m.renderExportCard("Export to Resterm", m.exportBody(), status, hints)
}

func exportTargetLabel(target exportTarget, currentFile string, compact bool) string {
	switch target {
	case targetInsert:
		if compact {
			return "Insert"
		}
		if currentFile != "" {
			return "Insert into " + filepath.Base(currentFile)
		}
		return "Insert into current .http"
	case targetFile:
		if compact {
			return "Write file"
		}
		return "Write .http file"
	default:
		return "Split by tag"
	}
}
