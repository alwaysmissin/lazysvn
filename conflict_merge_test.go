package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sectionFixture = "before\r\n<<<<<<< .mine\r\nlocal\r\n||||||| .r1\r\nbase\r\n=======\r\nincoming\r\n>>>>>>> .r2\r\nafter"

func TestReviewBothOrdersAbortAndStaleFile(t *testing.T) {
	for _, tc := range []struct{ first, second, want string }{
		{"1", "2", "incoming\r\nlocal\r\n"}, {"2", "1", "local\r\nincoming\r\n"},
	} {
		path := filepath.Join(t.TempDir(), "source")
		if err := os.WriteFile(path, []byte(sectionFixture), 0755); err != nil {
			t.Fatal(err)
		}
		merge, err := readFileMerge(path)
		if err != nil {
			t.Fatal(err)
		}
		m := initialModel()
		m.mode, m.merge = modeMergeSections, merge
		m, _ = press(t, m, tc.first, tc.second, "enter", "a")
		if got, _ := os.ReadFile(path); string(got) != sectionFixture || m.mode != modeResolveChoice {
			t.Fatal("aborted draft changed file")
		}
		merge, err = readFileMerge(path)
		if err != nil {
			t.Fatal(err)
		}
		m.mode, m.merge = modeMergeSections, merge
		m, _ = press(t, m, tc.first, tc.second, "enter")
		if postponed, err := m.merge.apply(); err != nil || postponed {
			t.Fatalf("apply: %v", err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "before\r\n"+tc.want+"after" {
			t.Fatalf("merged bytes: %q (%v)", got, err)
		}
		if _, err := m.merge.apply(); err == nil {
			t.Fatal("accepted a stale snapshot")
		}
	}
}

func TestInvalidConflictData(t *testing.T) {
	for _, data := range []string{"binary\x00data", strings.Split(sectionFixture, ">>>>>>>")[0]} {
		path := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readFileMerge(path); err == nil {
			t.Errorf("offered inline merge for %q", data)
		}
	}
}

func TestUpdateAndResolveConflictingHunks(t *testing.T) {
	f := newSVNFixture(t)
	paths := []string{"-mine@file", "remote", "working"}
	base := "top\na\nb\nc\nbase\nd\ne\nf\nsecond\ng\nh\ni\nbottom\n"
	for _, p := range paths {
		f.write(p, base)
	}
	f.svn("add", "--", "-mine@file@", "remote", "working")
	f.svn("commit", "-m", "base")
	other := svnFixture{t: t, wc: filepath.Join(t.TempDir(), "wc")}
	f.svn("checkout", strings.TrimSpace(f.svn("info", "--show-item", "url")), other.wc)
	local := strings.NewReplacer("top", "local top", "base", "mine", "second", "local second").Replace(base)
	incoming := strings.NewReplacer("base", "theirs", "bottom", "incoming bottom", "second", "remote second").Replace(base)
	for _, p := range paths {
		f.write(p, local)
		other.write(p, incoming)
	}
	other.svn("commit", "-m", "incoming")
	t.Chdir(f.wc)
	m := f.model()
	m.applyFilter(changeFilter{path: "hidden"})
	m, am := f.act(m, nil, "u")
	m, cmd := m.onAction(am)
	m = finishConflictRefresh(t, m, cmd)
	if len(m.conflicts) != 3 || m.visibleCount() != 0 || m.mode != modeConflicts {
		t.Fatalf("filtered conflict list: %v", m.conflicts)
	}
	m, _ = press(t, m, "esc")
	m, cmd = press(t, m, "R")
	m = finishConflictRefresh(t, m, cmd)
	for i, choice := range []string{"2", "1", "w"} {
		p := paths[i]
		if m.conflicts[m.conflictCursor].Path != p {
			t.Fatalf("expected %q in queue", p)
		}
		want := strings.Replace(local, "bottom", "incoming bottom", 1)
		switch choice {
		case "1":
			want = strings.Replace(want, "mine", "theirs", 1)
		case "w":
			want = "manually edited\n"
			f.write(p, want)
		}
		m, cmd = press(t, m, "enter")
		next, _ := m.Update(cmd())
		m = next.(model)
		if choice == "w" {
			m, am = f.act(m, nil, "r", "enter")
		} else {
			if m.mode != modeMergeSections || len(m.merge.sections) != 2 || !strings.Contains(m.View(), "theirs") || !strings.Contains(m.View(), "mine") {
				t.Fatalf("missing section preview: %s", m.View())
			}
			m, _ = press(t, m, choice, "enter")
			if m.merge.at != 1 || !strings.Contains(m.View(), "remote second") {
				t.Fatal("second section not shown")
			}
			secondChoice := "2"
			if choice == "2" {
				secondChoice = "1"
				want = strings.Replace(want, "local second", "remote second", 1)
			}
			if i == 0 {
				m, am = f.act(m, nil, "p", "enter", "enter")
				m, cmd = m.onAction(am)
				m = finishConflictRefresh(t, m, cmd)
				if m.conflicts[m.conflictCursor].Path != p {
					t.Fatal("postpone cleared conflict status")
				}
				m, cmd = press(t, m, "enter")
				next, _ := m.Update(cmd())
				m = next.(model)
				if len(m.merge.sections) != 1 || !strings.Contains(m.View(), "local second") {
					t.Fatal("postponed section missing on reopen")
				}
			}
			m, am = f.act(m, nil, secondChoice, "enter", "r")
		}
		m, cmd = m.onAction(am)
		m = finishConflictRefresh(t, m, cmd)
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Fatalf("%s produced %q, want %q (%v)", choice, got, want, err)
		}
	}
	if m.mode != modeNormal || len(m.conflicts) != 0 {
		t.Fatal("expected conflict list to close")
	}
}
