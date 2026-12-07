package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/ui"
)

// helpState is the open help overlay.
type helpState struct {
	off int // first visible line
}

// helpKey is one line of the help: a key and what it does. An empty key makes a heading.
type helpKey struct{ key, text string }

func (m *Model) openHelp() { m.help = &helpState{} }

// helpKey handles a key while the help is open.
func (m *Model) helpKey(k string) {
	switch k {
	case "esc", "q", "?", "f1":
		m.help = nil
	case "j", "down":
		m.help.off++
	case "k", "up":
		m.help.off--
	case "pgdown", "space":
		m.help.off += max(1, m.helpRect().h-3)
	case "pgup", "b":
		m.help.off -= max(1, m.helpRect().h-3)
	case "g", "home":
		m.help.off = 0
	case "G", "end":
		m.help.off = 1 << 20
	}
}

var (
	viewHelp = []helpKey{
		{"", "View mode"},
		{"j / ↓, k / ↑", "scroll one row"},
		{"ctrl+d, ctrl+u", "half page down, up"},
		{"space / pgdown, b / pgup", "page down, up"},
		{"g / home, G / end", "top, bottom"},
		{"/", "search"},
		{"n, N", "next, previous match"},
		{"], [", "select the next or the previous checkbox, link or image"},
		{"space", "toggle the selected checkbox"},
		{"enter", "open the selected link, note, image or attachment"},
		{"enter", "edit at the current match (search highlights on)"},
		{"backspace, ctrl+o", "back to the previous note"},
		{"esc", "clear the search highlight"},
		{"e, i", "edit"},
		{"tab, shift+tab", "focus the notebook tree"},
		{"←", "focus the notebook tree"},
		{"?, F1", "this help"},
		{"q, ctrl+q", "quit"},
	}
	convHelp = []helpKey{
		{"", "Edit mode"},
		{"arrows, home, end", "move"},
		{"pgup, pgdown", "one screen up, down"},
		{"alt+←/→, ctrl+←/→", "move by word"},
		{"alt+backspace", "delete a word"},
		{"enter", "new line, continue a list"},
		{"tab", "insert spaces"},
		{"ctrl+b, ctrl+i", "bold, italic"},
		{"ctrl+l, ctrl+t", "link, checkbox"},
		{"ctrl+k", "delete the line (or the selected lines)"},
		{"ctrl+p", "insert an image or a PDF"},
		{"ctrl+z, ctrl+y", "undo, redo"},
		{"shift+moves, ctrl+a", "select"},
		{"ctrl+c, ctrl+x", "copy, cut"},
		{"ctrl+v", "paste; an image in the clipboard becomes an attachment"},
		{"ctrl+f", "find and replace"},
		{"ctrl+g", "switch to vim"},
		{"esc, ctrl+s", "save, view mode"},
	}
	vimHelp = []helpKey{
		{"", "Vim edit mode"},
		{"h j k l, w b e, 0 ^ $, gg G", "motions, with counts"},
		{"f F t T ; ,  %  { }", "find a character, match, paragraph"},
		{"d c y > < gu gU g~", "operators, with motions and text objects"},
		{"x s r J ~ p P u ctrl+r .", "edits, undo, redo, repeat"},
		{"i a I A o O R", "insert and replace"},
		{"v, V", "visual mode, visual line mode"},
		{"\"a  \"+  \"_", "registers, clipboard, black hole"},
		{"ma  `a  'a", "marks"},
		{"qa  @a  @@", "macros"},
		{"/  n  N  *  #", "search"},
		{":w  :wq  :x  :q  :q!", "save and quit"},
		{":noh  :N  :s", "no highlight, go to line, substitute"},
		{"ctrl+p, :img", "insert an image or a PDF"},
		{"ctrl+s", "save, view mode"},
		{"ctrl+g", "switch to conventional"},
		{"esc", "normal mode, then view mode"},
	}
	treeHelp = []helpKey{
		{"", "Notebooks"},
		{"↑, ↓", "move; on a note: show it"},
		{"pgup, pgdown", "one screen up, down"},
		{"home, end", "first, last entry"},
		{"enter, space, double-click", "open a note and focus it, open or close a notebook"},
		{"→", "open a notebook, then go to its first entry; on a note: open it and focus it"},
		{"←", "close a notebook, or go to the parent"},
		{"a", "new note"},
		{"A", "new notebook"},
		{"e", "rename"},
		{"m", "move to another notebook"},
		{"delete, backspace", "move to Trash (in Trash: delete forever)"},
		{"u", "undo the move to Trash"},
		{"r", "restore (in Trash)"},
		{"/", "filter by title"},
		{"esc", "clear the filter"},
		{"s", "sort by title, updated, created"},
		{"S", "reverse the sort direction"},
		{"tab, shift+tab", "focus the note"},
		{"q", "quit"},
		{"?", "this help"},
	}
	mouseHelp = []helpKey{
		{"", "Mouse"},
		{"click", "select; in a note, open a link or toggle a checkbox"},
		{"double-click", "open a note, open or close a notebook"},
		{"right-click", "menu of the note, notebook, Trash, or open note"},
		{"drag in the tree", "move a note or notebook to a notebook or to Trash"},
		{"drag the border", "resize the tree"},
		{"wheel", "scroll"},
	}
	globalHelp = []helpKey{
		{"", "Everywhere"},
		{"ctrl+`", "show or hide the tree"},
		{"ctrl+e", "switch the focus between the tree and the note"},
		{"alt+h, alt+l", "focus the tree, the note"},
		{"ctrl+g", "switch the edit flavor"},
		{"T", "theme picker"},
		{"F5", "sync now"},
		{"F1", "this help"},
		{"ctrl+q", "quit"},
	}
)

// pickerHelp lists the keys of the ctrl+p popup.
var pickerHelp = []helpKey{
	{"", "Insert file"},
	{"↑, ↓", "move"},
	{"→, enter", "open a folder"},
	{"←", "go to the parent folder"},
	{"text, backspace", "filter the names"},
	{"enter", "insert the file"},
	{"esc", "close"},
}

// helpSections returns all key sections. The section of the current focus and mode comes
// first, and the keys that work everywhere come last.
func (m *Model) helpSections() [][]helpKey {
	var first []helpKey
	switch {
	case m.focus == focusTree:
		first = treeHelp
	case m.mode == modeView:
		first = viewHelp
	case m.vimFlavor:
		first = vimHelp
	default:
		first = convHelp
	}
	out := [][]helpKey{first}
	for _, sec := range [][]helpKey{viewHelp, convHelp, vimHelp, treeHelp, pickerHelp, mouseHelp} {
		if &sec[0] != &first[0] {
			out = append(out, sec)
		}
	}
	return append(out, globalHelp)
}

// helpMaxW is the largest width of the overlay.
const helpMaxW = 90

// helpCols returns the width of the key column and of the text column for a screen width.
// The key column fits the longest key. The text column fits the longest text if the screen
// is wide enough.
func (m *Model) helpCols() (keyW, textW int) {
	textW = 1
	for _, sec := range m.helpSections() {
		for _, k := range sec {
			if k.key != "" {
				keyW = max(keyW, lipgloss.Width(k.key)+2)
				textW = max(textW, lipgloss.Width(k.text))
			}
		}
	}
	inner := min(helpMaxW, max(20, m.width-4)) - 2
	keyW = min(keyW, inner/2)
	return keyW, max(1, min(textW, inner-keyW-1))
}

// helpLines returns all lines of the overlay. A text that is wider than its column wraps
// to more lines, under the text column.
func (m *Model) helpLines() []string {
	keyW, textW := m.helpCols()
	var lines []string
	for _, sec := range m.helpSections() {
		for _, k := range sec {
			if k.key == "" {
				lines = append(lines, " "+theme.St(theme.Muted).Bold(true).Render(k.text))
				continue
			}
			key := theme.St(theme.Fg(theme.Accent)).Render(ui.Trunc(k.key, keyW-1))
			pad := strings.Repeat(" ", max(1, keyW-lipgloss.Width(key)))
			wrapped := strings.Split(lipgloss.NewStyle().Width(textW).Render(k.text), "\n")
			for i, part := range wrapped {
				text := theme.St(theme.Text).Render(strings.TrimRight(part, " "))
				if i == 0 {
					lines = append(lines, " "+key+pad+text)
				} else {
					lines = append(lines, " "+strings.Repeat(" ", keyW)+text)
				}
			}
		}
		lines = append(lines, "")
	}
	return lines[:len(lines)-1]
}

// helpRect is the area of the overlay: in the middle of the screen, as wide as its content.
func (m *Model) helpRect() rect {
	keyW, textW := m.helpCols()
	w := min(keyW+textW+4, max(20, m.width-4))
	h := min(len(m.helpLines())+2, max(5, m.height-3))
	return rect{max(0, (m.width-w)/2), max(0, (m.height-1-h)/2), w, h}
}

// helpBox draws the overlay.
func (m *Model) helpBox() string {
	r := m.helpRect()
	inner := r.w - 2
	lines := m.helpLines()
	rows := r.h - 2
	m.help.off = max(0, min(m.help.off, len(lines)-rows))
	lines = lines[m.help.off:]
	return ui.Box(theme.St(theme.Fg(theme.Accent)).Bold(true).Render("Keys"), ui.PadLines(lines, inner, rows), r.w, theme.Fg(theme.Accent))
}
