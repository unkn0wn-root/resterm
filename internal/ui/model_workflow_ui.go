package ui

import "strings"

func (m *Model) hasWorkflows() bool {
	return m.doc != nil && len(m.doc.Workflows) > 0
}

func (m *Model) syncWorkflowState() {
	if m.hasWorkflows() {
		return
	}
	m.setHistoryWorkflow("")
	if m.focus != focusWorkflows {
		return
	}
	switch {
	case m.doc != nil && len(m.doc.Requests) > 0:
		_ = m.setFocus(focusRequests)
	case len(m.fileList.Items()) > 0:
		_ = m.setFocus(focusFile)
	default:
		_ = m.setFocus(focusEditor)
	}
}

func (m *Model) setHistoryWorkflow(name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		if m.historyWorkflowName == "" && m.historyScope != historyScopeWorkflow {
			return
		}
		m.historyWorkflowName = ""
		if m.historyScope == historyScopeWorkflow {
			m.historyScope = historyScopeRequest
		}
		if m.ready {
			m.syncHistory()
		}
		return
	}
	if m.historyWorkflowName == name && m.historyScope == historyScopeWorkflow {
		return
	}
	m.historyWorkflowName = name
	m.historyScope = historyScopeWorkflow
	if m.ready {
		m.syncHistory()
	}
}
