package main

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func sendSplitMouse(t *testing.T, m model, action tea.MouseAction, button tea.MouseButton, x, y int) model {
	t.Helper()
	next, cmd := m.Update(tea.MouseMsg{Action: action, Button: button, X: x, Y: y})
	if cmd != nil {
		t.Fatal("dragging the divider started a command")
	}
	return next.(model)
}

func TestDragPaneDivider(t *testing.T) {
	for _, tc := range []struct {
		name    string
		width   int
		stacked bool
	}{
		{name: "side by side", width: 120},
		{name: "stacked", width: 80, stacked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for edge := 0; edge < 2; edge++ {
				m := diffPreviewModel(t)
				m.width = tc.width
				before := m.layout()
				x, y := before.preview.rect.x-1+edge, before.changes.rect.y+2
				dx, dy := 6, 0
				if tc.stacked {
					x, y = before.changes.rect.x+2, before.preview.rect.y-1+edge
					dx, dy = 0, 6
				}
				m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, x, y)
				m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, x, y)
				if got := m.layout().preview.rect; got != before.preview.rect {
					t.Fatalf("edge %d jumped from %+v to %+v on grab", edge, before.preview.rect, got)
				}
				m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, x+dx, y+dy)
				after := m.layout()
				want := before.preview.rect
				want.x, want.y = want.x+dx, want.y+dy
				want.w, want.h = want.w-dx, want.h-dy
				if after.preview.rect != want {
					t.Fatalf("edge %d: preview rect = %+v, want %+v", edge, after.preview.rect, want)
				}
				// Bubble Tea reports either a left or unspecified button on release.
				button := tea.MouseButtonLeft
				if edge == 1 {
					button = tea.MouseButtonNone
				}
				m = sendSplitMouse(t, m, tea.MouseActionRelease, button, x+dx, y+dy)
				m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, x-dx, y-dy)
				if got := m.layout().preview.rect; got != want {
					t.Fatalf("edge %d: preview resized after release to %+v", edge, got)
				}

				// A cell that used to belong to the preview now scrolls the list.
				m = wheel(t, m, tea.MouseButtonWheelDown, before.preview.rect.x+2, before.preview.rect.y+2)
				if m.cursor != wheelStep || m.preview.scroll != 0 {
					t.Fatalf("wheel at old preview position: cursor = %d, preview scroll = %d", m.cursor, m.preview.scroll)
				}
				m = wheel(t, m, tea.MouseButtonWheelDown, after.preview.rect.x+2, after.preview.rect.y+2)
				if m.cursor != wheelStep || m.preview.scroll != wheelStep {
					t.Fatalf("wheel in resized preview: cursor = %d, preview scroll = %d", m.cursor, m.preview.scroll)
				}
			}
		})
	}
}

func TestPaneDividerLimits(t *testing.T) {
	for _, width := range []int{120, 80} {
		m := loaded()
		m.width = width
		m.preview = preview{kind: previewDiff, title: "Diff", diff: newDiffDoc(nil)}
		before := m.layout()
		m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, 2, 2)
		m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, 90, 25)
		if got := m.layout().preview.rect; got != before.preview.rect {
			t.Fatalf("width %d: drag started inside pane moved the divider", width)
		}
		m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, before.split.hit.x, before.split.hit.y)
		for _, position := range []int{-100, 200} {
			m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, position, position)
			l := m.layout()
			want := l.split.minSize
			if position > 0 {
				want = l.split.span - l.split.minSize
			}
			if l.split.firstSize != want {
				t.Fatalf("width %d: first pane has size %d, want %d", width, l.split.firstSize, want)
			}
			for _, pane := range []struct {
				box  paneBox
				view string
			}{
				{l.changes, m.renderChangesPane(l.changes)},
				{l.preview, m.renderPreviewPane(l.preview)},
			} {
				if lipgloss.Width(pane.view) != pane.box.rect.w || lipgloss.Height(pane.view) != pane.box.rect.h {
					t.Fatalf("width %d: rendered pane dimensions differ from mouse bounds %+v", width, pane.box.rect)
				}
			}
		}
	}

	m := loaded()
	m.width, m.height = 80, 14 // only enough height for the minimum pane sizes
	l := m.layout()
	m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, 2, l.preview.rect.y)
	if m.splitDrag.span != 0 {
		t.Fatal("divider was draggable with no spare rows")
	}
}

func TestPaneDividerRemembersEachLayout(t *testing.T) {
	m := loaded()
	start := m.layout()
	m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, start.preview.rect.x, 2)
	m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, start.preview.rect.x+10, 2)
	wide := m.layout()
	resize := func(m model, width int) model {
		next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: 40})
		return next.(model)
	}
	m = resize(m, 236) // doubles the width available to the panes
	if got := m.layout().changes.rect.w; got != 2*wide.changes.rect.w {
		t.Fatalf("wider terminal: first pane width = %d, want %d", got, 2*wide.changes.rect.w)
	}
	m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, 160, 2)
	if m.layout().changes.rect.w != 2*wide.changes.rect.w {
		t.Fatal("drag continued after resizing the terminal")
	}
	m = resize(m, 80)
	stacked := m.layout()
	m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, 2, stacked.preview.rect.y)
	m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, 2, stacked.preview.rect.y-5)
	wantStacked := m.layout().changes.rect.h
	m = resize(m, 120)
	if got := m.layout().changes.rect.w; got != wide.changes.rect.w {
		t.Fatalf("restored first pane width = %d, want %d", got, wide.changes.rect.w)
	}
	m = resize(m, 80)
	if got := m.layout().changes.rect.h; got != wantStacked {
		t.Fatalf("restored first pane height = %d, want %d", got, wantStacked)
	}
}

func TestPaneDividerResizesFilterInputs(t *testing.T) {
	m := loaded()
	next, _ := m.Update(key("/"))
	m = next.(model)
	before := m.filterInputs[filterPathField].Width
	x := m.layout().preview.rect.x
	m = sendSplitMouse(t, m, tea.MouseActionPress, tea.MouseButtonLeft, x, 2)
	m = sendSplitMouse(t, m, tea.MouseActionMotion, tea.MouseButtonLeft, x+20, 2)
	if got := m.filterInputs[filterPathField].Width; got <= before {
		t.Fatalf("filter input width = %d, want greater than %d", got, before)
	}
}
