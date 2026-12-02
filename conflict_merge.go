package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

const readingSections = "Reading conflict sections..."

// Offsets are into the original working file, including its line endings.
// Only the spans bounded by complete SVN conflict markers may be replaced.
type conflictSection struct {
	start, mine, mineEnd, incoming, endIncoming, end int
	line                                             int
	choice, edited                                   string
}

type fileMerge struct {
	path, original             string
	sections                   []conflictSection
	at, scroll                 int
	input, message             string
	cachedWidth, cachedSection int
	cachedLines                []string
}

func readMergeFile(path string) (string, os.FileMode, error) {
	const maxSize = 16 << 20
	st, err := os.Lstat(path)
	if err != nil {
		return "", 0, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxSize {
		return "", 0, fmt.Errorf("Use the SVN resolver for this file type or size")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return "", 0, err
	}
	if len(data) > maxSize || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", 0, fmt.Errorf("No inline text comparison for binary or non-UTF-8 data")
	}
	return string(data), st.Mode(), nil
}

func readFileMerge(path string) (*fileMerge, error) {
	text, _, err := readMergeFile(path)
	if err != nil {
		return nil, err
	}
	m := &fileMerge{path: path, original: text}
	var h conflictSection
	state, pos, lineNo := 0, 0, 0
	for raw := range strings.SplitAfterSeq(text, "\n") {
		lineNo++
		line := strings.TrimRight(raw, "\r\n")
		end := pos + len(raw)
		switch {
		case strings.HasPrefix(line, "<<<<<<< "):
			if line != "<<<<<<< .mine" && line != "<<<<<<< .working" {
				return nil, fmt.Errorf("Unrecognized conflict marker at line %d; use the native resolver", lineNo)
			}
			if state != 0 {
				return nil, fmt.Errorf("Nested conflict markers; review manually")
			}
			h = conflictSection{start: pos, mine: end, line: lineNo}
			state = 1
		case strings.HasPrefix(line, "||||||| ") && state != 0:
			if state != 1 {
				return nil, fmt.Errorf("Ambiguous base marker at line %d", lineNo)
			}
			h.mineEnd = pos
			state = 2
		case line == "=======" && state != 0:
			if state == 3 {
				return nil, fmt.Errorf("Ambiguous separator at line %d", lineNo)
			}
			if state == 1 {
				h.mineEnd = pos
			}
			h.incoming = end
			state = 3
		case strings.HasPrefix(line, ">>>>>>> "):
			if state != 3 {
				return nil, fmt.Errorf("Unexpected end marker at line %d", lineNo)
			}
			h.endIncoming, h.end = pos, end
			m.sections = append(m.sections, h)
			state = 0
		}
		pos = end
	}
	if state != 0 {
		return nil, fmt.Errorf("Incomplete conflict markers; review manually")
	}
	return m, nil
}

// Write only after review. If someone edits the file while the dialog is
// open, preserve their edit and require a fresh review.
func (m *fileMerge) apply() (postponed bool, err error) {
	text, mode, err := readMergeFile(m.path)
	if err != nil {
		return false, err
	}
	if text != m.original {
		return false, fmt.Errorf("File changed since review; reopen the conflict")
	}
	var out strings.Builder
	pos := 0
	for _, h := range m.sections {
		out.WriteString(text[pos:h.start])
		theirs, mine := text[h.incoming:h.endIncoming], text[h.mine:h.mineEnd]
		switch h.choice {
		case "1":
			out.WriteString(theirs)
		case "2":
			out.WriteString(mine)
		case "12":
			out.WriteString(theirs)
			out.WriteString(mine)
		case "21":
			out.WriteString(mine)
			out.WriteString(theirs)
		case "e1", "e2", "eb":
			out.WriteString(h.edited)
		case "p":
			out.WriteString(text[h.start:h.end])
			postponed = true
		default:
			return false, fmt.Errorf("Missing choice at line %d", h.line)
		}
		pos = h.end
	}
	out.WriteString(text[pos:])
	if out.String() == text {
		return postponed, nil
	}
	f, err := os.CreateTemp(filepath.Dir(m.path), ".lazysvn-merge-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(out.String())
	if err == nil {
		err = f.Chmod(mode.Perm())
	}
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	current, currentMode, err := readMergeFile(m.path)
	if err != nil {
		return false, err
	}
	if current != text || currentMode != mode {
		return false, fmt.Errorf("File changed during save; reopen the conflict")
	}
	return postponed, os.Rename(f.Name(), m.path)
}

func sectionLines(text string) []string {
	if text == "" {
		return []string{"(empty)"}
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func wrapSectionLine(line string, width int) []string {
	line = strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return '�'
		}
		return r
	}, strings.TrimSuffix(line, "\r"))
	return strings.Split(ansi.Hardwrap(expandTabs(line), width, true), "\n")
}

type fileMergeMsg struct {
	seq   uint64
	merge *fileMerge
	err   error
}

func (m model) updateMergeSection(key string) (model, tea.Cmd) {
	f := m.merge
	f.message = ""
	switch key {
	case "a", "esc":
		m.merge = nil
		m.mode = modeResolveChoice
		m.mergeInfo = "Draft discarded. Press m to review the file again."
	case "s", "?":
		f.message = "1 incoming, 2 local, 12/21 both, e1/e2/eb edit, p postpone. a returns to the file menu."
	case "[":
		f.at = max(0, f.at-1)
		f.input = ""
		f.scroll = 0
	case "]":
		f.at = min(len(f.sections)-1, f.at+1)
		f.input = ""
		f.scroll = 0
	case "up", "k":
		m.scrollMerge(-1)
	case "down", "j":
		m.scrollMerge(1)
	case "pgup":
		m.scrollMerge(-m.previewBodyRows())
	case "pgdown":
		m.scrollMerge(m.previewBodyRows())
	case "backspace":
		f.input = ""
	case "1", "2", "12", "21", "p", "e", "b", "e1", "e2", "eb":
		if f.at < len(f.sections) {
			if (f.input == "1" && key == "2") || (f.input == "2" && key == "1") || (f.input == "e" && (key == "1" || key == "2" || key == "b")) {
				f.input += key
			} else {
				f.input = key
			}
		}
	case "enter", "r":
		if f.at == len(f.sections) {
			m.mode = modeConflicts
			m.merge = nil
			return m, m.startOp(opRequest{op: opResolve, paths: []string{f.path}, accept: "working", merge: f})
		}
		if key == "r" || f.input == "" || f.input == "b" || f.input == "e" {
			return m, nil
		}
		if strings.HasPrefix(f.input, "e") {
			return m, editMergeSection(m.mergeSeq, f.at, f.input, f)
		}
		f.choose(f.input, "")
	}
	return m, nil
}

func (f *fileMerge) choose(choice, edited string) {
	f.sections[f.at].choice = choice
	f.sections[f.at].edited = edited
	f.at++
	if f.at == len(f.sections) {
		for i, h := range f.sections {
			if h.choice == "" {
				f.at = i
				break
			}
		}
	}
	f.input = ""
	f.scroll = 0
}

func (f *fileMerge) sideLines(width int) []string {
	if f.cachedWidth == width && f.cachedSection == f.at && f.cachedLines != nil {
		return f.cachedLines
	}
	h := f.sections[f.at]
	left := sectionLines(f.original[h.incoming:h.endIncoming])
	right := sectionLines(f.original[h.mine:h.mineEnd])
	var lines []string
	if width < 54 {
		for _, side := range []struct {
			label   string
			content []string
		}{{"(1) Incoming", left}, {"(2) Local", right}} {
			lines = append(lines, side.label)
			for _, line := range side.content {
				lines = append(lines, wrapSectionLine(line, width)...)
			}
		}
	} else {
		leftW := (width - 3) / 2
		lines = append(lines, padRight("(1) Incoming", leftW)+" │ (2) Local")
		for row := 0; row < max(len(left), len(right)); row++ {
			var a, b []string
			if row < len(left) {
				a = wrapSectionLine(left[row], leftW)
			}
			if row < len(right) {
				b = wrapSectionLine(right[row], width-leftW-3)
			}
			for n := 0; n < max(len(a), len(b)); n++ {
				var l, r string
				if n < len(a) {
					l = a[n]
				}
				if n < len(b) {
					r = b[n]
				}
				lines = append(lines, padRight(l, leftW)+" │ "+r)
			}
		}
	}
	f.cachedWidth, f.cachedSection, f.cachedLines = width, f.at, lines
	return lines
}

func (m model) scrollMerge(delta int) {
	f := m.merge
	if f.at == len(f.sections) {
		return
	}
	p := m.layout().preview
	f.scroll = clamp(f.scroll+delta, 0, max(0, len(f.sideLines(p.textWidth()))-p.textHeight()+1))
}

func (m model) mergeLines(width, rows int) []string {
	f := m.merge
	if f.at == len(f.sections) {
		postponed := 0
		for _, h := range f.sections {
			if h.choice == "p" {
				postponed++
			}
		}
		note := "Enter/r: save and mark this file resolved"
		if postponed > 0 {
			note = "Enter: save and leave the file conflicted"
		}
		return truncateLines([]string{f.path, fmt.Sprintf("%d sections reviewed, %d postponed", len(f.sections), postponed), note, "a: discard draft"}, width)
	}
	h := f.sections[f.at]
	title := fmt.Sprintf("Section %d/%d  line %d", f.at+1, len(f.sections), h.line)
	if h.choice != "" {
		title += "  [" + h.choice + "]"
	}
	lines := []string{truncate(title, width)}
	body := f.sideLines(width)
	start := min(f.scroll, max(0, len(body)-rows+1))
	return append(lines, body[start:min(len(body), start+rows-1)]...)
}
