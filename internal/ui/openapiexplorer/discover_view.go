package openapiexplorer

import (
	"slices"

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
