package tui

// This file has the mouse of notes mode: the right-click menus of the tree and of the
// note pane, and the drag of a note or a notebook to another notebook or to Trash.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/biomassa/pasaran/internal/markdown"
	"github.com/biomassa/pasaran/internal/notetree"
	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/ui"
)

// menuItem is an entry of a right-click menu. key is the key that runs it, "" for none.
type menuItem struct {
	label string
	key   string
}

// menuKind tells what a menu works on.
type menuKind int

const (
	menuTree     menuKind = iota // an item of the tree: the keys go to the tree
	menuTrashRow                 // the Trash entry
	menuPane                     // the open note
)

// ctxMenu is an open right-click menu.
type ctxMenu struct {
	x, y  int
	cur   int
	kind  menuKind
	items []menuItem
	url   string // menuPane: the link under the pointer, for Open
}

// The menus.
var (
	treeItemMenu = []menuItem{
		{"New note", "a"}, {"New notebook", "A"}, {"Rename", "e"}, {"Move…", "m"}, {"Move to Trash", "delete"},
	}
	trashRowMenu  = []menuItem{{"Empty trash", ""}}
	trashItemMenu = []menuItem{{"Restore", "r"}, {"Delete forever", "delete"}}
	paneMenu      = []menuItem{
		{"Edit", "e"}, {"Insert file", "ctrl+p"}, {"Move…", "m"}, {"Move to Trash", "delete"},
	}
	openItem = menuItem{"Open", "enter"}
)

// menuWidth is the width of a menu with its border.
const menuWidth = 26

// treeRightClick opens the menu of the tree row under the pointer. The cursor moves to
// the row first.
func (m *Model) treeRightClick(x, y int) {
	tr := m.treeRect()
	r := y - tr.y - 1 - m.paneGap()
	if r < 0 || y >= tr.y+tr.h-1 {
		return
	}
	in, ok := m.nt.InfoAt(r)
	if !ok {
		return
	}
	m.nt.Click(r, false)
	m.focus = focusTree
	switch {
	case in.Trash:
		m.menu = &ctxMenu{x: x, y: y, kind: menuTrashRow, items: trashRowMenu}
	case in.Fixed: // Conflicts has no menu
	case in.InTrash:
		m.menu = &ctxMenu{x: x, y: y, kind: menuTree, items: trashItemMenu}
	default:
		m.menu = &ctxMenu{x: x, y: y, kind: menuTree, items: treeItemMenu}
	}
}

// paneRightClick opens the menu of the open note. On a link or an image, Open comes
// first.
func (m *Model) paneRightClick(x, y int) {
	if m.doc.noteID == "" {
		return
	}
	m.focus = focusDoc
	items := paneMenu
	var url string
	if line, _, src, ok := m.posAt(x, y); ok && src >= 0 {
		for _, it := range m.getItems() {
			if it.Line == line && src >= it.Start && src < it.End && (it.Kind == markdown.Link || it.Kind == markdown.Image) {
				url = it.URL
				items = append([]menuItem{openItem}, paneMenu...)
				break
			}
		}
	}
	m.menu = &ctxMenu{x: x, y: y, kind: menuPane, items: items, url: url}
}

// menuRect is the area of the menu, moved inside the screen if needed.
func (m *Model) menuRect() rect {
	w, h := menuWidth, len(m.menu.items)+2
	return rect{max(0, min(m.menu.x, m.width-w)), max(0, min(m.menu.y, m.height-1-h)), w, h}
}

// menuKey handles a key while the menu is open. The key of an item runs that item.
func (m *Model) menuKey(msg tea.KeyPressMsg) {
	mn := m.menu
	switch k := msg.String(); k {
	case "esc", "q":
		m.menu = nil
	case "j", "down":
		mn.cur = min(len(mn.items)-1, mn.cur+1)
	case "k", "up":
		mn.cur = max(0, mn.cur-1)
	case "enter":
		m.runMenu(mn.cur)
	default:
		for i, it := range mn.items {
			if it.key != "" && it.key == k {
				m.runMenu(i)
				return
			}
		}
	}
}

// menuClick runs the item under the pointer, or closes the menu on a click outside it.
func (m *Model) menuClick(x, y int) {
	r := m.menuRect()
	if !r.has(x, y) {
		m.menu = nil
		return
	}
	if i := y - r.y - 1; i >= 0 && i < len(m.menu.items) {
		m.runMenu(i)
	}
}

// runMenu closes the menu and runs item i.
func (m *Model) runMenu(i int) {
	mn := m.menu
	m.menu = nil
	it := mn.items[i]
	switch mn.kind {
	case menuTrashRow:
		m.nt.AskEmptyTrash()
	case menuTree:
		m.focus = focusTree
		m.noteTreeKey(menuKeyMsg(it.key))
	case menuPane:
		m.paneMenuRun(it.key, mn.url)
	}
}

// paneMenuRun runs an entry of the note pane menu.
func (m *Model) paneMenuRun(key, url string) {
	id := m.doc.noteID
	if id == "" {
		return
	}
	inTrash := false
	if in, ok := m.nt.Info(id); ok {
		inTrash = in.InTrash
	}
	switch key {
	case "enter":
		m.followLink(url)
	case "e":
		if m.mode != modeEdit {
			m.enterEdit(nil)
		}
	case "ctrl+p":
		if m.mode != modeEdit {
			m.enterEdit(nil)
		}
		if m.mode == modeEdit {
			m.openImagePicker()
		}
	case "m", "delete":
		if inTrash {
			m.status("cannot do that in Trash", true)
			return
		}
		if key == "m" {
			m.noteAction(notetree.Action{Kind: notetree.Move, ID: id})
		} else {
			m.noteAction(notetree.Action{Kind: notetree.Trash, ID: id})
		}
	}
}

// menuKeyMsg makes the key press of a menu key, for the tree.
func menuKeyMsg(k string) tea.KeyPressMsg {
	if k == "delete" {
		return tea.KeyPressMsg{Code: tea.KeyDelete}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

// menuBox draws the menu.
func (m *Model) menuBox() string {
	r := m.menuRect()
	inner := r.w - 2
	var lines []string
	for i, it := range m.menu.items {
		base := lipgloss.NewStyle()
		if i == m.menu.cur {
			base = base.Background(theme.C(theme.SelBg))
		}
		label := base.Foreground(theme.C(theme.Text)).Render(" " + it.label)
		keyText := it.key
		if keyText == "delete" {
			keyText = "del"
		}
		key := ""
		if keyText != "" {
			key = base.Foreground(theme.C(theme.Fg(theme.Accent))).Bold(true).Render(keyText + " ")
		}
		gap := inner - lipgloss.Width(label) - lipgloss.Width(key)
		lines = append(lines, label+base.Render(strings.Repeat(" ", max(0, gap)))+key)
	}
	return ui.Box("", ui.PadLines(lines, inner, r.h-2), r.w, theme.Fg(theme.Accent))
}

// ---- drag ----

// treeDrag is a note or a notebook that the user drags in the tree.
type treeDrag struct {
	id, title string
	x, y      int
	active    bool // the pointer moved after the press
}

// dragHint is the status line text of a drag.
func dragHint(title string) string { return "moving " + title + " · release on a notebook" }

const dragCancelled = "move cancelled · drop on a notebook"

// treePress starts a possible drag of the row under the pointer: a note or a notebook
// that is not in Trash.
func (m *Model) treePress(x, y, r int) {
	if in, ok := m.nt.InfoAt(r); ok && (in.Note || in.Notebook) && !in.InTrash {
		m.tdrag = &treeDrag{id: in.ID, title: in.Title, x: x, y: y}
	}
}

// treeDragMotion follows the pointer of a drag.
func (m *Model) treeDragMotion(x, y int) {
	d := m.tdrag
	if !d.active && (x != d.x || y != d.y) {
		d.active = true
	}
	d.x, d.y = x, y
	if !d.active {
		return
	}
	m.nt.DropTarget = ""
	if in, ok := m.dropRow(x, y); ok {
		m.nt.DropTarget = in.ID
	}
	m.status(dragHint(d.title), false) // again at each motion: the hint stays while the drag lasts
}

// dropRow describes the tree row under the pointer.
func (m *Model) dropRow(x, y int) (notetree.RowInfo, bool) {
	tr := m.treeRect()
	if !tr.has(x, y) {
		return notetree.RowInfo{}, false
	}
	return m.nt.InfoAt(y - tr.y - 1 - m.paneGap())
}

// treeDrop ends a drag: it moves the item, or cancels.
func (m *Model) treeDrop(x, y int) {
	d := m.tdrag
	m.tdrag, m.nt.DropTarget = nil, ""
	if d == nil || !d.active {
		return
	}
	if m.msg == dragHint(d.title) {
		m.msg = ""
	}
	src, ok := m.nt.Info(d.id)
	if !ok {
		return
	}
	in, onRow := m.dropRow(x, y)
	tr := m.treeRect()
	switch {
	case onRow && (in.Trash || in.InTrash):
		m.noteAction(notetree.Action{Kind: notetree.Trash, ID: d.id})
		return
	case onRow && in.Fixed:
	case onRow && in.Notebook && in.ID != d.id && in.ID != src.ParentID:
		if m.validTarget(d.id, in.ID) {
			m.moveNoteItem(d.id, in.ID, in.Title)
			return
		}
	case onRow && in.Note && in.ParentID != src.ParentID && in.ParentID != "":
		if m.validTarget(d.id, in.ParentID) {
			m.moveNoteItem(d.id, in.ParentID, m.itemTitle(in.ParentID))
			return
		}
	case !onRow && tr.has(x, y) && y < tr.y+tr.h-1 && src.ParentID != "" && !m.nt.GapAt(y-tr.y-1-m.paneGap()):
		// The empty area below the rows: the top level.
		if src.Note {
			m.status("a note must be in a notebook", true)
			return
		}
		m.moveNoteItem(d.id, "", pickerTopLevel)
		return
	}
	m.status(dragCancelled, false)
}

// validTarget reports whether item id can move into the notebook parent: not into
// itself or a notebook inside it.
func (m *Model) validTarget(id, parent string) bool {
	for p := parent; p != ""; {
		if p == id {
			return false
		}
		in, ok := m.nt.Info(p)
		if !ok {
			return true
		}
		p = in.ParentID
	}
	return true
}

// dragLayer draws the label of a drag next to the pointer.
func (m *Model) dragLayer() *lipgloss.Layer {
	d := m.tdrag
	if d == nil || !d.active {
		return nil
	}
	label := lipgloss.NewStyle().Background(theme.C(theme.SelBg)).Foreground(theme.C(theme.Fg(theme.Accent))).
		Render(" ⇢ " + ui.Trunc(d.title, 30) + " ")
	return lipgloss.NewLayer(label).X(min(d.x+2, max(0, m.width-lipgloss.Width(label)))).Y(d.y).Z(6)
}
