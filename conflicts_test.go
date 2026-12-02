package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func finishConflictRefresh(t *testing.T, m model, cmd tea.Cmd) model {
	t.Helper()
	if cmd == nil {
		t.Fatal("missing status request")
	}
	msg := cmd().(statusMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	next, _ := m.Update(msg)
	return next.(model)
}

func TestMixedConflictChoicesAndFailedOperations(t *testing.T) {
	m := loaded()
	failure := errors.New("update interrupted")
	m, _ = m.onAction(actionMsg{op: opUpdate, result: svnResult{err: failure}})
	xml := `<status><target path="."><entry path="dir"><wc-status item="conflicted" props="conflicted" tree-conflicted="true"/></entry><entry path="prop"><wc-status item="modified" props="conflicted"/></entry></target></status>`
	entries, err := parseStatusXML([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	m = m.onStatus(statusMsg{seq: m.statusSeq, entries: entries})
	if len(m.conflicts) != 2 || m.conflicts[0].Conflicts.String() != "text, property, tree" || m.conflicts[1].Conflicts != propertyConflict || !strings.Contains(m.View(), "update interrupted") {
		t.Fatalf("failed update with conflicts: %s", m.View())
	}
	m, cmd := press(t, m, "enter", "m", "t")
	if m.mode != modeResolveChoice || cmd != nil {
		t.Fatal("mixed conflict allowed a hunk strategy")
	}
	m, cmd = press(t, m, "w", "enter")
	if m.running != opResolve || cmd == nil {
		t.Fatal("expected manual resolution")
	}
	m, _ = m.onAction(actionMsg{op: opResolve, result: svnResult{err: errors.New("strategy rejected")}})
	m = m.onStatus(statusMsg{seq: m.statusSeq, entries: entries})
	if m.mode != modeConflicts || !strings.Contains(m.View(), "strategy rejected") {
		t.Fatal(m.View())
	}
	m, _ = press(t, m, "r")
	m = m.onStatus(statusMsg{seq: m.statusSeq, err: errors.New("unreadable")})
	m, cmd = press(t, m, "enter")
	if cmd != nil || m.mode != modeConflicts || !strings.Contains(m.View(), "retry") {
		t.Fatal("stale list allowed resolution")
	}
	m, cmd = press(t, m, "r")
	if cmd == nil || !m.statusLoading {
		t.Fatal("missing retry")
	}
}

func TestUpdatePropertyAndTreeConflicts(t *testing.T) {
	f := newSVNFixture(t)
	f.write("property", "file\n")
	f.write("tree", "base\n")
	f.svn("add", "property", "tree")
	f.svn("propset", "example", "base", "property")
	f.svn("commit", "-m", "base")
	other := svnFixture{t: t, wc: filepath.Join(t.TempDir(), "wc")}
	f.svn("checkout", strings.TrimSpace(f.svn("info", "--show-item", "url")), other.wc)
	f.svn("propset", "example", "local", "property")
	f.write("tree", "local edit\n")
	other.svn("propset", "example", "incoming", "property")
	other.svn("delete", "tree")
	other.svn("commit", "-m", "incoming")
	t.Chdir(f.wc)
	m, am := f.act(f.model(), nil, "u")
	m, cmd := m.onAction(am)
	m = finishConflictRefresh(t, m, cmd)
	if len(m.conflicts) != 2 || m.conflicts[0].Conflicts != propertyConflict || m.conflicts[1].Conflicts != treeConflict {
		t.Fatalf("unexpected conflicts: %+v", m.conflicts)
	}
	for range 2 {
		m, cmd = press(t, m, "enter", "t")
		if m.mode != modeResolveChoice || cmd != nil {
			t.Fatal("hunk resolution allowed")
		}
		m, am = f.act(m, nil, "w", "enter")
		m, cmd = m.onAction(am)
		m = finishConflictRefresh(t, m, cmd)
	}
	if m.mode != modeNormal || strings.TrimSpace(f.svn("propget", "example", "property")) != "local" {
		t.Fatal("failed to retain working property")
	}
	if got, err := os.ReadFile("tree"); err != nil || string(got) != "local edit\n" {
		t.Fatalf("tree resolution: %q (%v)", got, err)
	}
}
