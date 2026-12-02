package main

import (
	"encoding/xml"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

const pastedCommitExample = `[CHG][project][NA] 业务适配媒体 ptzns 接口

平台机型: NT98533 SD6V5
测试策略: PTZ 的时候, 切换为 ptzns 模型, PT 与镜头对焦变焦的时候, 噪声相比无 ptzns 的版本有所优化
涉及版本：正式/工厂`

func terminalPaste(text string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(text), Paste: true}
}

func TestPastedCommitLog(t *testing.T) {
	f := newSVNFixture(t)
	f.write("camera", "changed\n")
	f.svn("add", "camera")
	t.Chdir(f.wc)
	m, _ := press(t, f.model(), "c")
	next, _ := m.Update(terminalPaste(strings.ReplaceAll(pastedCommitExample, "\n", "\r\n")))
	m = next.(model)
	if m.mode != modeCommit || m.running != opNone {
		t.Fatal("paste submitted the message")
	}
	m.width, m.height = 160, 40
	display := strings.Join(commitFooterFromView(t, m), "\n")
	if !strings.Contains(display, pastedCommitExample) {
		t.Fatalf("paragraphs lost in footer: %q", display)
	}
	m, cmd := press(t, m, "enter")
	if m.running != opCommit || cmd == nil {
		t.Fatal("Enter did not submit the message")
	}
	result := cmd().(actionMsg)
	if result.result.err != nil {
		t.Fatal(result.transcript())
	}
	var log struct {
		Message string `xml:"logentry>msg"`
	}
	if err := xml.Unmarshal([]byte(f.svn("log", "-r", "HEAD", "--xml", "camera")), &log); err != nil {
		t.Fatal(err)
	}
	if log.Message != pastedCommitExample {
		t.Fatalf("svn log message = %q, want %q", log.Message, pastedCommitExample)
	}
}

func TestPasteInsideCommitMessage(t *testing.T) {
	for _, source := range []string{"terminal", "clipboard"} {
		for _, separator := range []string{"\n", "\r", "\r\n"} {
			m, _ := press(t, loaded(abc...), "c", "甲乙")
			next, _ := m.Update(tea.KeyMsg{Type: tea.KeyLeft})
			m = next.(model)
			text := "头" + separator + separator + "尾"
			var msg tea.Msg = terminalPaste(text)
			if source == "clipboard" {
				msg = commitPasteMsg{session: m.commitSession, text: text}
			}
			next, _ = m.Update(msg)
			m = next.(model)
			if got := m.commitInput.Value(); got != "甲头\n\n尾乙" {
				t.Fatalf("%s %q: got %q", source, separator, got)
			}
			oldSession := m.commitSession
			m, _ = press(t, m, "esc", "c")
			next, _ = m.Update(commitPasteMsg{session: oldSession, text: "old clipboard"})
			if got := next.(model).commitInput.Value(); got != "" {
				t.Fatalf("canceled message leaked into next commit: %q", got)
			}
		}
	}
}

func TestCommitRuneLimitAcrossPastes(t *testing.T) {
	m, _ := press(t, loaded(abc...), "c", strings.Repeat("中", 196))
	next, _ := m.Update(terminalPaste("甲\r\n乙丙丁"))
	m = next.(model)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if got := next.(model).commitInput.Value(); got != strings.Repeat("中", 196)+"甲\n乙丙" {
		t.Fatalf("incorrect 200-rune limit: %q", got)
	}
}
