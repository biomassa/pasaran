// Package tui is the bubbletea user interface of pasaran: the layout, the document pane in
// view mode and edit mode, the sidebar, the status line, the prompts, and the mouse.
package tui

import (
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/keymap"
	"github.com/biomassa/pasaran/internal/keymap/conv"
	"github.com/biomassa/pasaran/internal/kitty"
	"github.com/biomassa/pasaran/internal/markdown"
	"github.com/biomassa/pasaran/internal/notetree"
	"github.com/biomassa/pasaran/internal/theme"
)

// Options is what the command gives to the UI.
type Options struct {
	Config config.Config
	Vim    bool // --vim: the edit flavor starts as vim
	// NewVim makes the vim keymap. It is nil if vim is not available.
	NewVim func(tabWidth int) keymap.Keymap
	// Images is nil if images are off.
	Images *kitty.Manager
	// The next three are for tests. A nil value gives the real action.
	SaveTheme        func(name string) error
	SaveSidebarWidth func(w int) error
	SaveSidebarSort  func(mode string, desc bool) error
	OpenURL          func(url string) error
	// Notes is the local copy of the Joplin notes and its sync. It is required.
	Notes *Notes
}

// focusPane is the pane that gets the keys.
type focusPane int

const (
	focusDoc focusPane = iota
	focusTree
)

// mode is the mode of the document pane.
type mode int

const (
	modeView mode = iota
	modeEdit
)

// statusTime is the time that a message stays in the status line.
const statusTime = 3 * time.Second

// Messages that the UI sends to itself.
type (
	msgExpiredMsg struct{ seq int }
	themeSavedMsg struct {
		name string
		err  error
	}
	widthSavedMsg struct{ err error }
	sortSavedMsg  struct{ err error }
)

// Model is the whole UI state. Its methods change the state in place and put commands in
// m.cmds. Update returns them in one batch.
type Model struct {
	pads padCache // the padded document lines of the last frames
	// legendKey and legendOut are the last styled hints: they change seldom, and the
	// status line draws them in each frame.
	legendKey, legendOut string
	// Wheel events less than one frame apart share one frame (see holdWheel).
	held     bool      // View gives last again: the model has wheel events that it did not lay out
	frameDue bool      // a frameMsg will come
	built    time.Time // the time of the last frame that View built
	last     tea.View  // the last frame that View built
	noHold   bool      // tests: each wheel event lays out and builds its frame
	opts     Options
	cfg      config.Config
	cache    *markdown.Cache
	// The Joplin notes: nt is the notebook tree.
	nt     *notetree.Tree
	nb     *Notes
	nbPick *notebookPicker
	// autosave, undo of the trash, and sync state (see notes.go)
	autoVer, autoSeq   int
	undoID             string
	undoSeq, syncSeq   int
	syncing, syncAgain bool
	cleaned            bool // the attachment cleanup of this start ran

	width, height int
	showTree      bool
	sidebarW      int
	focus         focusPane
	termDark      bool
	themeGen      int // counts theme changes, for the layout key
	// wantTheme is the theme to start with or the last kept one; a reload brings it back
	// if its file was missing. themeErr is the theme file error that the status shows,
	// which a good reload clears.
	wantTheme, themeErr string

	doc  *doc
	hist []*doc // link history: the documents that a back key returns to
	mode mode

	vimFlavor bool
	convKm    keymap.Keymap
	vimKm     keymap.Keymap
	km        keymap.Keymap // the keymap of edit mode
	find      *conv.FindBox
	findLn    []string // the drawn lines of the find box
	follow    bool     // scroll to show the cursor at the next layout

	// View mode state.
	items    []markdown.Item
	itemsDoc *doc
	itemsRev int
	itemsOK  bool
	itemSel  int  // index of the selected item, -1 for none
	srchPos  bool // the buffer cursor holds the position of the last search jump
	reveal   revealReq

	// Prompts, dialogs, and overlays.
	search     *searchPrompt
	searchHist []string
	help       *helpState
	themes     *themePicker
	img        *imagePicker

	// The status line.
	msg    string
	msgErr bool
	msgSeq int

	// The layout, built at the end of each Update.
	rows []markdown.Row // the rows on the screen, from the anchor of the view down
	lo   markdown.LayoutOpts
	// blk holds the code blocks and tables of blkDoc at the version blkRev.
	blk    []markdown.Block
	blkDoc *doc
	blkRev int
	blkOK  bool
	placed map[int]placedImage

	imgTried map[string]bool    // image files that a load started for
	imgErr   map[string]error   // the images whose load failed, with the error
	resVer   map[string]int64   // the blob_updated_time of the resource images, after a sync
	notePos  map[string]notePos // the remembered place of each note, by id
	shown    *atomic.Int64      // the time of the first View call (Unix ns), or 0: see afterFirstFrame
	imgGen   int                // counts finished image loads, for the layout key

	// Mouse state.
	lastClick  clickInfo
	dragBorder bool
	dragSel    bool
	vsel       viewSel  // the mouse selection of view mode
	lastAct    clickAct // what the last click in the view did, for a double-click
	dragWidth  int

	cmds     []tea.Cmd
	quitting bool

	menu  *ctxMenu  // the open right-click menu
	tdrag *treeDrag // a press on a tree item that may become a drag

	openDir   string // the directory of the resources opened with the system app, or ""
	attachDir string // the directory of the last file that ctrl+p attached
}

// revealReq asks the layout to scroll to a source line.
type revealReq struct {
	line   int
	top    bool // put the line at the top of the pane, else only make it visible
	active bool
}

// New makes the Model for the command line options.
func New(o Options) (*Model, error) {
	cfg := o.Config
	m := &Model{
		wantTheme: cfg.Theme,
		opts:      o,
		cfg:       cfg,
		cache:     markdown.NewCache(),
		termDark:  true,
		itemSel:   -1,
		sidebarW:  cfg.SidebarWidth,
		vimFlavor: (o.Vim || cfg.DefaultMode == "vim") && o.NewVim != nil,
		imgTried:  map[string]bool{},
		imgErr:    map[string]error{},
		resVer:    map[string]int64{},
		notePos:   map[string]notePos{},
		shown:     new(atomic.Int64),
	}
	if o.Notes == nil {
		return nil, errors.New("tui: no notes")
	}
	m.nb = o.Notes
	m.nt = notetree.New()
	m.nt.SetSort(cfg.SidebarSort, cfg.SidebarSortDesc)
	m.refreshTree()
	m.doc = blankDoc()
	m.showTree, m.focus = true, focusTree
	m.loadUI()
	return m, nil
}

// Cleanup returns the escape sequences that delete the images of this run from the
// terminal. The command writes them after the program ends. It is empty without images.
func (m *Model) Cleanup() string {
	m.saveUI()
	m.removeOpenDir()
	if m.opts.Images == nil {
		return ""
	}
	return m.opts.Images.DeleteAll()
}

// Init asks the terminal for its background color.
func (m *Model) Init() tea.Cmd {
	if err := theme.LoadErr(); err != nil {
		m.setThemeErr(err)
	}
	cmds := append(m.cmds, tea.RequestBackgroundColor)
	cmds = append(cmds, m.notesInit()...)
	m.cmds = nil
	return tea.Batch(cmds...)
}

// cmd queues a command for the end of the Update.
func (m *Model) cmd(c tea.Cmd) {
	if c != nil {
		m.cmds = append(m.cmds, c)
	}
}

// Update runs one message, then builds the layout, then returns the queued commands.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.holdWheel(msg); ok {
		return m, cmd
	}
	if _, ok := msg.(frameMsg); ok {
		m.frameDue = false
	}
	m.held = false
	d0, row0 := m.doc, 0
	if d0 != nil {
		row0 = d0.buf.Row
	}
	if !m.notesUpdate(msg) {
		m.update(msg)
	}
	m.skipRepeatedTitle(d0, row0)
	m.afterUpdate()
	m.relayout()
	cmds := m.cmds
	m.cmds = nil
	return m, tea.Batch(cmds...)
}

func (m *Model) update(msg tea.Msg) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.vsel = viewSel{} // the rows change
	case tea.BackgroundColorMsg:
		m.termDark = msg.IsDark()
		if theme.Current() != "default" {
			return // a palette theme paints its own background
		}
		theme.Apply("default", msg.IsDark())
		r, g, b, _ := msg.RGBA()
		theme.BaseBg = fmt.Sprintf("#%02X%02X%02X", r>>8, g>>8, b>>8)
		m.themeChanged()
	case msgExpiredMsg:
		if msg.seq == m.msgSeq {
			m.msg = ""
		}
	case ThemeReloadMsg:
		m.reloadTheme()
	case themeSavedMsg:
		if msg.err != nil {
			m.status("theme "+msg.name+" is in use, but it was not saved: "+msg.err.Error(), true)
			return
		}
		m.status("theme "+msg.name+" · saved for the next start", false)
	case sortSavedMsg:
		if msg.err != nil {
			m.status("the tree sort was not saved: "+msg.err.Error(), true)
		}
	case widthSavedMsg:
		if msg.err != nil {
			m.status("the tree width was not saved: "+msg.err.Error(), true)
		}
	case kitty.LoadedMsg:
		m.imgGen++
		if msg.Err != nil {
			m.imgErr[msg.Path] = msg.Err
		} else {
			delete(m.imgErr, msg.Path)
		}
	case tea.PasteMsg:
		m.paste(msg.Content)
	case tea.ClipboardMsg:
		if m.mode == modeEdit && m.focus == focusDoc && m.find == nil {
			m.paste(msg.Content)
		}
	case tea.MouseClickMsg:
		m.mouseClick(msg.Mouse())
	case tea.MouseReleaseMsg:
		m.mouseRelease(msg.Mouse())
	case tea.MouseMotionMsg:
		m.mouseMotion(msg.Mouse())
	case tea.MouseWheelMsg:
		m.mouseWheel(msg.Mouse())
	case tea.KeyPressMsg:
		m.key(msg)
	}
}

// themeChanged clears what holds colored text, after a change of the theme.
func (m *Model) themeChanged() {
	m.cache.Reset()
	m.themeGen++
}

// status shows a message in the status line for three seconds.
func (m *Model) status(text string, isErr bool) {
	m.msg, m.msgErr = text, isErr
	m.msgSeq++
	seq := m.msgSeq
	m.cmd(tea.Tick(statusTime, func(time.Time) tea.Msg { return msgExpiredMsg{seq} }))
}

// ---- keys ----

// sidebarKeys are the key names of the sidebar toggle. A legacy terminal sends NUL for
// ctrl+backtick, and bubbletea names it ctrl+space or ctrl+@.
var sidebarKeys = map[string]bool{"ctrl+`": true, "ctrl+space": true, "ctrl+@": true}

// normal reports whether the vim keymap is in normal mode with nothing pending.
func (m *Model) normal() bool {
	if m.km == nil {
		return false
	}
	n, ok := m.km.(interface{ Normal() bool })
	return ok && n.Normal()
}

// promptOpen reports whether a prompt takes the typed keys.
func (m *Model) promptOpen() bool {
	if m.search != nil || m.find != nil {
		return true
	}
	if _, on := m.side().Prompt(); on {
		return true
	}
	if m.mode == modeEdit && m.focus == focusDoc && m.km != nil {
		_, _, on := m.km.StatusLine()
		return on
	}
	return false
}

// key routes a key press. The order: quit, overlays, prompts, global keys, the pane.
func (m *Model) key(msg tea.KeyPressMsg) {
	k := msg.String()
	m.vsel = viewSel{} // any key ends the selection of the view, and then does its own action
	if m.menu != nil {
		if k != "ctrl+q" {
			m.menuKey(msg)
			return
		}
		m.menu = nil
	}
	if m.nbPick != nil {
		if k == "ctrl+q" {
			m.nbPick = nil
		} else {
			m.notebookPickerKey(msg)
			return
		}
	}
	if k == "f5" {
		m.startSync()
		return
	}
	if k == "ctrl+q" {
		m.themes, m.help, m.img = nil, nil, nil
		m.askQuit()
		return
	}
	if m.img != nil {
		m.imageKey(msg)
		return
	}
	if m.themes != nil {
		m.themeKey(k)
		return
	}
	if m.help != nil {
		m.helpKey(k)
		return
	}
	if m.search != nil {
		m.searchKey(msg)
		return
	}
	if k == "f1" {
		m.openHelp()
		return
	}
	prompt := m.promptOpen()
	if !prompt {
		switch {
		case sidebarKeys[k]:
			m.toggleTree()
			return
		case k == "alt+h":
			m.focusPane(focusTree)
			return
		case k == "alt+l":
			m.focusPane(focusDoc)
			return
		case k == "ctrl+g":
			m.switchFlavor()
			return
		case k == "ctrl+e": // switch the focus. A hidden sidebar shows.
			if m.focus == focusTree {
				m.focusPane(focusDoc)
			} else {
				m.focusPane(focusTree)
			}
			return
		}
	}
	switch {
	case m.focus == focusTree && !prompt && m.sidebarKey(k):
	case m.focus == focusTree:
		m.treeKey(msg)
	case m.mode == modeView:
		m.viewKey(msg)
	default:
		m.editKey(msg)
	}
}

// sidebarKey handles the keys that the sidebar shares with the app, while no prompt is open:
// q quits, ? opens the help, T opens the theme picker, and tab moves the focus to the
// document. It reports if it used the key.
func (m *Model) sidebarKey(k string) bool {
	switch k {
	case "q":
		m.askQuit()
	case "?":
		m.openHelp()
	case "T":
		m.openThemePicker()
	case "tab", "shift+tab":
		m.focusPane(focusDoc)
	default:
		return false
	}
	return true
}

// paste handles pasted text and a clipboard answer.
func (m *Model) paste(text string) {
	switch {
	case m.themes != nil || m.help != nil:
	case m.img != nil:
		m.pickerPaste(text)
	case m.search != nil:
		m.search.insert(text)
		m.searchUpdate()
	case m.focus == focusTree:
		if _, on := m.side().Prompt(); on {
			for _, r := range oneLine(text) { // the tree has no paste: send the runes as keys
				m.treeKey(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
		}
	case m.mode == modeEdit && m.find != nil:
		for _, r := range oneLine(text) {
			m.editKey(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	case m.mode == modeEdit:
		m.apply(m.km.Paste(m.doc.buf, text))
		m.follow = true
	}
}

// oneLine makes pasted text fit a one-line field: line breaks and tabs become spaces.
func oneLine(s string) string {
	out := make([]rune, 0, len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		out = append(out, r)
	}
	return string(out)
}

// toggleTree shows or hides the sidebar. Showing it does not move the focus. Hiding it
// while it has the focus moves the focus to the document.
// toggleTree shows or hides the notebook tree. A hidden tree gives the focus to the note.
func (m *Model) toggleTree() {
	m.showTree = !m.showTree
	if !m.showTree && m.focus == focusTree {
		m.focus = focusDoc
	}
}

// focusPane moves the focus. A hidden sidebar shows up when it gets the focus.
func (m *Model) focusPane(p focusPane) {
	if p == focusTree {
		m.showTree = true
	}
	m.focus = p
}

// treeKey sends a key to the sidebar and runs its action.
func (m *Model) treeKey(msg tea.KeyPressMsg) { m.noteTreeKey(msg) }

// setDoc shows d in view mode.
func (m *Model) setDoc(d *doc) {
	switched := m.doc != nil && m.doc != d && m.doc.noteID != ""
	if switched {
		m.rememberPos(m.doc)
	}
	if m.mode == modeEdit && m.km != nil && m.doc != d {
		m.km.Reset() // ends the session in the old buffer and removes the mark hook from it
	}
	m.doc = d
	m.mode = modeView
	m.vsel = viewSel{}
	m.find, m.search = nil, nil
	m.itemSel, m.srchPos = -1, false
	m.follow = false
	m.nt.SetOpen(d.noteID)
	if switched {
		m.saveUI()
	}
}

// guard saves the open note, then runs then. Notes save by themselves, so nothing asks.
// If the save fails, then does not run.
func (m *Model) guard(then func()) {
	if m.doc.isNote() && !m.saveNote() {
		return
	}
	then()
}

// askQuit quits, or asks about unsaved changes first.
func (m *Model) askQuit() { m.guard(m.quit) }

func (m *Model) quit() {
	m.quitting = true
	m.cmd(tea.Quit)
}

// pushHistory remembers the open document for the back key.
func (m *Model) pushHistory() {
	if !m.doc.isNote() && !m.doc.image {
		return
	}
	m.hist = append(m.hist, m.doc)
	if len(m.hist) > 100 {
		m.hist = m.hist[1:]
	}
}

// back returns to the previous document of the link history.
func (m *Model) back() {
	if len(m.hist) == 0 {
		m.status("no previous document", false)
		return
	}
	prev := m.hist[len(m.hist)-1]
	if prev.noteID != "" { // the note may have changed: show its current text
		nd, err := m.noteDoc(prev.noteID)
		if err != nil {
			m.hist = m.hist[:len(m.hist)-1]
			m.status("no such note: "+prev.noteID, true)
			return
		}
		if nd.buf.Text() == prev.buf.Text() {
			nd = prev
		}
		prev = nd
	}
	m.guard(func() {
		m.hist = m.hist[:len(m.hist)-1]
		m.setDoc(prev)
	})
}

// save saves the note. It reports whether the note is saved.
func (m *Model) save() bool { return m.saveNote() }

// ---- links ----

// followLink opens the target of a link.
func (m *Model) followLink(url string) {
	if id, ok := resourceID(url); ok {
		m.followJoplinLink(id)
		return
	}
	if hasScheme(url) {
		open := m.opts.OpenURL
		if open == nil {
			open = openURL
		}
		if err := open(url); err != nil {
			m.status("could not open "+url+": "+errText(err), true)
			return
		}
		m.status("opened "+url, false)
		return
	}
	file, anchor := splitAnchor(url)
	d := m.doc
	if file == "" { // #anchor alone: the current document
		if line := markdown.FindHeading(d.buf.Lines, anchor); line >= 0 {
			m.reveal = revealReq{line: line, top: true, active: true}
		} else {
			m.status("no heading: #"+anchor, true)
		}
		return
	}
	m.status("no such file: "+file, true)
}

// ---- keymap ----

// currentKm returns the keymap of the edit flavor, and makes it if needed.
func (m *Model) currentKm() keymap.Keymap {
	if m.vimFlavor && m.opts.NewVim != nil {
		if m.vimKm == nil {
			m.vimKm = m.opts.NewVim(m.cfg.TabWidth)
		}
		return m.vimKm
	}
	if m.convKm == nil {
		m.convKm = conv.New(m.cfg.TabWidth)
	}
	return m.convKm
}

// switchFlavor changes the edit flavor between conventional and vim. In edit mode the
// old keymap is reset first, so that an open insert session ends as one undo step.
func (m *Model) switchFlavor() {
	if !m.vimFlavor && m.opts.NewVim == nil {
		m.status("vim mode is not available", true)
		return
	}
	if m.mode == modeEdit && m.km != nil {
		m.km.Reset()
	}
	m.vimFlavor = !m.vimFlavor
	if m.mode == modeEdit {
		m.doc.buf.ClearSel()
		m.km = m.currentKm()
		m.km.Reset()
	}
	if m.vimFlavor {
		m.status("edit mode: vim", false)
	} else {
		m.status("edit mode: conventional", false)
	}
}

// enterEdit opens edit mode. at is the cursor for a double-click, nil for the last cursor
// of the document.
func (m *Model) enterEdit(at *[2]int) {
	d := m.doc
	if d.readonly {
		m.status("this note is locked in Joplin: read-only", true)
		return
	}
	if !d.isNote() { // the empty pane and the image viewer have no edit mode
		return
	}
	m.mode = modeEdit
	m.vsel = viewSel{}
	m.km = m.currentKm()
	m.km.Reset()
	b := d.buf
	b.ClearSel()
	b.BreakTyping()
	if at != nil {
		b.MoveTo(at[0], at[1])
	} else {
		b.MoveTo(d.editRow, d.editCol)
	}
	m.itemSel = -1
	m.follow = true
}

// leaveEdit returns to view mode. The view keeps the line at its top.
func (m *Model) leaveEdit() {
	if m.mode != modeEdit {
		return
	}
	d := m.doc
	if !m.saveNote() {
		return
	}
	top := m.topLine()
	d.editRow, d.editCol = d.buf.Row, d.buf.Col
	d.buf.ClearSel()
	m.km.Reset()
	m.find = nil
	m.mode = modeView
	m.itemSel, m.srchPos = -1, false
	m.reveal = revealReq{line: top, top: true, active: true}
}

// apply runs the effects of a keymap.
func (m *Model) apply(effects []keymap.Effect) {
	for _, e := range effects {
		switch e.Kind {
		case keymap.KindStatus:
			m.status(e.Text, e.Err)
		case keymap.KindSetClipboard:
			m.cmd(tea.SetClipboard(e.Text))
		case keymap.KindReadClipboard:
			if !m.vimFlavor && m.mode == modeEdit {
				m.cmd(m.pasteImageCmd()) // an image in the clipboard goes in as an attachment
			} else {
				m.cmd(tea.ReadClipboard)
			}
		case keymap.KindSave:
			if m.mode == modeEdit {
				m.leaveEdit() // saves, then view mode
			} else {
				m.save()
			}
		case keymap.KindQuit:
			m.askQuit()
		case keymap.KindForceQuit:
			m.quit()
		case keymap.KindSaveQuit:
			if m.save() {
				m.quit()
			}
		case keymap.KindExitToView:
			m.leaveEdit()
		case keymap.KindSwitchFlavor:
			m.switchFlavor()
		case keymap.KindOpenImagePicker:
			m.openImagePicker()
		case keymap.KindOpenFindBox:
			m.openFind()
		case keymap.KindChanged:
			m.itemSel = -1
			if m.find != nil {
				m.find.Refresh(m.doc.buf)
			}
		}
	}
}

// openFind opens the find and replace box of the conventional edit mode.
func (m *Model) openFind() {
	if m.find == nil {
		m.find = conv.NewFindBox()
	}
	m.cmd(m.find.Open(m.doc.buf, m.docRect().w-2))
}

// editKey sends a key to the find box or to the keymap.
func (m *Model) editKey(msg tea.KeyPressMsg) {
	b := m.doc.buf
	m.follow = true
	if m.find != nil {
		cmd, effects, closed := m.find.HandleKey(b, msg)
		m.cmd(cmd)
		if closed {
			m.find = nil
		}
		m.apply(effects)
		return
	}
	k := msg.String()
	if k == "ctrl+s" && m.vimFlavor && m.normal() {
		m.leaveEdit()
		return
	}
	m.apply(m.km.Handle(b, keymap.Key{Name: k, Text: msg.Text}, m.bodyW(), m.textH()))
}

// topLine returns the source line at the top of the pane.
func (m *Model) topLine() int {
	for _, r := range m.rows {
		if r.Img == nil {
			return r.Line
		}
	}
	if len(m.rows) > 0 {
		return m.rows[0].Line
	}
	return m.doc.top
}
