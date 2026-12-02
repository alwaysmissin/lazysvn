package main

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type conflictKinds uint8

const (
	textConflict conflictKinds = 1 << iota
	propertyConflict
	treeConflict
)

func (k conflictKinds) String() string {
	var kinds []string
	if k&textConflict != 0 {
		kinds = append(kinds, "text")
	}
	if k&propertyConflict != 0 {
		kinds = append(kinds, "property")
	}
	if k&treeConflict != 0 {
		kinds = append(kinds, "tree")
	}
	return strings.Join(kinds, ", ")
}

func (m model) inConflictMode() bool {
	return m.mode == modeConflicts || m.mode == modeResolveChoice || m.mode == modeResolveConfirm || m.mode == modeMergeSections
}

// Status entries are sorted by path. Keep the selected path or its successor
// when other paths have appeared or disappeared since the last refresh.
func (m *model) loadConflicts() {
	selected := ""
	if len(m.conflicts) > 0 {
		selected = m.conflicts[m.conflictCursor].Path
	}
	m.conflicts = nil
	m.conflictCursor = 0
	for _, e := range m.entries {
		if e.Conflicts == 0 {
			continue
		}
		last := len(m.conflicts) - 1
		if last >= 0 && m.conflicts[last].Path == e.Path {
			m.conflicts[last].Conflicts |= e.Conflicts
			continue
		}
		m.conflicts = append(m.conflicts, e)
		if e.Path < selected {
			m.conflictCursor++
		}
	}
	if len(m.conflicts) == 0 {
		if m.mode != modeConflicts {
			return
		}
		m.mode = modeNormal
		if m.notice.level != noticeError {
			m.setNotice(noticeInfo, "No unresolved conflicts.")
		}
		return
	}
	m.conflictCursor = clamp(m.conflictCursor, 0, len(m.conflicts)-1)
}

func (m model) updateConflicts(key string) (model, tea.Cmd) {
	if m.running != opNone {
		return m, nil
	}
	if m.mode == modeMergeSections {
		return m.updateMergeSection(key)
	}
	if key == "esc" {
		switch m.mode {
		case modeResolveConfirm:
			m.mode = modeResolveChoice
		case modeResolveChoice:
			m.mode = modeConflicts
		default:
			m.mode = modeNormal
		}
		return m, nil
	}
	if m.mode == modeConflicts && (key == "r" || key == "R") {
		return m, m.refresh()
	}
	if m.statusLoading || m.statusErr != nil || len(m.conflicts) == 0 {
		return m, nil
	}
	entry := m.conflicts[m.conflictCursor]
	switch m.mode {
	case modeConflicts:
		switch key {
		case "up", "k":
			m.conflictCursor = max(0, m.conflictCursor-1)
		case "down", "j":
			m.conflictCursor = min(len(m.conflicts)-1, m.conflictCursor+1)
		case "enter":
			return m.openConflict(entry)
		}
	case modeResolveChoice:
		switch key {
		case "m", "i":
			return m.openConflict(entry)
		case "s":
			m.mode = modeConflicts
			return m, m.startOp(opRequest{op: opResolve, paths: []string{entry.Path}})
		case "p":
			m.mode = modeConflicts
			return m, nil
		case "r", "w":
			if m.mergeInfo == readingSections {
				return m, nil
			}
		default:
			return m, nil
		}
		m.mode = modeResolveConfirm
	case modeResolveConfirm:
		if key == "enter" {
			m.mode = modeConflicts
			return m, m.startOp(opRequest{op: opResolve, paths: []string{entry.Path}, accept: "working"})
		}
	}
	return m, nil
}

func (m model) openConflict(entry statusEntry) (model, tea.Cmd) {
	m.mode = modeResolveChoice
	m.merge, m.mergeInfo = nil, ""
	m.mergeSeq++
	if entry.Conflicts == textConflict {
		seq := m.mergeSeq
		m.mergeInfo = readingSections
		return m, func() tea.Msg {
			merge, err := readFileMerge(entry.Path)
			return fileMergeMsg{seq, merge, err}
		}
	}
	return m, nil
}

func (m model) conflictListLines(rows int) []string {
	if m.statusLoading {
		return []string{"Checking for conflicts..."}
	}
	if m.statusErr != nil {
		return []string{"Conflict status unavailable", "Press r to retry."}
	}
	lines := []string{fmt.Sprintf("Conflicts (%d)", len(m.conflicts))}
	count := max(0, rows-1)
	start := max(0, m.conflictCursor-count+1)
	for i := start; i < min(len(m.conflicts), start+count); i++ {
		e := m.conflicts[i]
		cursor := "  "
		if i == m.conflictCursor {
			cursor = "> "
		}
		lines = append(lines, fmt.Sprintf("%s[%s] %s", cursor, e.Conflicts, e.Path))
	}
	return lines
}

func (m model) resolveLines() []string {
	e := m.conflicts[m.conflictCursor]
	if m.mode == modeResolveConfirm {
		return []string{"Mark working copy resolved?", e.Path, "Enter to confirm, Esc to go back"}
	}
	return []string{e.Path, fmt.Sprintf("Conflicts: %s", e.Conflicts), m.mergeInfo,
		"r  Mark manually resolved", "p  Postpone", "s  Open SVN's native resolver and all options"}
}

func (m model) conflictFooter() string {
	switch m.mode {
	case modeMergeSections:
		if m.merge.message != "" {
			return m.merge.message
		}
		if m.merge.at == len(m.merge.sections) {
			return "Enter save reviewed merge   [ previous   a abort"
		}
		return fmt.Sprintf("[%s] Enter  1 incoming  2 local  12/21 both  e1/e2/eb edit  p postpone  a abort  [/] browse", m.merge.input)
	case modeResolveChoice:
		return "r mark manually resolved  p postpone  s native SVN  Esc back"
	case modeResolveConfirm:
		return "Enter confirm resolution  Esc back"
	default:
		if m.statusErr != nil {
			return "svn status failed.  r retry  Esc close"
		}
		return "j/k move  Enter resolve  r refresh  Esc close"
	}
}
