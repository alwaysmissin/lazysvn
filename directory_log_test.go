package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func wheelDirectoryLog(m model, button tea.MouseButton) (model, tea.Cmd) {
	pane := m.layout().preview.rect
	return m.onMouse(wheelMsg(button, pane.x+2, pane.y+2))
}

func loadDirectoryLogPage(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a directory log request")
	}
	msg := cmd().(previewMsg)
	if msg.result.err != nil {
		t.Fatalf("directory log failed:\n%s", msg.result.transcript())
	}
	next, _ := m.Update(msg)
	return next.(model)
}

func logRevisions(t *testing.T, m model) []int {
	t.Helper()
	var revisions []int
	for _, line := range m.preview.lines {
		if rev, ok := strings.CutPrefix(line, "r"); ok {
			number, _, ok := strings.Cut(rev, " | ")
			if ok {
				n, err := strconv.Atoi(number)
				if err != nil {
					t.Fatalf("bad revision in %q", line)
				}
				revisions = append(revisions, n)
			}
		}
	}
	return revisions
}

func TestDirectoryLogPaginatesFromWorkingCopyBase(t *testing.T) {
	f := newSVNFixture(t)
	t.Chdir(f.wc)
	root := strings.TrimSpace(f.svn("info", "--show-item", "repos-root-url"))
	revisions := []int{1}
	rev := 1
	for i := 2; i <= 42; i++ {
		if i == 23 || i == 31 {
			f.svn("mkdir", "-q", "-m", "outside trunk", fmt.Sprintf("%s/other%d", root, i))
			rev++
		}
		f.svn("mkdir", "-q", "-m", "Add directory & tests\n\nSecond line", fmt.Sprintf("%s/trunk/d%d", root, i))
		rev++
		revisions = append(revisions, rev)
	}
	f.svn("mkdir", "-q", "-m", "only in HEAD", root+"/trunk/head-only")

	for _, count := range []int{20, 42} {
		t.Run(fmt.Sprintf("%d entries", count), func(t *testing.T) {
			f.svn("update", "-q", "-r", strconv.Itoa(revisions[count-1]))
			m := f.model()
			if len(m.entries) != 0 {
				t.Fatalf("working copy is dirty: %+v", m.entries)
			}
			want := slices.Clone(revisions[:count])
			slices.Reverse(want)
			m, cmd := press(t, m, "L")
			for shown := min(count, 20); ; shown = min(count, shown+20) {
				offset := m.preview.scroll
				m = loadDirectoryLogPage(t, m, cmd)
				if m.preview.scroll != offset {
					t.Errorf("scroll moved from %d to %d on append", offset, m.preview.scroll)
				}
				if got := logRevisions(t, m); !slices.Equal(got, want[:shown]) {
					t.Fatalf("revisions = %v, want %v", got, want[:shown])
				}
				if shown == count {
					if m.preview.nextLogRevision != 0 || !strings.Contains(m.View(), "start of history") {
						t.Fatalf("expected end of pagination, next revision = %d", m.preview.nextLogRevision)
					}
					break
				}
				// The scroll that reaches the bottom starts the next request.
				bottom := len(m.preview.lines) - m.previewBodyRows()
				m.preview.scroll = bottom - 1
				m, cmd = wheelDirectoryLog(m, tea.MouseButtonWheelDown)
				if m.preview.scroll != bottom || !strings.Contains(m.View(), "loading...") {
					t.Fatalf("expected a pending request at the bottom, offset = %d", m.preview.scroll)
				}
				if _, extra := wheelDirectoryLog(m, tea.MouseButtonWheelDown); extra != nil {
					t.Fatal("second request started while a page was loading")
				}
			}
			if !slices.Contains(m.preview.lines, "Add directory & tests") || !slices.Contains(m.preview.lines, "Second line") {
				t.Error("multiline commit message did not survive XML parsing")
			}
			m.preview.scroll = len(m.preview.lines) - m.previewBodyRows()
			if _, extra := wheelDirectoryLog(m, tea.MouseButtonWheelDown); extra != nil {
				t.Error("reaching the oldest entry started another request")
			}
		})
	}
}

func TestDirectoryLogAtRevisionZero(t *testing.T) {
	f := newSVNFixture(t)
	root := strings.TrimSpace(f.svn("info", "--show-item", "repos-root-url"))
	wc := filepath.Join(t.TempDir(), "root")
	f.svn("checkout", "-q", "-r", "0", root, wc)
	t.Chdir(wc)
	m, cmd := press(t, f.model(), "L")
	m = loadDirectoryLogPage(t, m, cmd)
	if !slices.Equal(m.preview.lines, []string{"No log entries."}) || m.preview.nextLogRevision != 0 {
		t.Fatalf("expected empty history at r0, got %+v", m.preview)
	}
}

func TestDirectoryLogRetryAndStaleResponse(t *testing.T) {
	m, cmd := press(t, loaded(), "L")
	if cmd == nil {
		t.Fatal("Shift+L did not start a request")
	}
	// Status refreshes must leave a directory request active even when the
	// Changes list is empty.
	next, _ := m.Update(statusMsg{seq: m.statusSeq})
	m = next.(model)
	first := previewMsg{
		seq: m.previewSeq, kind: previewDirectoryLog,
		logPage: directoryLogPage{lines: []string{"r50 | author"}, nextRevision: 49},
	}
	m = m.onPreview(first)
	if _, cmd = wheelDirectoryLog(m, tea.MouseButtonWheelUp); cmd != nil {
		t.Fatal("scrolling up started pagination")
	}
	m, cmd = wheelDirectoryLog(m, tea.MouseButtonWheelDown)
	if cmd == nil {
		t.Fatal("scrolling down did not start pagination for a short preview")
	}
	failed := previewMsg{
		seq: m.previewSeq, kind: previewDirectoryLog,
		result:  svnResult{args: []string{"log"}, err: errors.New("connection failed")},
		logPage: directoryLogPage{older: true},
	}
	m = m.onPreview(failed)
	if !slices.Equal(m.preview.lines, first.logPage.lines) || m.preview.nextLogRevision != 49 ||
		!strings.Contains(m.View(), "scroll to retry") {
		t.Fatalf("failure lost the loaded page or retry prompt: %+v", m.preview)
	}
	m, cmd = wheelDirectoryLog(m, tea.MouseButtonWheelDown)
	if cmd == nil || m.previewSeq == failed.seq {
		t.Fatal("scrolling down did not retry pagination")
	}
	retried := previewMsg{
		seq: m.previewSeq, kind: previewDirectoryLog,
		logPage: directoryLogPage{older: true, lines: []string{"r48 | author"}},
	}
	if recovered := m.onPreview(retried); len(recovered.preview.lines) != 2 || recovered.preview.logLoadFailed {
		t.Fatalf("retry did not append the page: %+v", recovered.preview)
	}
	for _, k := range []string{"L", "?"} {
		replaced, _ := press(t, m, k)
		after := replaced.onPreview(retried)
		if after.preview.kind != replaced.preview.kind || !slices.Equal(after.preview.lines, replaced.preview.lines) ||
			after.loadingPreview != replaced.loadingPreview {
			t.Errorf("a stale page changed the preview after %q", k)
		}
	}
}
