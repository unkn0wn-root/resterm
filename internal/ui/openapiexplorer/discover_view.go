package openapiexplorer

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/unkn0wn-root/resterm/internal/openapi"
)

type discoverScreen struct {
	root      string
	items     []openapi.DiscoveredSpec
	truncated bool
	cursor    int
	top       int
	err       string
}

func (d *discoverScreen) reset(root string, items []openapi.DiscoveredSpec, truncated bool) {
	d.root = root
	d.items = slices.Clone(items)
	d.truncated = truncated
	d.cursor = 0
	d.top = 0
	d.err = ""
}

func (d *discoverScreen) clamp(maxRows int) {
	d.top = scrollTop(d.cursor, d.top, len(d.items), maxRows)
}

func (m *Model) discoverVisibleRows() int {
	overhead := discoverHeaderRows + m.statusRows()
	if !m.isCompactCard() {
		overhead += cardSepRows
	}
	return max(m.cardBodyMaxLines()-overhead, 1)
}

func (m *Model) handleDiscoverKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q", "ctrl+c":
		if m.browse.spec != nil {
			m.discover.err = ""
			m.mode = modeBrowse
			return nil
		}
		return emitClose()
	case "j", "down":
		if m.discover.cursor < len(m.discover.items)-1 {
			m.discover.cursor++
			m.discover.clamp(m.discoverVisibleRows())
		}
		return nil
	case "k", "up":
		if m.discover.cursor > 0 {
			m.discover.cursor--
			m.discover.clamp(m.discoverVisibleRows())
		}
		return nil
	case "o":
		m.discover.err = ""
		m.openSourcePrompt()
		return textinput.Blink
	case "enter":
		picked := m.discover.items[m.discover.cursor]
		return m.startLoad(picked.Path, nil, m.source.resolveRefs, "Loading "+picked.RelPath+"...")
	}
	return nil
}

func (m *Model) discoverBody() string {
	maxRows := m.discoverVisibleRows()
	top := m.discover.top
	rowW := min(m.cardInnerWidth(), maxDiscoverRowWidth)

	headerText := fmt.Sprintf("Found %d OpenAPI/Swagger specs in %s", len(m.discover.items), m.discover.root)
	header := m.st.subtitle.Render(ansi.Truncate(headerText, rowW, truncEllipsis))
	lines := []string{header}
	if !m.isCompactCard() {
		lines = append(lines, "")
	}
	end := min(top+maxRows, len(m.discover.items))

	for i := top; i < end; i++ {
		sp := m.discover.items[i]
		cursor := cursorBlank
		st := m.st.row
		if i == m.discover.cursor {
			cursor = cursorPrefix
			st = m.st.rowSel
		}
		meta := "[" + sp.SpecVersion + "]"
		if sp.Title != "" {
			meta += " " + sp.Title
		}
		row := fmt.Sprintf("%s%s  %s", cursor, sp.RelPath, m.st.muted.Render(meta))
		lines = append(lines, st.Render(ansi.Truncate(row, rowW, truncEllipsis)))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderDiscoverView() string {
	rowW := min(m.cardInnerWidth(), maxDiscoverRowWidth)
	var status string
	switch {
	case m.discover.err != "":
		status = m.st.errText.Render(ansi.Truncate("Error: "+m.discover.err, rowW, truncEllipsis))
	case m.discover.truncated:
		note := fmt.Sprintf("Stopped at %d specs. Open a subdirectory to see more.", len(m.discover.items))
		status = m.st.muted.Render(ansi.Truncate(note, rowW, truncEllipsis))
	}

	hints := "j/k Move · Enter Open Spec · o Custom Path/URL · Esc Close"
	if m.browse.spec != nil {
		hints = "j/k Move · Enter Open Spec · o Custom Path/URL · Esc Back"
	}
	return m.renderCenteredCard("Discovered OpenAPI Specs", m.discoverBody(), status, hints)
}
