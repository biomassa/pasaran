package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/config"
)

func TestUIStateAcrossRestart(t *testing.T) {
	home, _ := fixtureHome(t)
	data := t.TempDir()
	start := func() (*App, *Model) {
		a := NewApp(AppOptions{Options: Options{Config: config.Defaults()}, DataDir: data, Home: home, SaveSyncDir: func(string) error { return nil }})
		a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
		drive(t, a, "enter", "test123", "enter")
		if a.main == nil {
			t.Fatal("no unlock")
		}
		return a, a.main
	}

	a, m := start()
	rep, err := m.nb.Engine.Sync(t.Context())
	a.Update(syncDoneMsg{rep, err})
	top := itemByTitle(t, m, "Top")
	child := itemByTitle(t, m, "Child")
	m.nb.Repo.Mu.Lock()
	n1, _ := m.nb.Repo.CreateNote(top.ID(), "one", "a\nbb\nccc\ndddd")
	n2, _ := m.nb.Repo.CreateNote(child.ID(), "two", "x\ny\nz")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()

	// Per note: the edit cursor stays with the note.
	m.openNote(n1.ID())
	m.enterEdit(&[2]int{4, 2})
	m.openNote(n2.ID())
	m.enterEdit(&[2]int{3, 1})
	m.leaveEdit()
	m.openNote(n1.ID())
	m.enterEdit(nil)
	if b := m.doc.buf; b.Row != 4 || b.Col != 2 {
		t.Fatalf("note one cursor %d:%d", b.Row, b.Col)
	}
	m.nt.SetExpanded(append(m.nt.Expanded(), child.ID()))
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	a.Cleanup()
	m.nb.Repo.Store().Close()

	// The restart: the same note in edit mode at the cursor, the focus, the notebooks.
	_, m = start()
	defer m.nb.Repo.Store().Close()
	if m.doc.noteID != n1.ID() || m.mode != modeEdit || m.focus != focusDoc {
		t.Fatalf("open %q mode %v focus %v", m.doc.noteID, m.mode, m.focus)
	}
	if b := m.doc.buf; b.Row != 4 || b.Col != 2 {
		t.Fatalf("cursor %d:%d", b.Row, b.Col)
	}
	exp := map[string]bool{}
	for _, k := range m.nt.Expanded() {
		exp[k] = true
	}
	if !exp[top.ID()] || !exp[child.ID()] {
		t.Fatalf("expanded %v", m.nt.Expanded())
	}
	m.leaveEdit()
	m.openNote(n2.ID())
	m.enterEdit(nil)
	if b := m.doc.buf; b.Row != 3 || b.Col != 1 {
		t.Fatalf("note two cursor %d:%d", b.Row, b.Col)
	}
}
