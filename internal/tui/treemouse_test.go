package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// treeRowY returns the screen row of the tree row with id, after it is made visible.
func treeRowY(t *testing.T, a *App, m *Model, id string) int {
	t.Helper()
	m.nt.Select(id)
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	screenLines(m) // the tree view sets its scroll
	tr := m.treeRect()
	for r := 0; r < tr.h; r++ {
		if in, ok := m.nt.InfoAt(r); ok && in.ID == id {
			return tr.y + 1 + m.paneGap() + r
		}
	}
	t.Fatalf("row %s not visible", id)
	return 0
}

func mpress(a *App, x, y int, b tea.MouseButton) {
	a.Update(tea.MouseClickMsg{X: x, Y: y, Button: b})
}

func TestTreeMenu(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	n, _ := m.nb.Repo.CreateNote(top.ID(), "menu note", "x")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()

	y := treeRowY(t, a, m, n.ID())
	mpress(a, 4, y, tea.MouseRight)
	if m.menu == nil || m.menu.items[4].label != "Move to Trash" || m.nt.Current() != n.ID() {
		t.Fatal("no item menu")
	}
	box := m.menuBox()
	for _, s := range []string{"New note", "New notebook", "Rename", "Move…", "Move to Trash", "del"} {
		if !strings.Contains(box, s) {
			t.Fatalf("menu lacks %q", s)
		}
	}
	r := m.menuRect()
	mpress(a, r.x+3, r.y+1+4, tea.MouseLeft) // Move to Trash
	if m.menu != nil || m.nb.Repo.Get(n.ID()).GetInt("deleted_time") == 0 {
		t.Fatal("not trashed")
	}

	// In Trash: Restore and Delete forever; the key of an entry runs it.
	y = treeRowY(t, a, m, n.ID())
	mpress(a, 4, y, tea.MouseRight)
	if m.menu == nil || m.menu.items[0].label != "Restore" {
		t.Fatal("no trash item menu")
	}
	a.Update(keyOf("r"))
	if m.nb.Repo.Get(n.ID()).GetInt("deleted_time") != 0 {
		t.Fatal("not restored")
	}

	// The Trash row: Empty trash asks, then empties.
	m.nb.Repo.Mu.Lock()
	m.nb.Repo.Trash(n.ID())
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	y = treeRowY(t, a, m, "trash")
	mpress(a, 4, y, tea.MouseRight)
	if m.menu == nil || len(m.menu.items) != 1 || m.menu.items[0].label != "Empty trash" {
		t.Fatal("no trash menu")
	}
	a.Update(keyOf("enter"))
	if p, ok := m.nt.Prompt(); !ok || !strings.Contains(p, "forever? y/n") {
		t.Fatalf("prompt %q", p)
	}
	a.Update(keyOf("y"))
	if m.nb.Repo.Get(n.ID()) != nil {
		t.Fatal("not emptied")
	}

	// esc closes a menu.
	mpress(a, 4, treeRowY(t, a, m, top.ID()), tea.MouseRight)
	a.Update(keyOf("esc"))
	if m.menu != nil {
		t.Fatal("esc")
	}
}

func tdragTo(a *App, x0, y0, x1, y1 int) {
	a.main.lastClick = clickInfo{} // two quick presses on one row are a double-click
	mpress(a, x0, y0, tea.MouseLeft)
	a.Update(tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	a.Update(tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
}

func TestTreeDrag(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	child := itemByTitle(t, m, "Child")
	m.nb.Repo.Mu.Lock()
	other, _ := m.nb.Repo.CreateFolder("", "Other")
	n, _ := m.nb.Repo.CreateNote(top.ID(), "dragged", "x")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()

	// A note onto a notebook. The target row is marked during the drag.
	y0 := treeRowY(t, a, m, n.ID())
	y1 := treeRowY(t, a, m, other.ID())
	y0 = treeRowY(t, a, m, n.ID())
	mpress(a, 4, y0, tea.MouseLeft)
	a.Update(tea.MouseMotionMsg{X: 4, Y: y1, Button: tea.MouseLeft})
	if m.nt.DropTarget != other.ID() || m.msg != "moving dragged · release on a notebook" {
		t.Fatalf("target %q, status %q", m.nt.DropTarget, m.msg)
	}
	a.Update(tea.MouseReleaseMsg{X: 4, Y: y1, Button: tea.MouseLeft})
	if m.nb.Repo.Get(n.ID()).ParentID() != other.ID() || m.msg != "moved dragged to Other" {
		t.Fatalf("parent %q, status %q", m.nb.Repo.Get(n.ID()).ParentID(), m.msg)
	}

	// A note onto a note: into that note's notebook.
	hello := itemByTitle(t, m, "Hello note")
	tdragTo(a, 4, treeRowY(t, a, m, n.ID()), 4, treeRowY(t, a, m, hello.ID()))
	if m.nb.Repo.Get(n.ID()).ParentID() != hello.ParentID() {
		t.Fatal("onto a note")
	}

	// Onto its own notebook: cancelled.
	tdragTo(a, 4, treeRowY(t, a, m, n.ID()), 4, treeRowY(t, a, m, hello.ParentID()))
	if m.msg != "move cancelled · drop on a notebook" {
		t.Fatalf("status %q", m.msg)
	}

	// A notebook into its own child: cancelled.
	m.nt.Expand(top.ID())
	tdragTo(a, 4, treeRowY(t, a, m, top.ID()), 4, treeRowY(t, a, m, child.ID()))
	if m.nb.Repo.Get(top.ID()).ParentID() != "" || m.msg != "move cancelled · drop on a notebook" {
		t.Fatalf("status %q", m.msg)
	}

	// A notebook to the empty area: the top level. A note there: refused.
	tdragTo(a, 4, treeRowY(t, a, m, child.ID()), 4, m.treeRect().y+m.treeRect().h-3)
	if m.nb.Repo.Get(child.ID()).ParentID() != "" || m.msg != "moved Child to top level" {
		t.Fatalf("status %q", m.msg)
	}
	tdragTo(a, 4, treeRowY(t, a, m, n.ID()), 4, m.treeRect().y+m.treeRect().h-3)
	if m.msg != "a note must be in a notebook" {
		t.Fatalf("status %q", m.msg)
	}

	// Onto an empty row between top-level entries: cancelled.
	gy := -1
	tr := m.treeRect()
	for r := 0; r < tr.h && gy < 0; r++ {
		if m.nt.GapAt(r) {
			gy = tr.y + 1 + m.paneGap() + r
		}
	}
	if gy < 0 {
		t.Fatal("no empty row")
	}
	tdragTo(a, 4, treeRowY(t, a, m, child.ID()), 4, gy)
	if m.nb.Repo.Get(child.ID()).ParentID() != "" || m.msg != "move cancelled · drop on a notebook" {
		t.Fatalf("gap drop: status %q", m.msg)
	}

	// Onto Trash.
	tdragTo(a, 4, treeRowY(t, a, m, n.ID()), 4, treeRowY(t, a, m, "trash"))
	if m.nb.Repo.Get(n.ID()).GetInt("deleted_time") == 0 || !strings.HasPrefix(m.msg, "moved dragged to Trash") {
		t.Fatalf("status %q", m.msg)
	}
	if m.tdrag != nil || m.nt.DropTarget != "" {
		t.Fatal("drag state left")
	}
}

func TestPaneMenu(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	b, _ := m.nb.Repo.CreateNote(top.ID(), "target", "b")
	n, _ := m.nb.Repo.CreateNote(top.ID(), "pane", "[go](:/"+b.ID()+")")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.openNote(n.ID())
	a.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	screenLines(m)

	// On the link: Open first.
	lx, ly := -1, -1
	for y := 0; y < 20 && lx < 0; y++ {
		for x := m.docRect().x; x < 80; x++ {
			if line, _, src, ok := m.posAt(x, y); ok && src >= 0 && line == 2 {
				lx, ly = x, y
				break
			}
		}
	}
	if lx < 0 {
		t.Fatal("no link cell")
	}
	mpress(a, lx, ly, tea.MouseRight)
	if m.menu == nil || m.menu.items[0].label != "Open" || len(m.menu.items) != 5 {
		t.Fatal("no Open")
	}
	a.Update(keyOf("enter"))
	if m.doc.noteID != b.ID() {
		t.Fatal("Open did not follow the link")
	}
	a.Update(keyOf("backspace"))

	// Elsewhere: no Open. Insert file goes to edit mode and opens the picker.
	mpress(a, m.docRect().x+40, m.docRect().y+8, tea.MouseRight)
	if m.menu == nil || m.menu.items[0].label != "Edit" {
		t.Fatal("pane menu")
	}
	a.Update(keyOf("ctrl+p"))
	if m.mode != modeEdit || m.img == nil {
		t.Fatal("Insert file")
	}
}

func TestArrowsBetweenPanes(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	n, _ := m.nb.Repo.CreateNote(top.ID(), "arrow note", "x")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()

	// → on a notebook opens it and keeps the focus in the tree.
	m.nt.Select(top.ID())
	m.focus = focusTree
	a.Update(keyOf("right"))
	if m.focus != focusTree {
		t.Fatal("→ on a notebook moved the focus")
	}
	// → on a note opens it and focuses it.
	m.nt.Select(n.ID())
	a.Update(keyOf("right"))
	if m.doc.noteID != n.ID() || m.focus != focusDoc {
		t.Fatalf("→ on a note: open %q focus %v", m.doc.noteID, m.focus)
	}
	// ← in view mode goes back to the tree, on the open note.
	m.nt.Select(top.ID())
	a.Update(keyOf("left"))
	if m.focus != focusTree || m.nt.Current() != n.ID() {
		t.Fatalf("←: focus %v cursor %q", m.focus, m.nt.Current())
	}
	// In edit mode, ← moves the text cursor.
	a.Update(keyOf("tab"))
	a.Update(keyOf("e"))
	a.Update(keyOf("left"))
	if m.focus != focusDoc {
		t.Fatal("← in edit mode left the note")
	}
}

func TestTreeMovePreviews(t *testing.T) {
	a, m := notesApp(t, Options{})
	top := itemByTitle(t, m, "Top")
	m.nb.Repo.Mu.Lock()
	n1, _ := m.nb.Repo.CreateNote(top.ID(), "aaa first", "one")
	n2, _ := m.nb.Repo.CreateNote(top.ID(), "aab second", "two")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.nt.Expand(top.ID())
	m.nt.Select(n1.ID())
	m.focus = focusTree
	// ↓ onto a note opens it; the focus stays in the tree.
	a.Update(keyOf("down"))
	if m.doc.noteID != n2.ID() || m.focus != focusTree || m.mode != modeView {
		t.Fatalf("down: open %q focus %v mode %v", m.doc.noteID, m.focus, m.mode)
	}
	a.Update(keyOf("up"))
	if m.doc.noteID != n1.ID() {
		t.Fatalf("up: open %q", m.doc.noteID)
	}
	// On a notebook, the note stays.
	m.nt.Select(top.ID())
	a.Update(keyOf("down"))
	m.nt.Select(top.ID())
	a.Update(keyOf("home"))
	if m.doc.noteID == "" {
		t.Fatal("a notebook closed the note")
	}
	// A click on a note opens it; the focus stays in the tree.
	y := treeRowY(t, a, m, n2.ID()) // it selects the row
	m.nt.Select(n1.ID())
	mpress(a, 6, y, tea.MouseLeft)
	a.Update(tea.MouseReleaseMsg{X: 6, Y: y, Button: tea.MouseLeft})
	if m.doc.noteID != n2.ID() || m.focus != focusTree {
		t.Fatalf("click: open %q want %q focus %v", m.doc.noteID, n2.ID(), m.focus)
	}
	// In edit mode, moves do not open notes.
	m.openNote(n1.ID())
	m.enterEdit(nil)
	m.focus = focusTree
	m.nt.Select(n1.ID())
	a.Update(keyOf("down"))
	if m.doc.noteID != n1.ID() || m.mode != modeEdit {
		t.Fatalf("edit mode: open %q mode %v", m.doc.noteID, m.mode)
	}
}
