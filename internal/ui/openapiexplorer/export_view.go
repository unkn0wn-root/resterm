package openapiexplorer

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
	"github.com/unkn0wn-root/resterm/internal/openapi/generator"
)

const (
	destInputCharLimit    = 512
	baseVarInputCharLimit = 128

	exportInsertBoxedRows      = 16 // pad(2) + header(4) + target(3) + baseVar(5) + footer(2)
	exportInsertAiryRows       = 14 // pad(2) + header(4) + target(3) + baseVar(3) + footer(2)
	exportInsertCompactRows    = 8  // title(1) + summary(1) + target(2) + baseVar(2) + reserved status(1) + hints(1)
	exportFileExtraBoxedRows   = 7  // dest(5) + overwrite(1) + blank(1)
	exportFileExtraAiryRows    = 5  // dest(3) + overwrite(1) + blank(1)
	exportFileExtraCompactRows = 3  // dest(2) + overwrite(1)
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

type targetLabelMode uint8

const (
	targetLabelFull targetLabelMode = iota
	targetLabelMedium
	targetLabelCompact
	targetLabelShort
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

func newExportScreen(baseVar string, openAfter, insert bool, st styles) exportScreen {
	destIn := textinput.New()
	destIn.Prompt = ""
	destIn.PlaceholderStyle = st.muted
	destIn.CharLimit = destInputCharLimit

	baseIn := textinput.New()
	baseIn.Prompt = ""
	baseIn.Placeholder = generator.DefaultBaseURLVariable
	baseIn.PlaceholderStyle = st.muted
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

func (e *exportScreen) syncWidth(inW int) {
	resizeInput(&e.destInput, inW)
	resizeInput(&e.baseInput, inW)
}

func (m *Model) syncExportLayout() {
	m.export.syncWidth(m.exportLayout().inputW)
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
	var cmd tea.Cmd
	switch e.field {
	case exportFieldDest:
		prev := e.destInput.Value()
		e.destInput, cmd = e.destInput.Update(msg)
		if e.destInput.Value() != prev {
			e.err = ""
		}
	case exportFieldBaseVar:
		prev := e.baseInput.Value()
		e.baseInput, cmd = e.baseInput.Update(msg)
		if e.baseInput.Value() != prev {
			e.err = ""
		}
	}
	return cmd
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

func exportRows(hasDest, openAfter bool) formRows {
	r := formRows{exportInsertBoxedRows, exportInsertAiryRows, exportInsertCompactRows}
	if !hasDest {
		return r
	}
	r.boxed += exportFileExtraBoxedRows
	r.airy += exportFileExtraAiryRows
	r.compact += exportFileExtraCompactRows
	if openAfter {
		r.boxed++
		r.airy++
		r.compact++
	}
	return r
}

func (m *Model) exportLayout() formLayout {
	text, isErr := m.exportStatusText()
	// Every target takes the file targets' tier, so switching never restyles the card.
	return m.formLayout(
		exportRows(true, m.cfg.OpenAfter),
		exportRows(m.export.currentTarget() != targetInsert, m.cfg.OpenAfter),
		text, isErr,
	)
}

func (m *Model) exportFits() bool {
	return m.exportLayout().fits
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
	m.syncExportLayout()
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

// The generator decides whether the export declares a base variable. Keep
// keyboard navigation, the preview and validation in sync with that decision.
func (m *Model) exportBaseURL() (url, unusedReason string) {
	if !m.browse.genMode.WritesRequests() {
		return "", "unused in mocks mode"
	}
	url, err := generator.DeclaredBaseURL(m.browse.spec, m.browse.serverIdx)
	if err != nil {
		return "", "unused, server ignored"
	}
	if url == "" {
		return "", "unused, no base URL"
	}
	return url, ""
}

func (m *Model) activeExportFields() []exportField {
	fields := []exportField{exportFieldTarget}
	hasDest := m.export.currentTarget() != targetInsert
	if hasDest {
		fields = append(fields, exportFieldDest)
	}
	if url, _ := m.exportBaseURL(); url != "" {
		fields = append(fields, exportFieldBaseVar)
	}
	if hasDest {
		fields = append(fields, exportFieldOverwrite)
		if m.cfg.OpenAfter {
			fields = append(fields, exportFieldOpenAfter)
		}
	}
	return fields
}

func (m *Model) stepExportField(delta int) {
	fields := m.activeExportFields()
	curIdx := max(slices.Index(fields, m.export.field), 0)
	m.export.field = fields[stepIndex(curIdx, len(fields), delta)]
	m.export.syncFocus()
}

func (m *Model) stepExportTarget(delta int) {
	m.export.targetIdx = stepIndex(m.export.targetIdx, len(m.export.targets), delta)
	m.export.err = ""
	m.syncExportDestinationDefault()
	m.syncExportLayout()
}

func (m *Model) handleExportKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.mode = modeBrowse
		m.export.err = ""
		m.export.blur()
		return nil
	case "ctrl+c":
		return emitClose()
	case "tab", "down":
		m.stepExportField(1)
		return nil
	case "shift+tab", "up":
		m.stepExportField(-1)
		return nil
	case "left", "h":
		if m.export.field == exportFieldTarget {
			m.stepExportTarget(-1)
			return nil
		}
	case "right", "l":
		if m.export.field == exportFieldTarget {
			m.stepExportTarget(1)
			return nil
		}
	case " ":
		switch m.export.field {
		case exportFieldTarget:
			m.stepExportTarget(1)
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

	return m.export.updateInputs(msg)
}

func (m *Model) submitExport() tea.Cmd {
	target := m.export.currentTarget()
	dest := m.export.destValue()
	if target != targetInsert {
		if dest == "" {
			m.export.err = "Enter a destination path."
			m.export.field = exportFieldDest
			m.export.syncFocus()
			return nil
		}
		dest = m.joinDir(dest)
	}

	if url, _ := m.exportBaseURL(); url != "" {
		baseVar := cmp.Or(strings.TrimSpace(m.export.baseInput.Value()), generator.DefaultBaseURLVariable)
		if err := generator.ValidateBaseURLVariable(baseVar); err != nil {
			m.export.err = err.Error()
			m.export.field = exportFieldBaseVar
			m.export.syncFocus()
			return nil
		}
		m.browse.baseVar = baseVar
	}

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
			BaseURLVariable:      m.browse.baseVar,
			PreferredServerIndex: m.browse.serverIdx,
			Mode:                 m.browse.genMode,
			ParamScope:           m.browse.paramScope,
		},
	}

	m.export.err = ""
	m.export.inFlight = true
	m.export.blur()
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

func (m *Model) renderExportView() string {
	lay := m.exportLayout()
	if !lay.fits {
		return m.renderModalTooSmall("Export to Resterm", true, lay.modalFrame)
	}
	if lay.tier == formTierCompact {
		return m.renderExportCompact(lay)
	}
	return m.renderExportSpacious(lay)
}

func (m *Model) renderExportSpacious(lay formLayout) string {
	target := m.export.currentTarget()
	lines := []string{
		m.renderSplitLine("Export to Resterm", "Export", m.exportHeaderTag(), m.st.title, m.st.muted, lay.contentW),
		m.st.muted.Render(m.exportSubtitle(lay.contentW)),
		m.renderModalRule(lay.contentW, ""),
		"",
		m.renderModalFieldLabel(
			"Export Target",
			m.exportTargetMeta(),
			m.export.field == exportFieldTarget,
			lay.contentW,
		),
		m.renderExportTargets(lay),
		"",
	}

	if target != targetInsert {
		destLabel := m.exportDestLabel(false)
		destMeta := m.exportDestMeta(lay.contentW - ansi.StringWidth(destLabel) - modalSplitMinGap)
		lines = append(lines,
			m.renderModalFieldLabel(destLabel, destMeta, m.export.field == exportFieldDest, lay.contentW),
			m.renderModalInput(m.export.destInput, lay.inputW, lay.contentW, lay.tier),
			"",
		)
	}

	lines = append(lines, m.renderExportBaseVar(lay), "")

	if target != targetInsert {
		lines = append(lines, m.renderExportToggleRows(lay)...)
		lines = append(lines, "")
	}

	lines = append(lines, m.renderModalStatus(lay.status, m.st.subtitle)...)
	lines = append(lines,
		m.renderModalRule(lay.contentW, ""),
		m.renderExportHints(lay),
	)
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}

func (m *Model) renderExportCompact(lay formLayout) string {
	target := m.export.currentTarget()
	lines := []string{
		m.renderSplitLine("Export to Resterm", "Export", m.exportHeaderTag(), m.st.title, m.st.muted, lay.contentW),
		m.st.muted.Render(m.exportSubtitle(lay.contentW)),
		m.st.label.Render(truncateLine("Export Target:", lay.contentW)),
		m.renderExportTargets(lay),
	}

	if target != targetInsert {
		lines = append(lines,
			m.st.label.Render(truncateLine(m.exportDestLabel(true), lay.contentW)),
			m.renderModalInput(m.export.destInput, lay.inputW, lay.contentW, lay.tier),
		)
	}

	lines = append(lines, m.renderExportBaseVar(lay))

	if target != targetInsert {
		lines = append(lines, m.renderExportToggleRows(lay)...)
	}

	lines = append(lines, m.renderModalStatus(lay.status, m.st.subtitle)...)
	lines = append(lines, m.renderExportHints(lay))
	return m.frameModalCard(strings.Join(lines, "\n"), lay.modalFrame)
}

func (m *Model) exportHeaderTag() string {
	n := len(m.browse.selected)
	if n == 1 {
		return "1 operation"
	}
	return fmt.Sprintf("%d operations", n)
}

func (m *Model) exportSubtitle(maxW int) string {
	meta := "mode: " + string(m.browse.genMode)
	if m.browse.genMode.WritesRequests() {
		meta += " · params: " + string(m.browse.paramScope)
	}
	title := ""
	if m.browse.spec != nil {
		title = singleLineText(m.browse.spec.Title)
	}
	if title == "" {
		return truncateLine(meta, maxW)
	}
	const sep = " · "
	full := title + sep + meta
	if ansi.StringWidth(full) <= maxW {
		return full
	}
	// Keep the mode/params summary intact by truncating only the spec title when room allows.
	if titleW := maxW - ansi.StringWidth(sep) - ansi.StringWidth(meta); titleW >= modalSplitMinLeft {
		return truncateLine(title, titleW) + sep + meta
	}
	return truncateLine(meta, maxW)
}

func (m *Model) exportTargetMeta() string {
	switch m.export.currentTarget() {
	case targetInsert:
		return "appends to active buffer"
	case targetFile:
		return "single .http file"
	default:
		return "one .http file per tag"
	}
}

func (m *Model) exportDestLabel(compact bool) string {
	if m.export.currentTarget() == targetSplit {
		if compact {
			return "Output Directory:"
		}
		return "Output Directory"
	}
	if compact {
		return "Output .http File Path:"
	}
	return "Output .http File Path"
}

func (m *Model) exportDestMeta(maxW int) string {
	raw := m.export.destValue()
	if raw == "" {
		return "required"
	}
	dir := filepath.Clean(m.joinDir(raw))
	if m.export.currentTarget() != targetSplit {
		dir = filepath.Dir(dir)
	}
	if !filepath.IsAbs(dir) {
		return truncateLine("relative to current directory", maxW)
	}
	const prefix = "in "
	return prefix + truncateLeft(shortenHome(dir), maxW-ansi.StringWidth(prefix), truncEllipsis)
}

func (m *Model) renderExportBaseVar(lay formLayout) string {
	label := "Base URL Variable"
	if lay.tier == formTierCompact {
		label += ":"
	}
	maxW := lay.contentW - ansi.StringWidth(label) - modalSplitMinGap
	in := m.export.baseInput
	url, meta := m.exportBaseURL()
	if url == "" {
		in.TextStyle = m.st.muted
		if ansi.StringWidth(meta) > maxW {
			meta = "unused"
		}
	} else {
		prefix := "= "
		if m.export.currentTarget() == targetInsert {
			// MergeIntoBuffer keeps an existing declaration with the same name.
			prefix = "if unset · "
		}
		// In compact layouts omit a partial URL and keep the full field label.
		if lay.tier.spacious() || ansi.StringWidth(prefix)+ansi.StringWidth(url) <= maxW {
			meta = truncateLine(prefix+url, maxW)
		}
	}

	labelStyle := m.st.label
	if lay.tier.spacious() && m.export.field != exportFieldBaseVar {
		labelStyle = m.st.subtitle
	}
	return m.renderSplitLine(label, "Base URL", meta, labelStyle, m.st.muted, lay.contentW) + "\n" +
		m.renderModalInput(in, lay.inputW, lay.contentW, lay.tier)
}

func (m *Model) renderExportTargets(lay formLayout) string {
	spacious := lay.tier.spacious()
	inset := 0
	if spacious {
		inset = modalRowInsetX
	}
	pad := strings.Repeat(" ", inset)
	avail := max(lay.contentW-2*inset-modalCursorWidth, 1)
	pills := m.renderExportTargetPills(avail, spacious)
	if m.export.field == exportFieldTarget {
		return pad + m.st.hintKey.Render(modalCursor) + pills
	}
	return pad + cursorBlank + pills
}

func (m *Model) renderExportTargetPills(availW int, spacious bool) string {
	type pillAttempt struct {
		mode targetLabelMode
		sep  string
	}
	attempts := []pillAttempt{
		{targetLabelCompact, " "},
		{targetLabelShort, " "},
	}
	if spacious {
		attempts = []pillAttempt{
			{targetLabelFull, "  "},
			{targetLabelMedium, "  "},
			{targetLabelCompact, " "},
			{targetLabelShort, " "},
		}
	}

	var last string
	for _, a := range attempts {
		rendered := m.joinExportTargetPills(a.mode, a.sep)
		if ansi.StringWidth(rendered) <= availW {
			return rendered
		}
		last = rendered
	}
	return ansi.Truncate(last, availW, truncEllipsis)
}

func (m *Model) joinExportTargetPills(mode targetLabelMode, sep string) string {
	pills := make([]string, 0, len(m.export.targets))
	for i, t := range m.export.targets {
		label := exportTargetLabel(t, m.cfg.InsertFile, mode)
		if i == m.export.targetIdx {
			pills = append(pills, m.st.pillActive.Render(label))
		} else {
			pills = append(pills, m.st.pillInactive.Render(label))
		}
	}
	return strings.Join(pills, sep)
}

func (m *Model) renderExportToggleRows(lay formLayout) []string {
	overwriteLabel := "Overwrite existing file"
	if m.export.currentTarget() == targetSplit {
		overwriteLabel = "Overwrite existing files"
	}
	rows := []string{
		m.renderModalToggle(modalToggle{
			texts:   []toggleText{{label: overwriteLabel}},
			checked: m.export.overwrite(),
			focused: m.export.field == exportFieldOverwrite,
		}, lay.contentW, lay.tier),
	}

	if m.cfg.OpenAfter {
		rows = append(rows, m.renderModalToggle(modalToggle{
			texts:    m.exportOpenAfterTexts(),
			checked:  m.export.openAfter,
			focused:  m.export.field == exportFieldOpenAfter,
			disabled: m.cfg.Dirty,
		}, lay.contentW, lay.tier))
	}
	return rows
}

func (m *Model) exportOpenAfterTexts() []toggleText {
	const label, short = "Open generated file after write", "Open generated file"
	if m.cfg.Dirty {
		const reason = "disabled · unsaved changes"
		return []toggleText{{label, reason}, {short, reason}, {short, "disabled"}}
	}
	if m.export.currentTarget() == targetSplit {
		return []toggleText{{label, "opens first file"}, {label, ""}}
	}
	return []toggleText{{label, ""}}
}

func (m *Model) exportStatusText() (text string, isErr bool) {
	switch {
	case m.export.inFlight:
		if m.export.currentTarget() == targetInsert {
			if m.cfg.InsertFile != "" {
				return "Inserting into " + filepath.Base(m.cfg.InsertFile) + "...", false
			}
			return "Inserting...", false
		}
		return "Exporting...", false
	case m.export.err != "":
		return "Error: " + m.export.err, true
	default:
		return "", false
	}
}

func (m *Model) renderExportHints(lay formLayout) string {
	spacious := lay.tier.spacious()
	if m.export.inFlight {
		return m.renderHintVariants([][]hintPair{{{"Ctrl+C", "Close"}}}, lay.contentW, spacious)
	}

	field := hintPair{"Tab", "Field"}
	target := hintPair{"←/→", "Target"}
	back := escapeHint(true)
	if m.export.currentTarget() == targetInsert {
		submit := hintPair{"Enter", "Insert"}
		if len(m.activeExportFields()) == 1 {
			return m.renderHintVariants([][]hintPair{
				{target, submit, back},
				{submit, back},
			}, lay.contentW, spacious)
		}
		return m.renderHintVariants([][]hintPair{
			{field, target, submit, back},
			{field, submit, back},
			{submit, back},
		}, lay.contentW, spacious)
	}
	submit := hintPair{"Enter", "Export"}
	return m.renderHintVariants([][]hintPair{
		{field, target, {"Space", "Toggle"}, submit, back},
		{field, target, submit, back},
		{field, submit, back},
		{submit, back},
	}, lay.contentW, spacious)
}

func exportTargetLabel(target exportTarget, currentFile string, mode targetLabelMode) string {
	switch target {
	case targetInsert:
		switch mode {
		case targetLabelFull:
			if currentFile != "" {
				return "Insert into " + filepath.Base(currentFile)
			}
			return "Insert into current"
		case targetLabelMedium:
			return "Insert into current"
		default:
			return "Insert"
		}
	case targetFile:
		switch mode {
		case targetLabelFull, targetLabelMedium:
			return "Write .http file"
		case targetLabelCompact:
			return "Write file"
		default:
			return "File"
		}
	default:
		if mode == targetLabelShort {
			return "Split"
		}
		return "Split by tag"
	}
}
