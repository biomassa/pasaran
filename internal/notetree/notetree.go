// Package notetree is the sidebar of pasaran: the tree of notebooks and
// notes, with the fixed Conflicts and Trash entries, its keys, its prompts,
// and the rows it draws. It does not change the notes itself: keys and
// clicks give an Action that the caller carries out.
package notetree

import (
	"slices"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/ui"
)

// Entry is one notebook or note, as the caller gives it.
type Entry struct {
	ID, ParentID, Title string
	Notebook            bool
	Deleted             bool // in the trash
	Conflict            bool // a conflict copy
	Locked              bool // locked in Joplin: read-only
	Encrypted           bool // not decrypted: no key
	Updated, Created    int64
}

// ActionKind tells the caller what to do after a key or a click.
type ActionKind int

// The kinds of action.
const (
	None          ActionKind = iota
	Open                     // open the note ID
	Status                   // show Text in the status line
	Error                    // show Text as an error
	SortChanged              // save the sort mode Text and Desc
	NewNote                  // make a note in ParentID ("": ask for a notebook)
	NewNotebook              // make the notebook Text in ParentID ("": top level)
	Rename                   // rename ID to Text
	Trash                    // move ID to the trash
	Restore                  // take ID out of the trash
	DeleteForever            // delete ID forever (the user said yes)
	EmptyTrash               // delete all of the trash forever (the user said yes)
	Move                     // ask where to move ID
	Undo                     // undo the last move to the trash
)

// Action is the result of a key or a click.
type Action struct {
	Kind               ActionKind
	ID, ParentID, Text string
	Desc               bool
	Focus              bool // Open: move the focus to the note
}

// The sort modes. They are also the values of the config key sidebar_sort.
const (
	SortTitle   = "title"
	SortUpdated = "updated"
	SortCreated = "created"
)

var sortModes = []string{SortTitle, SortUpdated, SortCreated}

// DefaultDesc reports whether a mode sorts descending by default: the newest first.
func DefaultDesc(mode string) bool { return mode != SortTitle }

func validSort(mode string) bool {
	for _, m := range sortModes {
		if m == mode {
			return true
		}
	}
	return false
}

// The keys of the fixed entries. Item ids are hex, so they cannot clash.
const (
	keyTrash     = "trash"
	keyConflicts = "conflicts"
)

// The names of the fixed entries.
const (
	trashName     = "Trash"
	conflictsName = "Conflicts"
)

type kind int

const (
	kindNotebook kind = iota
	kindNote
	kindTrash
	kindConflicts
)

type node struct {
	key      string // the item id, or keyTrash / keyConflicts
	e        Entry
	kind     kind
	children []*node
	parent   *node
	inTrash  bool // the node is Trash or below it
}

func (n *node) folder() bool { return n.kind != kindNote }

func (n *node) title() string {
	switch n.kind {
	case kindTrash:
		return trashName
	case kindConflicts:
		return conflictsName
	}
	return n.e.Title
}

// row is a line of the tree. A row with no node is the empty row before a top-level entry.
type row struct {
	n     *node
	depth int
}

func (r row) gap() bool { return r.n == nil }

type mode int

const (
	modeTree mode = iota
	modeFilter
	modeNewNotebook
	modeRename
	modeDeleteForever
	modeEmptyTrash
)

// Tree is the sidebar.
type Tree struct {
	entries  []Entry
	roots    []*node // the top level: notebooks and orphan notes, then Conflicts, then Trash
	byKey    map[string]*node
	expanded map[string]bool

	sortMode string
	sortDesc bool

	filter string

	rows      []row
	dirty     bool
	cursor    int
	cursorKey string
	top       int
	height    int
	follow    bool

	openID string

	mode   mode
	input  textinput.Model
	target string // the key that a prompt or question works on
	// Extra is shown after the sort in the bottom border, for the sync state.
	Extra string
	// DropTarget is the key of the row that a drag would drop on, drawn as selected.
	DropTarget string
}

// New returns an empty tree.
func New() *Tree {
	t := &Tree{expanded: map[string]bool{}, dirty: true, follow: true, sortMode: SortTitle}
	ti := textinput.New()
	s := textinput.DefaultStyles(theme.Dark())
	s.Cursor.Blink = false
	ti.SetStyles(s)
	ti.SetVirtualCursor(false)
	ti.Prompt = ""
	t.input = ti
	t.build()
	return t
}

// SetEntries replaces the notebooks and notes. The expansion and the cursor
// stay.
func (t *Tree) SetEntries(es []Entry) {
	first := len(t.entries) == 0 && len(es) > 0
	t.entries = es
	t.build()
	if first && (t.cursorKey == "" || t.cursorKey == keyTrash) {
		// The first items came in: the cursor was on Trash only because
		// Trash was all there was.
		t.cursorKey, t.cursor = "", 0
	}
}

func (t *Tree) build() {
	t.byKey = map[string]*node{}
	for _, e := range t.entries {
		k := kindNote
		if e.Notebook {
			k = kindNotebook
		}
		t.byKey[e.ID] = &node{key: e.ID, e: e, kind: k}
	}
	trash := &node{key: keyTrash, kind: kindTrash, inTrash: true}
	conflicts := &node{key: keyConflicts, kind: kindConflicts}
	var top []*node
	for _, e := range t.entries {
		n := t.byKey[e.ID]
		p := t.byKey[e.ParentID]
		switch {
		case e.Deleted:
			// In the trash, an item shows under its parent if the parent is
			// in the trash too, else at the top of the trash.
			if p != nil && p.kind == kindNotebook && p.e.Deleted {
				n.parent = p
			} else {
				n.parent = trash
			}
		case e.Conflict && !e.Notebook:
			n.parent = conflicts
		case p != nil && p.kind == kindNotebook && !p.e.Deleted:
			n.parent = p
		}
		if n.parent == nil {
			top = append(top, n)
		} else {
			n.parent.children = append(n.parent.children, n)
		}
	}
	var mark func(n *node)
	mark = func(n *node) {
		for _, c := range n.children {
			c.inTrash = true
			mark(c)
		}
	}
	mark(trash)
	t.byKey[keyTrash], t.byKey[keyConflicts] = trash, conflicts
	t.roots = top
	if len(conflicts.children) > 0 {
		t.roots = append(t.roots, conflicts)
	}
	t.roots = append(t.roots, trash)
	t.resort()
}

func (t *Tree) resort() {
	var walk func([]*node)
	walk = func(ns []*node) {
		t.sortNodes(ns)
		for _, n := range ns {
			walk(n.children)
		}
	}
	// The fixed entries stay at the bottom.
	fixed := 0
	for _, n := range t.roots {
		if n.kind == kindTrash || n.kind == kindConflicts {
			fixed++
		}
	}
	walk(t.roots[:len(t.roots)-fixed])
	for _, n := range t.roots[len(t.roots)-fixed:] {
		walk(n.children)
	}
	t.dirty = true
}

func titleLess(a, b *node) int {
	if c := strings.Compare(strings.ToLower(a.title()), strings.ToLower(b.title())); c != 0 {
		return c
	}
	return strings.Compare(a.key, b.key)
}

// sortNodes sorts in place: notebooks first, then by the sort mode, ties
// by title.
func (t *Tree) sortNodes(ns []*node) {
	dir := func(c int) int {
		if t.sortDesc {
			return -c
		}
		return c
	}
	cmp64 := func(a, b int64) int {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	}
	sort.SliceStable(ns, func(i, j int) bool {
		a, b := ns[i], ns[j]
		if a.folder() != b.folder() {
			return a.folder()
		}
		c := 0
		switch t.sortMode {
		case SortTitle:
			c = dir(titleLess(a, b))
		case SortUpdated:
			c = dir(cmp64(a.e.Updated, b.e.Updated))
		case SortCreated:
			c = dir(cmp64(a.e.Created, b.e.Created))
		}
		if c != 0 {
			return c < 0
		}
		return titleLess(a, b) < 0
	})
}

// SetSort sets the sort mode and direction. A bad mode gives the title mode.
func (t *Tree) SetSort(mode string, desc bool) {
	if !validSort(mode) {
		mode, desc = SortTitle, false
	}
	t.sortMode, t.sortDesc = mode, desc
	t.resort()
}

// Sort returns the sort mode and the direction (true is descending).
func (t *Tree) Sort() (string, bool) { return t.sortMode, t.sortDesc }

func (t *Tree) cycleSort() Action {
	next := SortTitle
	for i, m := range sortModes {
		if m == t.sortMode {
			next = sortModes[(i+1)%len(sortModes)]
		}
	}
	t.SetSort(next, DefaultDesc(next))
	return Action{Kind: SortChanged, Text: next, Desc: t.sortDesc}
}

func (t *Tree) reverseSort() Action {
	t.SetSort(t.sortMode, !t.sortDesc)
	return Action{Kind: SortChanged, Text: t.sortMode, Desc: t.sortDesc}
}

// SortLabel returns the bottom border text: the sort, and Extra.
func (t *Tree) SortLabel() string {
	arrow := "↑"
	if t.sortDesc {
		arrow = "↓"
	}
	s := t.sortMode + " " + arrow
	if t.Extra != "" {
		s += " · " + t.Extra
	}
	return s
}

// Title returns the pane title.
func (t *Tree) Title() string {
	if t.filter != "" {
		return "/" + t.filter
	}
	return ""
}

// Hints returns the key hints of the sidebar.
func (t *Tree) Hints() string {
	return "↑↓ move · space open · a note · A notebook · / filter · ? help"
}

// matches reports whether n or something below it matches the filter.
func (t *Tree) matches(n *node, q string) bool {
	if strings.Contains(strings.ToLower(n.title()), q) {
		return true
	}
	for _, c := range n.children {
		if t.matches(c, q) {
			return true
		}
	}
	return false
}

func (t *Tree) flatten(n *node, depth int, q string) {
	if q != "" && !t.matches(n, q) {
		return
	}
	t.rows = append(t.rows, row{n, depth})
	if n.folder() && (t.expanded[n.key] || q != "") {
		for _, c := range n.children {
			t.flatten(c, depth+1, q)
		}
	}
}

func (t *Tree) vis() []row {
	if !t.dirty {
		return t.rows
	}
	t.rows = t.rows[:0]
	q := strings.ToLower(t.filter)
	for _, n := range t.roots {
		// An empty row goes before each top-level entry but the first.
		before := len(t.rows)
		t.flatten(n, 0, q)
		if before > 0 && len(t.rows) > before {
			t.rows = slices.Insert(t.rows, before, row{})
		}
	}
	t.dirty = false
	t.cursor = t.indexOf(t.cursorKey)
	if len(t.rows) > 0 {
		t.cursorKey = t.rows[t.cursor].n.key
	}
	t.follow = true
	return t.rows
}

// indexOf finds the row of a key, or of its nearest visible parent.
func (t *Tree) indexOf(key string) int {
	for n := t.byKey[key]; n != nil; n = n.parent {
		for i, r := range t.rows {
			if r.n == n {
				return i
			}
		}
	}
	i := max(0, min(t.cursor, len(t.rows)-1))
	if i < len(t.rows) && t.rows[i].gap() {
		i++ // the entry after an empty row
	}
	return i
}

func (t *Tree) current() *node {
	rows := t.vis()
	if len(rows) == 0 {
		return nil
	}
	return rows[t.cursor].n
}

func (t *Tree) moveTo(i int) {
	rows := t.vis()
	if len(rows) == 0 {
		return
	}
	i = max(0, min(i, len(rows)-1))
	if rows[i].gap() { // go on in the direction of the move; a gap is never first or last
		if i > t.cursor {
			i++
		} else {
			i--
		}
	}
	t.cursor = i
	t.cursorKey = rows[i].n.key
	t.follow = true
}

// reveal expands the parents of a key.
func (t *Tree) reveal(key string) {
	n := t.byKey[key]
	if n == nil {
		return
	}
	for p := n.parent; p != nil; p = p.parent {
		t.expanded[p.key] = true
	}
	t.dirty = true
}

// SetOpen marks the open note and puts the cursor on it.
func (t *Tree) SetOpen(id string) {
	t.openID = id
	t.Select(id)
}

// Select puts the cursor on an item and reveals it.
func (t *Tree) Select(id string) {
	if t.byKey[id] == nil {
		return
	}
	t.reveal(id)
	t.cursorKey = id
	t.dirty = true
	t.vis()
}

// Expanded returns the keys of the open notebooks (and of Trash and Conflicts) that
// still exist, sorted.
func (t *Tree) Expanded() []string {
	var out []string
	for k, on := range t.expanded {
		if on && (t.byKey[k] != nil || k == keyTrash || k == keyConflicts) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// SetExpanded opens the notebooks with the keys, and closes the others.
func (t *Tree) SetExpanded(keys []string) {
	t.expanded = map[string]bool{}
	for _, k := range keys {
		t.expanded[k] = true
	}
	t.dirty = true
}

// Expand opens a notebook.
func (t *Tree) Expand(id string) {
	t.expanded[id] = true
	t.dirty = true
}

// Current returns the id of the item under the cursor, "" for none or a
// fixed entry.
func (t *Tree) Current() string {
	n := t.current()
	if n == nil || n.kind == kindTrash || n.kind == kindConflicts {
		return ""
	}
	return n.key
}

// CurrentNote returns the id of the note under the cursor, "" when the cursor is not
// on a note.
func (t *Tree) CurrentNote() string {
	if n := t.current(); n != nil && n.kind == kindNote {
		return n.key
	}
	return ""
}

// notebookAt returns the notebook for new items at a node: the node itself
// if it is a notebook, the notebook of a note, or "" elsewhere.
func notebookAt(n *node) string {
	if n == nil || n.inTrash {
		return ""
	}
	switch n.kind {
	case kindNotebook:
		return n.key
	case kindNote:
		if n.parent != nil && n.parent.kind == kindNotebook {
			return n.parent.key
		}
	}
	return ""
}

// HandleKey handles a key while the sidebar has the focus.
func (t *Tree) HandleKey(msg tea.KeyPressMsg) (Action, tea.Cmd) {
	switch t.mode {
	case modeFilter:
		return t.filterKey(msg)
	case modeNewNotebook, modeRename:
		return t.promptKey(msg)
	case modeDeleteForever, modeEmptyTrash:
		return t.confirmKey(msg), nil
	}
	rows := t.vis()
	n := t.current()
	switch msg.String() {
	case "up":
		t.moveTo(t.cursor - 1)
	case "down":
		t.moveTo(t.cursor + 1)
	case "pgup":
		t.moveTo(t.cursor - max(1, t.height-1))
	case "pgdown":
		t.moveTo(t.cursor + max(1, t.height-1))
	case "home":
		t.moveTo(0)
	case "end":
		t.moveTo(len(rows) - 1)
	case "right":
		a := t.enter()
		a.Focus = a.Kind == Open // on a note, → also moves the focus to it
		return a, nil
	case "enter", "space":
		return t.toggle(), nil
	case "left":
		t.left()
	case "s":
		return t.cycleSort(), nil
	case "S":
		return t.reverseSort(), nil
	case "/":
		t.openInput(modeFilter, t.filter)
	case "esc":
		t.clearFilter()
	case "a":
		if n != nil && n.inTrash {
			return Action{Kind: Error, Text: "cannot do that in Trash"}, nil
		}
		return Action{Kind: NewNote, ParentID: notebookAt(n)}, nil
	case "A":
		if n != nil && n.inTrash {
			return Action{Kind: Error, Text: "cannot do that in Trash"}, nil
		}
		t.target = notebookAt(n)
		t.openInput(modeNewNotebook, "")
	case "e":
		if n == nil || n.kind == kindTrash || n.kind == kindConflicts {
			return Action{}, nil
		}
		if n.inTrash {
			return Action{Kind: Error, Text: "cannot do that in Trash"}, nil
		}
		if n.e.Locked || n.e.Encrypted {
			return Action{Kind: Error, Text: "this note is locked in Joplin: read-only"}, nil
		}
		t.target = n.key
		t.openInput(modeRename, n.e.Title)
	case "m":
		if n == nil || n.kind == kindTrash || n.kind == kindConflicts {
			return Action{}, nil
		}
		if n.inTrash {
			return Action{Kind: Error, Text: "cannot do that in Trash"}, nil
		}
		return Action{Kind: Move, ID: n.key}, nil
	case "delete", "backspace":
		if n == nil || n.kind == kindTrash || n.kind == kindConflicts {
			return Action{}, nil
		}
		if n.inTrash {
			t.target = n.key
			t.mode = modeDeleteForever
			return Action{}, nil
		}
		return Action{Kind: Trash, ID: n.key}, nil
	case "r":
		if n != nil && n.inTrash && n.kind != kindTrash {
			return Action{Kind: Restore, ID: n.key}, nil
		}
	case "u":
		return Action{Kind: Undo}, nil
	}
	return Action{}, nil
}

// AskEmptyTrash opens the question that empties the trash.
func (t *Tree) AskEmptyTrash() {
	if len(t.byKey[keyTrash].children) > 0 {
		t.mode = modeEmptyTrash
	}
}

// AskDeleteForever opens the question that deletes an item of the trash.
func (t *Tree) AskDeleteForever(id string) {
	if n := t.byKey[id]; n != nil && n.inTrash && n.kind != kindTrash {
		t.target = id
		t.mode = modeDeleteForever
	}
}

// AskRename opens the rename prompt for an item.
func (t *Tree) AskRename(id string) {
	if n := t.byKey[id]; n != nil && !n.inTrash && n.kind != kindConflicts {
		t.target = id
		t.openInput(modeRename, n.e.Title)
	}
}

// AskNewNotebook opens the prompt for a new notebook in parentID.
func (t *Tree) AskNewNotebook(parentID string) {
	t.target = parentID
	t.openInput(modeNewNotebook, "")
}

func (t *Tree) toggle() Action {
	n := t.current()
	if n == nil {
		return Action{}
	}
	if n.folder() && t.expanded[n.key] {
		t.expanded[n.key] = false
		t.dirty = true
		t.vis()
		return Action{}
	}
	return t.enter()
}

func (t *Tree) enter() Action {
	n := t.current()
	if n == nil {
		return Action{}
	}
	if !n.folder() {
		return Action{Kind: Open, ID: n.key}
	}
	if t.expanded[n.key] {
		if len(n.children) > 0 {
			t.moveTo(t.cursor + 1)
		}
		return Action{}
	}
	t.expanded[n.key] = true
	t.dirty = true
	t.vis()
	return Action{}
}

func (t *Tree) left() {
	n := t.current()
	if n == nil {
		return
	}
	if n.folder() && t.expanded[n.key] {
		t.expanded[n.key] = false
		t.dirty = true
		t.vis()
		return
	}
	if n.parent != nil {
		t.cursorKey = n.parent.key
		t.dirty = true
		t.vis()
	}
}

func (t *Tree) filterKey(msg tea.KeyPressMsg) (Action, tea.Cmd) {
	switch msg.String() {
	case "esc":
		t.closeInput()
		t.clearFilter()
		return Action{}, nil
	case "enter":
		t.closeInput()
		return Action{}, nil
	case "up":
		t.moveTo(t.cursor - 1)
		return Action{}, nil
	case "down":
		t.moveTo(t.cursor + 1)
		return Action{}, nil
	}
	var cmd tea.Cmd
	t.input, cmd = t.input.Update(msg)
	if t.filter != t.input.Value() {
		t.filter = t.input.Value()
		t.dirty = true
		t.vis()
	}
	return Action{}, cmd
}

func (t *Tree) clearFilter() {
	if t.filter == "" {
		return
	}
	t.filter = ""
	t.reveal(t.cursorKey)
	t.dirty = true
	t.vis()
}

func (t *Tree) promptKey(msg tea.KeyPressMsg) (Action, tea.Cmd) {
	switch msg.String() {
	case "esc":
		t.closeInput()
		return Action{}, nil
	case "enter":
		name := strings.TrimSpace(t.input.Value())
		m := t.mode
		t.closeInput()
		if name == "" {
			return Action{}, nil
		}
		if m == modeRename {
			return Action{Kind: Rename, ID: t.target, Text: name}, nil
		}
		return Action{Kind: NewNotebook, ParentID: t.target, Text: name}, nil
	}
	var cmd tea.Cmd
	t.input, cmd = t.input.Update(msg)
	return Action{}, cmd
}

// confirmKey handles the y/n questions. Only y says yes.
func (t *Tree) confirmKey(msg tea.KeyPressMsg) Action {
	m := t.mode
	t.mode = modeTree
	if msg.String() != "y" {
		return Action{}
	}
	if m == modeEmptyTrash {
		return Action{Kind: EmptyTrash}
	}
	return Action{Kind: DeleteForever, ID: t.target}
}

// Scroll moves the view by d rows.
func (t *Tree) Scroll(d int) {
	n := len(t.vis())
	t.top = max(0, min(t.top+d, n-max(t.height, 1)))
	t.follow = false
}

// Click selects row y of the last View. A double click opens or toggles.
func (t *Tree) Click(y int, double bool) Action {
	if t.mode != modeTree {
		return Action{}
	}
	i := t.top + y
	rows := t.vis()
	if y < 0 || i >= len(rows) || rows[i].gap() {
		return Action{}
	}
	t.moveTo(i)
	t.follow = false
	if double {
		return t.toggle()
	}
	return Action{}
}

// RowInfo describes a row of the tree.
type RowInfo struct {
	ID       string // the item id, or "trash" / "conflicts" for the fixed entries
	ParentID string // the notebook of the item
	Title    string
	Notebook bool
	Note     bool
	Trash    bool // the Trash entry itself
	InTrash  bool // an item in Trash
	Fixed    bool // Trash or Conflicts
}

// info describes a node.
func info(n *node) RowInfo {
	return RowInfo{
		ID: n.key, ParentID: n.e.ParentID, Title: n.title(),
		Notebook: n.kind == kindNotebook, Note: n.kind == kindNote,
		Trash:   n.kind == kindTrash,
		InTrash: n.inTrash && n.kind != kindTrash,
		Fixed:   n.kind == kindTrash || n.kind == kindConflicts,
	}
}

// InfoAt describes row y of the last View. ok is false below the rows and on an empty row.
func (t *Tree) InfoAt(y int) (RowInfo, bool) {
	i := t.top + y
	rows := t.vis()
	if y < 0 || i >= len(rows) || rows[i].gap() {
		return RowInfo{}, false
	}
	return info(rows[i].n), true
}

// GapAt reports whether row y of the last View is an empty row between top-level entries.
func (t *Tree) GapAt(y int) bool {
	i := t.top + y
	rows := t.vis()
	return y >= 0 && i < len(rows) && rows[i].gap()
}

// Info describes the item with an id.
func (t *Tree) Info(id string) (RowInfo, bool) {
	n := t.byKey[id]
	if n == nil {
		return RowInfo{}, false
	}
	return info(n), true
}

// RowAt returns the item id at row y of the last View ("trash" and
// "conflicts" for the fixed entries), or "".
func (t *Tree) RowAt(y int) string {
	i := t.top + y
	rows := t.vis()
	if y < 0 || i >= len(rows) || rows[i].gap() {
		return ""
	}
	return rows[i].n.key
}

func (t *Tree) promptLabel() string {
	switch t.mode {
	case modeFilter:
		return "filter: "
	case modeNewNotebook:
		return "new notebook: "
	case modeRename:
		return "rename: "
	}
	return ""
}

// PromptCursor returns the column of the text cursor in the prompt line, or
// -1 if no text prompt is open.
func (t *Tree) PromptCursor() int {
	label := t.promptLabel()
	if label == "" {
		return -1
	}
	rs := []rune(t.input.Value())
	pos := max(0, min(t.input.Position(), len(rs)))
	return ansi.StringWidth(label) + ansi.StringWidth(string(rs[:pos]))
}

// Prompt returns the status line text of an open prompt or question.
func (t *Tree) Prompt() (string, bool) {
	switch t.mode {
	case modeFilter, modeNewNotebook, modeRename:
		return t.promptLabel() + t.input.View(), true
	case modeDeleteForever:
		title := ""
		if n := t.byKey[t.target]; n != nil {
			title = n.title()
		}
		return "delete " + title + " forever? y/n", true
	case modeEmptyTrash:
		return "delete all " + itoa(t.countTrash()) + " items in Trash forever? y/n", true
	}
	return "", false
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func (t *Tree) countTrash() int {
	c := 0
	var walk func(*node)
	walk = func(n *node) {
		for _, ch := range n.children {
			c++
			walk(ch)
		}
	}
	walk(t.byKey[keyTrash])
	return c
}

func (t *Tree) openInput(m mode, value string) {
	t.mode = m
	t.input.SetValue(value)
	t.input.CursorEnd()
	t.input.Focus()
}

func (t *Tree) closeInput() {
	t.mode = modeTree
	t.input.Blur()
	t.input.SetValue("")
}

// View draws h lines of w cells.
func (t *Tree) View(w, h int, focused bool) []string {
	rows := t.vis()
	t.height = h
	if t.follow {
		if t.cursor < t.top {
			t.top = t.cursor
		} else if t.cursor >= t.top+h {
			t.top = t.cursor - h + 1
		}
		t.follow = false
	}
	t.top = max(0, min(t.top, len(rows)-h))
	out := make([]string, h)
	notebooks := false
	for _, e := range t.entries {
		if e.Notebook && !e.Deleted {
			notebooks = true
			break
		}
	}
	for i := range out {
		idx := t.top + i
		if idx >= len(rows) {
			out[i] = strings.Repeat(" ", max(w, 0))
			if idx == len(rows) && !notebooks && t.filter == "" {
				out[i] = ui.Pad(lipgloss.NewStyle().Foreground(theme.C(theme.Dim)).Render("  no notebooks · A makes one"), w, lipgloss.NewStyle())
			}
			continue
		}
		if rows[idx].gap() {
			out[i] = strings.Repeat(" ", max(w, 0))
			continue
		}
		target := t.DropTarget != "" && rows[idx].n.key == t.DropTarget
		out[i] = t.line(rows[idx], w, idx == t.cursor || target, focused || target)
	}
	return out
}

func (t *Tree) line(r row, w int, selected, focused bool) string {
	base := lipgloss.NewStyle()
	bg := theme.BaseBg
	if bg == "" {
		bg = "#000000"
		if !theme.Dark() {
			bg = "#FFFFFF"
		}
	}
	if selected {
		bg = theme.SelBgDim
		if focused {
			bg = theme.SelBg
		}
		base = base.Background(theme.C(bg))
	}
	accent := theme.Readable(theme.Fg(theme.Accent), bg, 4.5)
	muted := theme.Readable(theme.Muted, bg, 4.5)
	marker := "  "
	markerSt := base.Foreground(theme.C(muted))
	var nameSt lipgloss.Style
	name := r.n.title()
	switch r.n.kind {
	case kindNotebook, kindTrash, kindConflicts:
		marker = "▸ "
		if t.expanded[r.n.key] || t.filter != "" {
			marker = "▾ "
		}
		markerSt = base.Foreground(theme.C(accent)).Bold(true)
		nameSt = markerSt
		if r.n.kind != kindNotebook {
			nameSt = base.Foreground(theme.C(muted)).Bold(true)
		}
	default:
		nameSt = base.Foreground(theme.C(theme.Text))
	}
	switch {
	case r.n.kind == kindNote && r.n.key == t.openID:
		nameSt = base.Foreground(theme.C(accent))
	case r.n.e.Locked || r.n.e.Encrypted:
		nameSt = nameSt.Foreground(theme.C(theme.Dim))
	}
	s := base.Render(strings.Repeat(" ", 2*r.depth)) + markerSt.Render(marker) + nameSt.Render(name)
	return ui.Pad(s, w, base)
}
