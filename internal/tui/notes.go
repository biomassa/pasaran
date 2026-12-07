package tui

// This file connects the UI to the Joplin notes: the notebook tree, notes
// as documents with the title as a "# " first line, autosave, the actions
// of the tree, the notebook picker, and the sync.

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/biomassa/pasaran/internal/buffer"
	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/joplin/item"
	"github.com/biomassa/pasaran/internal/joplin/notes"
	"github.com/biomassa/pasaran/internal/joplin/syncer"
	"github.com/biomassa/pasaran/internal/markdown"
	"github.com/biomassa/pasaran/internal/notetree"
	"github.com/biomassa/pasaran/internal/theme"
	"github.com/biomassa/pasaran/internal/ui"
)

// Notes is what the UI needs to work with the Joplin notes.
type Notes struct {
	Repo   *notes.Repo
	Engine *syncer.Engine // nil: no sync folder
	// Watch, if set, delivers a value each time the sync folder changes.
	Watch <-chan struct{}
	// FolderMissing is set when the sync folder of the config is gone.
	FolderMissing bool
}

// The times of the autosave and the syncs.
var (
	autosaveDelay  = time.Second
	syncAfterSave  = 3 * time.Second
	syncAfterWatch = 2 * time.Second
	syncInterval   = 5 * time.Minute
	undoTime       = 10 * time.Second
)

type (
	autosaveMsg struct{ seq int }
	syncDueMsg  struct{ seq int }
	syncTickMsg struct{}
	syncDoneMsg struct {
		rep *syncer.Report
		err error
	}
	watchMsg       struct{}
	undoExpiredMsg struct{ seq int }
)

// ---- the title line ----

var headingPrefix = regexp.MustCompile(`^#{1,6}(\s+|$)`)

// composeNote makes the editor text of a note.
func composeNote(title, body string) string { return "# " + title + "\n\n" + body }

// splitNote splits the editor text into the title and the body: the first
// line without its "# ", and the rest without one blank line after the
// title.
func splitNote(text string) (title, body string) {
	first, rest, _ := strings.Cut(text, "\n")
	title = strings.TrimSpace(headingPrefix.ReplaceAllString(first, ""))
	rest = strings.TrimPrefix(rest, "\n")
	return title, rest
}

// ---- tree entries ----

func (m *Model) lockRepo() func() {
	m.nb.Repo.Mu.Lock()
	return m.nb.Repo.Mu.Unlock
}

// displayTitle is the title of an item as the UI shows it.
func displayTitle(it *item.Item) string {
	if it.Encrypted() {
		return "(encrypted)"
	}
	if it.Title == "" {
		return "(untitled)"
	}
	return it.Title
}

// refreshTree gives the tree the current notebooks and notes.
func (m *Model) refreshTree() {
	defer m.lockRepo()()
	var es []notetree.Entry
	for _, it := range m.nb.Repo.All() {
		t := it.Type()
		if t != item.TypeNote && t != item.TypeFolder {
			continue
		}
		es = append(es, notetree.Entry{
			ID: it.ID(), ParentID: it.ParentID(), Title: displayTitle(it),
			Notebook:  t == item.TypeFolder,
			Deleted:   it.GetInt("deleted_time") != 0,
			Conflict:  it.Get("is_conflict") == "1",
			Locked:    it.Get("is_locked") == "1",
			Encrypted: it.Encrypted(),
			Updated:   it.GetTime("updated_time"),
			Created:   it.GetTime("created_time"),
		})
	}
	m.nt.SetEntries(es)
}

// title of an item by id, for messages.
func (m *Model) itemTitle(id string) string {
	defer m.lockRepo()()
	if it := m.nb.Repo.Get(id); it != nil {
		return displayTitle(it)
	}
	return ""
}

// ---- note documents ----

// noteDoc makes the document of a note.
func (m *Model) noteDoc(id string) (*doc, error) {
	defer m.lockRepo()()
	it := m.nb.Repo.Get(id)
	if it == nil || it.Type() != item.TypeNote {
		return nil, errors.New("no such note")
	}
	d := &doc{noteID: id, noteTitle: displayTitle(it)}
	switch {
	case it.Encrypted():
		d.readonly, d.roLabel = true, "encrypted (no key)"
		d.buf = buffer.New("# " + d.noteTitle)
	case it.Get("is_locked") == "1":
		d.readonly, d.roLabel = true, "locked (read-only)"
		d.buf = buffer.New("# " + d.noteTitle)
	default:
		d.buf = buffer.New(composeNote(it.Title, it.Body))
	}
	m.applyPos(d)
	return d, nil
}

// openNote shows a note in view mode and moves the focus to it.
func (m *Model) openNote(id string) {
	d, err := m.noteDoc(id)
	if err != nil {
		m.status(err.Error(), true)
		return
	}
	m.guard(func() {
		m.setDoc(d)
		m.nt.SetOpen(id)
		m.focus = focusDoc
	})
}

// newNote opens an empty note of notebook parentID in edit mode. The note
// is made at the first save with text, so an untouched new note leaves
// nothing behind.
func (m *Model) newNote(parentID string) {
	m.guard(func() {
		d := &doc{newIn: parentID, buf: buffer.New("# ")}
		m.setDoc(d)
		m.focus = focusDoc
		m.enterEdit(&[2]int{0, 2})
	})
}

// noteSaved is the state of the autosave for the pane title.
// repeatedTitle returns the lines that the pane hides in a note: a first line of
// the text that only repeats the title (plain or as a heading), and the empty line
// after it. The lines stay in the note. In edit mode the cursor skips them.
func (m *Model) repeatedTitle() (from, to int, ok bool) {
	d := m.doc
	if !d.isNote() || len(d.buf.Lines) < 3 || len(d.buf.Lines[1]) != 0 {
		return 0, 0, false
	}
	title, _ := splitNote(string(d.buf.Lines[0]) + "\n")
	first := strings.TrimSpace(headingPrefix.ReplaceAllString(string(d.buf.Lines[2]), ""))
	if title == "" || first != title {
		return 0, 0, false
	}
	if a, b := markdown.Unit(m.blk, 2); a != 2 || b != 2 {
		return 0, 0, false // the line is part of a longer paragraph
	}
	to = 2
	if len(d.buf.Lines) > 3 && len(d.buf.Lines[3]) == 0 {
		to = 3
	}
	return 2, to, true
}

func (m *Model) noteState() string {
	d := m.doc
	switch {
	case d.readonly:
		return d.roLabel
	case m.mode != modeEdit:
		return ""
	case d.buf.Dirty():
		return "unsaved"
	}
	return "saved"
}

// saveNote writes the document to its note. It reports whether the note
// is saved.
func (m *Model) saveNote() bool {
	d := m.doc
	if d.readonly || (!d.buf.Dirty() && d.noteID != "") {
		return true
	}
	title, body := splitNote(d.buf.Text())
	unlock := m.lockRepo()
	var err error
	switch {
	case d.noteID == "" && d.newIn == "":
		unlock()
		return true
	case d.noteID == "":
		if title == "" && strings.TrimSpace(body) == "" {
			unlock()
			return true // nothing typed yet: no note
		}
		var it *item.Item
		if it, err = m.nb.Repo.CreateNote(d.newIn, title, body); err == nil {
			d.noteID = it.ID()
		}
	default:
		err = m.nb.Repo.UpdateNote(d.noteID, title, body)
	}
	unlock()
	if err != nil {
		m.status("could not save: "+err.Error(), true)
		return false
	}
	d.noteTitle = title
	if title == "" {
		d.noteTitle = "(untitled)"
	}
	d.buf.MarkSaved()
	m.refreshTree()
	m.nt.SetOpen(d.noteID)
	m.syncSoon(syncAfterSave)
	return true
}

// afterUpdate runs at the end of each Update: it starts the autosave timer
// when the text of a note changed.
// skipRepeatedTitle moves the cursor off the hidden lines of repeatedTitle: down past
// them when it came from above, else up to the line before them.
func (m *Model) skipRepeatedTitle(d *doc, prevRow int) {
	if m.doc != d || d == nil || d.image || m.mode != modeEdit {
		return
	}
	m.blocksOf()
	from, to, ok := m.repeatedTitle()
	b := d.buf
	if !ok || b.Row < from || b.Row > to {
		return
	}
	if prevRow < from && to+1 < len(b.Lines) {
		b.Row = to + 1
	} else {
		b.Row = from - 1
	}
	b.Col = min(b.Col, max(0, len(b.Lines[b.Row])-1))
}

func (m *Model) afterUpdate() {
	if m.doc == nil {
		return
	}
	d := m.doc
	if d.readonly || !d.buf.Dirty() || d.buf.Ver() == m.autoVer {
		return
	}
	m.autoVer = d.buf.Ver()
	m.autoSeq++
	seq := m.autoSeq
	m.cmd(tea.Tick(autosaveDelay, func(time.Time) tea.Msg { return autosaveMsg{seq} }))
}

// ---- tree actions ----

func (m *Model) noteTreeKey(msg tea.KeyPressMsg) {
	before := m.nt.Current()
	act, cmd := m.nt.HandleKey(msg)
	m.cmd(cmd)
	m.noteAction(act)
	if m.nt.Current() != before {
		m.previewTreeNote()
	}
}

// previewTreeNote opens the note under the tree cursor for viewing after a move of the
// cursor. The focus stays in the tree. Nothing opens while the open note is in edit
// mode, and on a notebook the open note stays.
func (m *Model) previewTreeNote() {
	id := m.nt.CurrentNote()
	if m.mode == modeEdit || id == "" || id == m.doc.noteID {
		return
	}
	f := m.focus
	m.openNote(id)
	m.focus = f
}

func (m *Model) noteAction(a notetree.Action) {
	repo := m.nb.Repo
	switch a.Kind {
	case notetree.Open:
		m.openNote(a.ID)
		if a.Focus && m.doc.noteID == a.ID {
			m.focusPane(focusDoc)
		}
	case notetree.Status:
		m.status(a.Text, false)
	case notetree.Error:
		m.status(a.Text, true)
	case notetree.SortChanged:
		m.cfg.SidebarSort, m.cfg.SidebarSortDesc = a.Text, a.Desc
		save := m.opts.SaveSidebarSort
		if save == nil {
			save = config.SaveSidebarSort
		}
		mode, desc := a.Text, a.Desc
		m.cmd(func() tea.Msg { return sortSavedMsg{err: save(mode, desc)} })
	case notetree.NewNote:
		if a.ParentID == "" {
			m.openNotebookPicker(pickNewNote, "")
			return
		}
		m.newNote(a.ParentID)
	case notetree.NewNotebook:
		unlock := m.lockRepo()
		f, err := repo.CreateFolder(a.ParentID, a.Text)
		unlock()
		if err != nil {
			m.status(err.Error(), true)
			return
		}
		m.refreshTree()
		m.nt.Select(f.ID())
		m.status("new notebook "+a.Text, false)
		m.syncSoon(syncAfterSave)
	case notetree.Rename:
		m.renameItem(a.ID, a.Text)
	case notetree.Trash:
		m.trashItem(a.ID)
	case notetree.Restore:
		title := m.itemTitle(a.ID)
		unlock := m.lockRepo()
		err := repo.Restore(a.ID)
		unlock()
		m.afterChange(err, "restored "+title)
	case notetree.DeleteForever:
		title := m.itemTitle(a.ID)
		m.closeIfGone(a.ID)
		unlock := m.lockRepo()
		err := repo.DeleteForever(a.ID)
		unlock()
		m.afterChange(err, "deleted "+title+" forever")
	case notetree.EmptyTrash:
		unlock := m.lockRepo()
		var err error
		for _, it := range repo.All() {
			if it.GetInt("deleted_time") == 0 || repo.Get(it.ID()) == nil {
				continue
			}
			if p := repo.Get(it.ParentID()); p != nil && p.GetInt("deleted_time") != 0 {
				continue // goes with its parent
			}
			if err = repo.DeleteForever(it.ID()); err != nil {
				break
			}
		}
		unlock()
		m.closeIfGone(m.doc.noteID)
		m.afterChange(err, "")
	case notetree.Move:
		m.openNotebookPicker(pickMove, a.ID)
	case notetree.Undo:
		m.undoTrash()
	}
}

// afterChange refreshes the tree and starts a sync after a change.
func (m *Model) afterChange(err error, msg string) {
	if err != nil {
		m.status(err.Error(), true)
		return
	}
	m.refreshTree()
	if msg != "" {
		m.status(msg, false)
	}
	m.syncSoon(syncAfterSave)
}

// closeIfGone shows an empty pane if the open note is id or will go with
// it.
func (m *Model) closeIfGone(id string) {
	if id == "" || m.doc.noteID == "" {
		return
	}
	unlock := m.lockRepo()
	gone := false
	for p := m.doc.noteID; p != ""; {
		if p == id {
			gone = true
			break
		}
		it := m.nb.Repo.Get(p)
		if it == nil {
			break
		}
		p = it.ParentID()
	}
	unlock()
	if gone {
		m.doc.buf.MarkSaved()
		m.setDoc(blankDoc())
	}
}

func (m *Model) renameItem(id, title string) {
	if m.doc.noteID == id {
		// The open note: change its title line, so that the editor and the
		// note agree.
		if !m.saveNote() {
			return
		}
	}
	unlock := m.lockRepo()
	err := m.nb.Repo.Rename(id, title)
	unlock()
	if errors.Is(err, notes.ErrReadOnly) {
		m.status("this note is locked in Joplin: read-only", true)
		return
	}
	if err == nil && m.doc.noteID == id {
		if d, e := m.noteDoc(id); e == nil {
			mode := m.mode
			row, col := m.doc.buf.Row, m.doc.buf.Col
			m.setDoc(d)
			if mode == modeEdit {
				m.enterEdit(&[2]int{row, col})
			}
		}
	}
	m.afterChange(err, "renamed to "+title)
}

func (m *Model) trashItem(id string) {
	if m.doc.noteID == id {
		m.saveNote()
	}
	title := m.itemTitle(id)
	unlock := m.lockRepo()
	err := m.nb.Repo.Trash(id)
	unlock()
	if err != nil {
		m.status(err.Error(), true)
		return
	}
	m.closeIfGone(id)
	m.undoID = id
	m.undoSeq++
	seq := m.undoSeq
	m.cmd(tea.Tick(undoTime, func(time.Time) tea.Msg { return undoExpiredMsg{seq} }))
	m.afterChange(nil, "moved "+title+" to Trash · u undo")
}

func (m *Model) undoTrash() {
	if m.undoID == "" {
		return
	}
	id := m.undoID
	m.undoID = ""
	title := m.itemTitle(id)
	unlock := m.lockRepo()
	err := m.nb.Repo.Restore(id)
	unlock()
	m.afterChange(err, "restored "+title)
	if err == nil {
		m.nt.Select(id)
	}
}

// ---- notebook picker ----

type pickPurpose int

const (
	pickNewNote pickPurpose = iota
	pickMove
)

// notebookPicker chooses a notebook: for a new note, or as the target of a
// move.
type notebookPicker struct {
	purpose pickPurpose
	itemID  string // the item to move
	filter  []rune
	rows    []pickRow
	cur     int
}

type pickRow struct {
	id, title string
	depth     int
}

const pickerTopLevel = "top level"

func (m *Model) openNotebookPicker(purpose pickPurpose, itemID string) {
	p := &notebookPicker{purpose: purpose, itemID: itemID}
	m.nbPick = p
	m.buildPickRows()
	if len(p.rows) == 0 && purpose == pickNewNote {
		m.nbPick = nil
		m.nt.AskNewNotebook("")
		m.focus = focusTree
	}
}

func (m *Model) buildPickRows() {
	p := m.nbPick
	unlock := m.lockRepo()
	defer unlock()
	repo := m.nb.Repo
	moving := repo.Get(p.itemID)
	movingFolder := moving != nil && moving.Type() == item.TypeFolder
	q := strings.ToLower(string(p.filter))
	var rows []pickRow
	if p.purpose == pickMove && movingFolder && (q == "" || strings.Contains(pickerTopLevel, q)) {
		rows = append(rows, pickRow{id: "", title: pickerTopLevel})
	}
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		kids := repo.Children(parent)
		sortByTitle(kids)
		for _, f := range kids {
			if f.Type() != item.TypeFolder || f.GetInt("deleted_time") != 0 {
				continue
			}
			if movingFolder && f.ID() == p.itemID {
				continue // not into itself or below
			}
			title := displayTitle(f)
			if q == "" || strings.Contains(strings.ToLower(title), q) {
				d := depth
				if q != "" {
					d = 0
				}
				rows = append(rows, pickRow{id: f.ID(), title: title, depth: d})
			}
			walk(f.ID(), depth+1)
		}
	}
	walk("", 0)
	p.rows = rows
	p.cur = max(0, min(p.cur, len(rows)-1))
}

func sortByTitle(its []*item.Item) {
	for i := 1; i < len(its); i++ {
		for j := i; j > 0 && strings.ToLower(its[j].Title) < strings.ToLower(its[j-1].Title); j-- {
			its[j], its[j-1] = its[j-1], its[j]
		}
	}
}

func (m *Model) notebookPickerKey(msg tea.KeyPressMsg) {
	p := m.nbPick
	switch k := msg.String(); k {
	case "esc":
		m.nbPick = nil
	case "up":
		p.cur = max(0, p.cur-1)
	case "down":
		p.cur = min(len(p.rows)-1, p.cur+1)
	case "home":
		p.cur = 0
	case "end":
		p.cur = len(p.rows) - 1
	case "enter":
		if p.cur < 0 || p.cur >= len(p.rows) {
			return
		}
		m.nbPick = nil
		m.pickNotebook(p, p.rows[p.cur].id, p.rows[p.cur].title)
	case "backspace":
		if len(p.filter) > 0 {
			p.filter = p.filter[:len(p.filter)-1]
			p.cur = 0
			m.buildPickRows()
		}
	default:
		if msg.Text != "" {
			p.filter = append(p.filter, []rune(msg.Text)...)
			p.cur = 0
			m.buildPickRows()
		}
	}
}

func (m *Model) pickNotebook(p *notebookPicker, id, title string) {
	switch p.purpose {
	case pickNewNote:
		m.newNote(id)
	case pickMove:
		m.moveNoteItem(p.itemID, id, title)
	}
}

// moveNoteItem moves a note or a notebook into the notebook parentID ("" for the top level),
// whose name is title.
func (m *Model) moveNoteItem(itemID, parentID, title string) {
	if m.doc.noteID == itemID {
		m.saveNote()
	}
	name := m.itemTitle(itemID)
	unlock := m.lockRepo()
	err := m.nb.Repo.Move(itemID, parentID)
	unlock()
	if err != nil && err.Error() == "notes: a note must be in a notebook" {
		m.status("a note must be in a notebook", true)
		return
	}
	m.afterChange(err, "moved "+name+" to "+title)
	if err == nil {
		m.nt.Select(itemID)
	}
}

func (m *Model) pickerBoxRect() rect {
	w := min(50, max(24, m.width-4))
	h := min(len(m.nbPick.rows)+6, m.height-2)
	h = max(h, 7)
	return rect{max(0, (m.width-w)/2), max(0, (m.height-h)/2), w, h}
}

func (m *Model) notebookPickerBox() string {
	p := m.nbPick
	r := m.pickerBoxRect()
	inner := r.w - 2
	rows := r.h - 6
	off := max(0, min(p.cur-rows/2, len(p.rows)-rows))
	lines := []string{" " + theme.St(theme.Text).Render(string(p.filter)), ""}
	for i := off; i < len(p.rows) && i < off+rows; i++ {
		pr := p.rows[i]
		label := ui.Trunc(strings.Repeat("  ", pr.depth)+pr.title, inner-4)
		if i == p.cur {
			lines = append(lines, lipgloss.NewStyle().Background(theme.C(theme.SelBg)).Foreground(theme.C(theme.Fg(theme.Accent))).Bold(true).
				Render(" ▸ "+label+strings.Repeat(" ", max(0, inner-3-lipgloss.Width(label)))))
			continue
		}
		lines = append(lines, "   "+theme.St(theme.Text).Render(label))
	}
	lines = append(lines, "", " "+theme.St(theme.Dim).Render(ui.Trunc("type to filter · enter choose · esc cancel", inner-1)))
	title := "move to"
	if p.purpose == pickNewNote {
		title = "new note in"
	}
	return ui.Box(theme.St(theme.Fg(theme.Accent)).Bold(true).Render(title), ui.PadLines(lines, inner, r.h-2), r.w, theme.Fg(theme.Accent))
}

// ---- sync ----

// syncSoon asks for a sync after d. A later request moves the time.
func (m *Model) syncSoon(d time.Duration) {
	if m.nb.Engine == nil {
		return
	}
	m.syncSeq++
	seq := m.syncSeq
	m.cmd(tea.Tick(d, func(time.Time) tea.Msg { return syncDueMsg{seq} }))
}

// startSync runs a sync in the background, unless one runs.
func (m *Model) startSync() {
	if m.nb.Engine == nil {
		return
	}
	if m.syncing {
		m.syncAgain = true
		return
	}
	if m.doc.noteID != "" || m.doc.newIn != "" {
		m.saveNote() // the sync must see the latest text
	}
	m.syncing = true
	m.nt.Extra = "syncing…"
	e := m.nb.Engine
	m.cmd(func() tea.Msg {
		rep, err := e.Sync(context.Background())
		return syncDoneMsg{rep, err}
	})
}

func (m *Model) syncDone(msg syncDoneMsg) {
	m.syncing = false
	rep, err := msg.rep, msg.err
	switch {
	case err != nil && !m.nb.Engine.Remote.Exists(""):
		m.nt.Extra = "folder missing"
	case err != nil:
		m.nt.Extra = "sync error"
		m.status("sync error: "+err.Error(), true)
	default:
		m.nt.Extra = "synced " + time.Now().Format("15:04")
	}
	m.refreshTree()
	if err == nil && rep != nil {
		switch {
		case len(rep.Warnings) > 0:
			m.status("sync warning: "+rep.Warnings[0], true)
		case rep.Conflicts > 0:
			m.status(strconv.Itoa(rep.Conflicts)+" conflicts · see Conflicts", true)
		case rep.Uploaded+rep.Downloaded > 0 && m.msg == "":
			m.status("sync: "+strconv.Itoa(rep.Uploaded)+" up · "+strconv.Itoa(rep.Downloaded)+" down · "+strconv.Itoa(rep.Conflicts)+" conflicts", false)
		}
	}
	m.refreshResources(rep != nil && rep.Downloaded > 0)
	m.reloadOpenNote()
	if err == nil && !m.cleaned {
		m.cleaned = true
		m.cleanAttachments(rep == nil || len(rep.Warnings)+rep.Conflicts == 0)
	}
	if m.syncAgain {
		m.syncAgain = false
		m.startSync()
	}
}

// cleanAttachments deletes the attachments that no note linked for the days of the
// config, after the first sync of the start: then the notes of the other devices are
// in. A message about it shows when show is true. The deletes go up with a sync.
func (m *Model) cleanAttachments(show bool) {
	days := m.cfg.AttachmentCleanupDays
	if days <= 0 {
		return
	}
	unlock := m.lockRepo()
	n, err := m.nb.Repo.CleanAttachments(time.Duration(days) * 24 * time.Hour)
	unlock()
	switch {
	case err != nil:
		m.status("the unused attachments were not deleted: "+err.Error(), true)
	case n > 0:
		if show {
			s := "s"
			if n == 1 {
				s = ""
			}
			m.status("removed "+strconv.Itoa(n)+" unused attachment"+s, false)
		}
		m.syncSoon(syncAfterSave)
	}
}

// reloadOpenNote shows the new text of the open note after a sync changed
// it, if it has no unsaved edits.
func (m *Model) reloadOpenNote() {
	d := m.doc
	if d.noteID == "" || d.buf.Dirty() {
		return
	}
	nd, err := m.noteDoc(d.noteID)
	if err != nil {
		m.setDoc(blankDoc()) // deleted remotely
		return
	}
	if nd.buf.Text() == d.buf.Text() && nd.readonly == d.readonly {
		return
	}
	mode := m.mode
	row, col := d.buf.Row, d.buf.Col
	n := len(nd.buf.Lines)
	nd.top, nd.sub = min(d.top, n-1), d.sub // the view stays where it was
	nd.editRow, nd.editCol = min(d.editRow, n-1), d.editCol
	m.setDoc(nd)
	if mode == modeEdit {
		m.enterEdit(&[2]int{min(row, len(nd.buf.Lines)-1), col})
	}
}

// waitWatch waits for the next change of the sync folder.
func (m *Model) waitWatch() tea.Cmd {
	ch := m.nb.Watch
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return watchMsg{}
	}
}

// notesUpdate handles the messages of this file. It reports whether it
// took the message.
func (m *Model) notesUpdate(msg tea.Msg) bool {
	switch msg := msg.(type) {
	case autosaveMsg:
		if msg.seq == m.autoSeq {
			m.saveNote()
		}
	case syncDueMsg:
		if msg.seq == m.syncSeq {
			m.startSync()
		}
	case syncTickMsg:
		m.startSync()
		m.cmd(tea.Tick(syncInterval, func(time.Time) tea.Msg { return syncTickMsg{} }))
	case syncDoneMsg:
		m.syncDone(msg)
	case watchMsg:
		m.syncSoon(syncAfterWatch)
		m.cmd(m.waitWatch())
	case clipImageMsg:
		m.pastedImage(msg)
	case undoExpiredMsg:
		if msg.seq == m.undoSeq {
			m.undoID = ""
		}
	case tea.FocusMsg:
		m.startSync()
	default:
		return false
	}
	return true
}

// notesInit returns the commands of the start: the first sync, the timer,
// and the folder watch.
func (m *Model) notesInit() []tea.Cmd {
	if m.nb == nil || m.nb.Engine == nil {
		return nil
	}
	if m.nb.FolderMissing {
		m.nt.Extra = "folder missing"
	}
	cmds := []tea.Cmd{
		func() tea.Msg { return syncDueMsg{m.syncSeq} },
		tea.Tick(syncInterval, func(time.Time) tea.Msg { return syncTickMsg{} }),
	}
	if c := m.waitWatch(); c != nil {
		cmds = append(cmds, c)
	}
	return cmds
}

// sidebar is what the screen needs of the sidebar.
type sidebar interface {
	Title() string
	SortLabel() string
	View(w, h int, focused bool) []string
	Prompt() (string, bool)
	PromptCursor() int
	Hints() string
	Scroll(d int)
}

// side returns the sidebar.
func (m *Model) side() sidebar { return m.nt }
