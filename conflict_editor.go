package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

type sectionEditMsg struct {
	seq          uint64
	at           int
	choice, text string
	err          error
}

// Let the user's editor operate on a temporary section. Even a successful
// edit is only a draft until the file's final review has been accepted.
func editMergeSection(seq uint64, at int, choice string, merge *fileMerge) tea.Cmd {
	h := merge.sections[at]
	incoming, local := merge.original[h.incoming:h.endIncoming], merge.original[h.mine:h.mineEnd]
	text := incoming
	switch choice {
	case "e2":
		text = local
	case "eb":
		eol := "\n"
		if strings.HasSuffix(merge.original[h.start:h.mine], "\r\n") {
			eol = "\r\n"
		}
		text = "<<<<<<<" + eol + incoming + "=======" + eol + local + ">>>>>>>" + eol
	}
	return func() tea.Msg {
		result := sectionEditMsg{seq: seq, at: at, choice: choice}
		f, err := os.CreateTemp("", "lazysvn-section-*"+filepath.Ext(merge.path))
		if err != nil {
			result.err = err
			return result
		}
		path := f.Name()
		_, err = f.WriteString(text)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(path)
			result.err = err
			return result
		}
		editor := os.Getenv("SVN_EDITOR")
		if editor == "" {
			editor = os.Getenv("VISUAL")
		}
		if editor == "" {
			editor = os.Getenv("EDITOR")
		}
		if editor == "" {
			editor = "vi"
			if runtime.GOOS == "windows" {
				editor = "notepad"
			}
		}
		var cmd *exec.Cmd
		if exe, err := exec.LookPath(editor); err == nil {
			cmd = exec.Command(exe, path)
		} else if runtime.GOOS == "windows" {
			cmd = exec.Command("cmd", "/d", "/c", editor+` "%LAZYSVN_SECTION%"`)
			cmd.Env = append(os.Environ(), "LAZYSVN_SECTION="+path)
		} else {
			cmd = exec.Command("sh", "-c", editor+` "$1"`, "lazysvn-editor", path)
		}
		return tea.ExecProcess(cmd, func(err error) tea.Msg {
			defer os.Remove(path)
			if err == nil {
				result.text, _, err = readMergeFile(path)
			}
			if err == nil && choice == "eb" {
				for line := range strings.SplitSeq(result.text, "\n") {
					switch strings.TrimSuffix(line, "\r") {
					case "<<<<<<<", "=======", ">>>>>>>":
						err = fmt.Errorf("Edit still contains conflict markers; choose again")
					}
				}
			}
			result.err = err
			return result
		})()
	}
}
