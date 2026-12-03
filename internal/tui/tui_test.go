package tui

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/biomassa/pasaran/internal/buffer"
	"github.com/biomassa/pasaran/internal/config"
	"github.com/biomassa/pasaran/internal/joplin/notes"
	"github.com/biomassa/pasaran/internal/joplin/store"
	"github.com/biomassa/pasaran/internal/keymap"
	"github.com/biomassa/pasaran/internal/kitty"
)

// keyOf makes a key press from a key string such as "a", "ctrl+s", or "shift+tab".
func keyOf(s string) tea.KeyPressMsg {
	var mod tea.KeyMod
	for {
		switch {
		case strings.HasPrefix(s, "ctrl+") && len(s) > 5:
			mod |= tea.ModCtrl
			s = s[5:]
			continue
		case strings.HasPrefix(s, "alt+") && len(s) > 4:
			mod |= tea.ModAlt
			s = s[4:]
			continue
		case strings.HasPrefix(s, "shift+") && len(s) > 6:
			mod |= tea.ModShift
			s = s[6:]
			continue
		}
		break
	}
	names := map[string]rune{
		"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
		"home": tea.KeyHome, "end": tea.KeyEnd, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
		"f1": tea.KeyF1, "delete": tea.KeyDelete, "space": tea.KeySpace,
	}
	if c, ok := names[s]; ok {
		k := tea.KeyPressMsg{Code: c, Mod: mod}
		if s == "space" && mod == 0 {
			k.Text = " "
		}
		return k
	}
	r := []rune(s)[0]
	k := tea.KeyPressMsg{Code: r, Mod: mod}
	if mod&^tea.ModShift == 0 {
		k.Text = s
	}
	return k
}

// testModel opens the text of the file at path as a note, in a model of 140x24 cells.
// The note is in a fresh store without a sync folder. An empty path opens no note, and
// the tree has the focus.
func testModel(t *testing.T, path string) *Model {
	t.Helper()
	return testModelSize(t, path, 140, 24)
}

// testModelSize is testModel with a screen size.
func testModelSize(t testing.TB, path string, w, h int) *Model {
	t.Helper()
	return testModelOpts(t, path, w, h, nil)
}

// testModelOpts is testModelSize with a function that changes the options.
func testModelOpts(t testing.TB, path string, w, h int, opt func(*Options)) *Model {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	st, err := store.Create(t.TempDir(), "pw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	repo, err := notes.Open(st)
	if err != nil {
		t.Fatal(err)
	}
	nb, _ := repo.CreateFolder("", "nb")
	o := Options{
		Config:           config.Defaults(),
		SaveTheme:        func(string) error { return nil },
		SaveSidebarWidth: func(int) error { return nil },
		SaveSidebarSort:  func(string, bool) error { return nil },
		OpenURL:          func(string) error { return nil },
		Notes:            &Notes{Repo: repo},
	}
	if opt != nil {
		opt(&o)
	}
	m, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	if path == "" {
		return m
	}
	data, _ := os.ReadFile(path)
	text := strings.TrimSuffix(string(data), "\n")
	n, err := repo.CreateNote(nb.ID(), "t", "")
	if err != nil {
		t.Fatal(err)
	}
	m.refreshTree()
	m.setDoc(&doc{noteID: n.ID(), noteTitle: "t", buf: buffer.New(text)})
	m.focus = focusDoc
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// press sends keys to the model.
func press(m *Model, keys ...string) {
	for _, k := range keys {
		m.Update(keyOf(k))
	}
}

// typeText sends each rune of s as a key press.
func typeText(m *Model, s string) {
	for _, r := range s {
		press(m, string(r))
	}
}

// screenText returns the screen without styles.
func screenText(m *Model) string { return ansi.Strip(m.View().Content) }

func writeTemp(t *testing.T, name, content string, perm os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestKeyNames(t *testing.T) {
	for _, tc := range []struct {
		msg  tea.KeyPressMsg
		want string
	}{
		{tea.KeyPressMsg{Code: '`', Mod: tea.ModCtrl}, "ctrl+`"},
		{tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}, "ctrl+space"},
		{keyOf("T"), "T"},
		{keyOf("?"), "?"},
		{keyOf("shift+tab"), "shift+tab"},
		{keyOf("f1"), "f1"},
		{keyOf("space"), "space"},
		{keyOf("alt+h"), "alt+h"},
		{keyOf("ctrl+w"), "ctrl+w"},
	} {
		if got := tc.msg.String(); got != tc.want {
			t.Errorf("String() = %q, want %q", got, tc.want)
		}
	}
	for _, name := range []string{"ctrl+`", "ctrl+space", "ctrl+@"} {
		if !sidebarKeys[name] {
			t.Errorf("%s is not a sidebar key", name)
		}
	}
}

func TestViewSearch(t *testing.T) {
	var sb strings.Builder
	for i := 0; i < 60; i++ {
		sb.WriteString("line\n")
	}
	sb.WriteString("Needle here\n")
	for i := 0; i < 10; i++ {
		sb.WriteString("line\n")
	}
	sb.WriteString("needle again\n")
	p := writeTemp(t, "a.md", sb.String(), 0o644)
	m := testModel(t, p)
	press(m, "/")
	typeText(m, "needle")
	if m.topLine() == 0 {
		t.Error("the incremental search did not scroll")
	}
	if b := m.doc.buf; b.Row != 60 || len(b.Search.Matches) != 2 {
		t.Errorf("row %d, matches %d", b.Row, len(b.Search.Matches))
	}
	if !strings.Contains(ansi.Strip(m.statusLine()), "/needle") {
		t.Errorf("status line %q", ansi.Strip(m.statusLine()))
	}
	press(m, "esc")
	if m.topLine() != 0 || m.doc.buf.Search.Highlight || m.search != nil {
		t.Error("esc did not restore")
	}
	press(m, "/")
	typeText(m, "needle")
	press(m, "enter")
	if m.search != nil || !m.doc.buf.Search.Highlight {
		t.Fatal("enter did not keep the highlight")
	}
	press(m, "n")
	if m.doc.buf.Row != 71 {
		t.Errorf("n went to row %d", m.doc.buf.Row)
	}
	press(m, "n")
	if m.doc.buf.Row != 60 || m.msg != "search hit BOTTOM, continuing at TOP" {
		t.Errorf("wrap: row %d message %q", m.doc.buf.Row, m.msg)
	}
	press(m, "N")
	if m.doc.buf.Row != 71 || m.msg != "search hit TOP, continuing at BOTTOM" {
		t.Errorf("N: row %d message %q", m.doc.buf.Row, m.msg)
	}
	press(m, "esc")
	if m.doc.buf.Search.Highlight {
		t.Error("esc did not clear the highlight")
	}
	press(m, "/")
	typeText(m, "zzz")
	if !strings.Contains(ansi.Strip(m.statusLine()), "pattern not found: zzz") {
		t.Errorf("status line %q", ansi.Strip(m.statusLine()))
	}
	press(m, "enter")
	if m.msg != "pattern not found: zzz" {
		t.Errorf("message %q", m.msg)
	}
	press(m, "/")
	typeText(m, "(")
	if !strings.Contains(ansi.Strip(m.statusLine()), "bad pattern: ") {
		t.Errorf("status line %q", ansi.Strip(m.statusLine()))
	}
	press(m, "esc", "/", "up")
	if string(m.search.text) != "zzz" {
		t.Errorf("history gave %q", string(m.search.text))
	}
}

// enter after a search edits the document at the current match. Without the highlight,
// enter does not edit.
func TestEnterEditsAtMatch(t *testing.T) {
	p := writeTemp(t, "a.md", "one\ntwo words here\nthree\n", 0o644)
	m := testModel(t, p)
	press(m, "enter")
	if m.mode == modeEdit {
		t.Fatal("enter with no search opened edit mode")
	}
	press(m, "/")
	typeText(m, "words")
	press(m, "enter")
	if m.mode == modeEdit {
		t.Fatal("the prompt enter opened edit mode")
	}
	press(m, "enter")
	if b := m.doc.buf; m.mode != modeEdit || b.Row != 1 || b.Col != 4 {
		t.Errorf("mode %v, cursor %d:%d", m.mode, b.Row, b.Col)
	}
	if !m.doc.buf.Search.Highlight {
		t.Error("the highlight went off")
	}
}

func TestSearchShowsSourceOnlyForMatches(t *testing.T) {
	p := writeTemp(t, "a.md", "# Title\n\nsome **bold** text\nother **bold** line\n", 0o644)
	m := testModel(t, p)
	press(m, "/")
	typeText(m, "some")
	press(m, "enter")
	s := screenText(m)
	if !strings.Contains(s, "some **bold** text") || strings.Contains(s, "other **bold**") {
		t.Errorf("screen:\n%s", s)
	}
}

func TestItemsTabAndToggle(t *testing.T) {
	p := writeTemp(t, "a.md", "- [ ] one\n\n[link](other.md)\n\n- [x] two\n", 0o644)
	m := testModel(t, p)
	press(m, "]")
	it, ok := m.selectedItem()
	if !ok || it.Kind != 0 || it.Line != 0 {
		t.Fatalf("first tab: %+v %v", it, ok)
	}
	press(m, "]")
	if it, _ = m.selectedItem(); it.Line != 2 {
		t.Errorf("second tab: %+v", it)
	}
	press(m, "]", "]")
	if it, _ = m.selectedItem(); it.Line != 0 {
		t.Errorf("wrap: %+v", it)
	}
	press(m, "[")
	if it, _ = m.selectedItem(); it.Line != 4 {
		t.Errorf("shift+tab: %+v", it)
	}
	press(m, "space")
	if got := string(m.doc.buf.Lines[4]); got != "- [ ] two" {
		t.Errorf("toggle: %q", got)
	}
	// The highlight must not leak into the cache: after esc the first row has no reverse.
	press(m, "]", "esc")
	if m.itemSel != -1 {
		t.Error("esc kept the selection")
	}
	// Space without a selected checkbox pages down.
	press(m, "space")
	if m.doc.buf.Lines[4][3] != ' ' {
		t.Error("space toggled without a selection")
	}
}

// keyOfNamed makes the key press of a sidebar toggle name.
func keyOfNamed(name string) tea.KeyPressMsg {
	switch name {
	case "ctrl+space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Mod: tea.ModCtrl}
	case "ctrl+@":
		return tea.KeyPressMsg{Code: '@', Mod: tea.ModCtrl}
	}
	return tea.KeyPressMsg{Code: '`', Mod: tea.ModCtrl}
}

// fakeVim is a keymap that stands for the vim engine in the tests.
type fakeVim struct {
	normal   bool
	resets   int
	visual   [2]int // the anchor of the last StartVisual
	visualOn bool
}

func (f *fakeVim) Handle(b *buffer.Buffer, k keymap.Key, w, rows int) []keymap.Effect {
	if k.Name == "esc" {
		return []keymap.Effect{keymap.ExitToView()}
	}
	return nil
}
func (f *fakeVim) Paste(*buffer.Buffer, string) []keymap.Effect { return nil }
func (f *fakeVim) ModeLabel() string                            { return "NORMAL" }
func (f *fakeVim) Hints() string                                { return "esc view · :w save · ctrl+g conventional" }
func (f *fakeVim) StatusLine() (string, int, bool)              { return "", 0, false }
func (f *fakeVim) Reset()                                       { f.resets++ }
func (f *fakeVim) Normal() bool                                 { return f.normal }
func (f *fakeVim) StartVisual(b *buffer.Buffer, row, col int) {
	f.visual = [2]int{row, col}
	f.visualOn = true
}
func (f *fakeVim) LeaveVisual(*buffer.Buffer) { f.visualOn = false }

func TestFlavorSwitch(t *testing.T) {
	p := writeTemp(t, "a.md", "x\n", 0o644)
	fv := &fakeVim{normal: true}
	m := testModel(t, p)
	m.opts.NewVim = func(int) keymap.Keymap { return fv }
	press(m, "ctrl+g")
	if !m.vimFlavor || m.msg != "edit mode: vim" {
		t.Errorf("vim=%v message %q", m.vimFlavor, m.msg)
	}
	press(m, "e")
	m.msg = ""
	if m.km != keymap.Keymap(fv) || !strings.Contains(ansi.Strip(m.statusLine()), "NORMAL") {
		t.Error("e did not open the vim keymap")
	}
	if got := ansi.Strip(m.statusLine()); !strings.Contains(got, "esc view · :w save · ctrl+g conventional") {
		t.Errorf("status line %q", got)
	}
	resets := fv.resets
	press(m, "ctrl+g")
	if m.vimFlavor || m.msg != "edit mode: conventional" || fv.resets <= resets {
		t.Errorf("vim=%v message %q resets %d", m.vimFlavor, m.msg, fv.resets)
	}
	if m.mode != modeEdit || m.km.ModeLabel() != "EDIT" {
		t.Error("the switch must keep edit mode with the conventional keymap")
	}
	// ctrl+e switches the focus in all edit modes.
	press(m, "ctrl+g")
	fv.normal = false
	press(m, "ctrl+e")
	if m.focus != focusTree {
		t.Error("ctrl+e in vim insert mode")
	}
	press(m, "alt+l")
	press(m, "esc")
	if m.mode != modeView {
		t.Error("esc did not leave edit mode")
	}
	press(m, "ctrl+g")
	if m.vimFlavor {
		t.Error("ctrl+g in view mode")
	}
}

func TestEditCursorIsKept(t *testing.T) {
	p := writeTemp(t, "a.md", "one\ntwo\nthree\n", 0o644)
	m := testModel(t, p)
	press(m, "e", "down", "down", "right", "esc")
	if m.mode != modeView {
		t.Fatal("not in view mode")
	}
	press(m, "/")
	typeText(m, "one")
	press(m, "enter", "e")
	if b := m.doc.buf; b.Row != 2 || b.Col != 1 {
		t.Errorf("cursor %d:%d, want 2:1", b.Row, b.Col)
	}
}

func TestEditModeFindBox(t *testing.T) {
	p := writeTemp(t, "a.md", "## head\nfoo bar foo\n", 0o644)
	m := testModel(t, p)
	press(m, "e", "ctrl+f")
	if m.find == nil {
		t.Fatal("no find box")
	}
	typeText(m, "foo")
	s := screenText(m)
	if !strings.Contains(s, "Find · 1 of 2") || !strings.Contains(s, "## head") {
		t.Errorf("screen:\n%s", s)
	}
	press(m, "esc")
	if m.find != nil || m.mode != modeEdit {
		t.Error("esc must close only the box")
	}
}

func TestThemePicker(t *testing.T) {
	p := writeTemp(t, "a.md", "x\n", 0o644)
	var saved string
	m := testModel(t, p)
	m.opts.SaveTheme = func(n string) error { saved = n; return nil }
	defer m.previewTheme("default")
	press(m, "T")
	if m.themes == nil {
		t.Fatal("no picker")
	}
	press(m, "down")
	if !strings.Contains(screenText(m), "↑/↓ preview · enter keep · esc back") {
		t.Error("no hint")
	}
	press(m, "esc")
	if m.themes != nil || m.msg != "theme default" {
		t.Errorf("esc: message %q", m.msg)
	}
	press(m, "T", "down")
	m.themeKey("enter") // direct call: Update would hide the command in a batch
	if m.themes != nil || len(m.cmds) != 1 {
		t.Fatalf("enter: picker %v, cmds %d", m.themes, len(m.cmds))
	}
	msg, ok := m.cmds[0]().(themeSavedMsg)
	if !ok || msg.name != "catppuccin-mocha" || saved != "catppuccin-mocha" {
		t.Errorf("save: %+v, saved %q", msg, saved)
	}
}

// sidebarModel makes a model whose sidebar has the focus, in a directory with one file.
func sidebarModel(t *testing.T) *Model {
	t.Helper()
	m := testModel(t, writeTemp(t, "a.md", "x\n", 0o644))
	press(m, "ctrl+e")
	if m.focus != focusTree {
		t.Fatal("the sidebar has no focus")
	}
	return m
}

func TestSidebarQuitAndHelp(t *testing.T) {
	m := sidebarModel(t)
	press(m, "?")
	if m.help == nil {
		t.Fatal("? did not open the help")
	}
	press(m, "esc", "T")
	if m.themes == nil {
		t.Fatal("T in the tree did not open the theme picker")
	}
	press(m, "esc", "q")
	if !m.quitting {
		t.Fatal("q did not quit")
	}
}

func TestSidebarTab(t *testing.T) {
	m := sidebarModel(t)
	press(m, "tab")
	if m.focus != focusDoc {
		t.Fatal("tab did not focus the document")
	}
	press(m, "ctrl+e", "shift+tab")
	if m.focus != focusDoc {
		t.Fatal("shift+tab did not focus the document")
	}
	press(m, "tab") // in view mode, tab goes back to the sidebar
	if m.focus != focusTree {
		t.Fatal("tab in the document did not focus the sidebar")
	}
}

func TestHelpOverlay(t *testing.T) {
	p := writeTemp(t, "a.md", "x\n", 0o644)
	m := testModel(t, p)
	press(m, "?")
	s := screenText(m)
	if m.help == nil || !strings.Contains(s, "Keys") || !strings.Contains(s, "scroll one row") {
		t.Errorf("screen:\n%s", s)
	}
	press(m, "j", "esc")
	if m.help != nil {
		t.Error("esc did not close")
	}
	press(m, "f1", "f1")
	if m.help != nil {
		t.Error("F1 did not toggle")
	}
}

func TestStatusLineHints(t *testing.T) {
	p := writeTemp(t, "a.md", "x\n", 0o644)
	m := testModel(t, p)
	m.msg = ""
	line := ansi.Strip(m.statusLine())
	if !strings.Contains(line, "VIEW") || !strings.Contains(line, viewHints) || !strings.Contains(line, "100%") {
		t.Errorf("status line %q", line)
	}
	press(m, "e")
	m.msg = ""
	if line := ansi.Strip(m.statusLine()); !strings.Contains(line, "EDIT") || !strings.Contains(line, "esc view · ctrl+s save · ctrl+f find · ctrl+g vim") || !strings.Contains(line, "1:1") {
		t.Errorf("status line %q", line)
	}
	typeText(m, "a")
	if line := ansi.Strip(m.statusLine()); !strings.Contains(line, "[+]") {
		t.Errorf("status line %q", line)
	}
}

func TestImageRows(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 16, 32))
	for x := 0; x < 16; x++ {
		for y := 0; y < 32; y++ {
			img.Set(x, y, color.RGBA{R: 200, A: 255})
		}
	}
	f, _ := os.Create(filepath.Join(dir, "p.png"))
	png.Encode(f, img)
	f.Close()
	md := filepath.Join(dir, "a.md")
	abs := strings.ReplaceAll(filepath.Join(dir, "p.png"), " ", "%20")
	os.WriteFile(md, []byte("before\n\n![pic]("+abs+")\n\nafter ![x](https://e.com/x.png)\n"), 0o644)
	m := testModelSize(t, md, 60, 20)
	m.opts.Images = kitty.NewManager(8, 16) // after the helper, which drops the commands
	_, load := m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if !strings.Contains(screenText(m), "📷 pic") {
		t.Errorf("a loading image shows the alt text:\n%s", screenText(m))
	}
	if !strings.Contains(screenText(m), "📷 x") {
		t.Error("a remote image shows the alt text")
	}
	if load == nil {
		t.Fatal("no load command")
	}
	_, cmd := m.Update(load())
	if cmd == nil {
		t.Fatal("no place command")
	}
	n := 0
	for _, r := range m.rows {
		if r.Img != nil {
			n++
		}
	}
	if n != 2 || len(m.placed) != 2 {
		t.Fatalf("image rows %d, placed %d", n, len(m.placed))
	}
	if strings.Contains(screenText(m), "📷 pic") {
		t.Error("the image line still shows the alt text")
	}
	if !strings.ContainsRune(screenText(m), '\U0010EEEE') {
		t.Error("no placeholder cells")
	}
	if m.Cleanup() == "" {
		t.Error("no delete sequence")
	}
}

func TestBorderDragSavesWidth(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.md"), []byte("x\n"), 0o644)
	m := testModel(t, dir)
	w := m.treeW()
	m.Update(tea.MouseClickMsg{X: w - 1, Y: 5, Button: tea.MouseLeft})
	if !m.dragBorder {
		t.Fatal("no drag")
	}
	m.Update(tea.MouseMotionMsg{X: 40, Y: 5, Button: tea.MouseLeft})
	if m.treeW() != 41 {
		t.Errorf("width %d", m.treeW())
	}
	_, cmd := m.Update(tea.MouseReleaseMsg{X: 40, Y: 5, Button: tea.MouseLeft})
	if cmd == nil || m.dragBorder {
		t.Error("no save command after the release")
	}
}

// clickAt presses and releases the left button on one cell.
func clickAt(m *Model, x, y int) {
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func TestViewClickOnCheckbox(t *testing.T) {
	p := writeTemp(t, "a.md", "- [ ] one\n", 0o644)
	m := testModel(t, p)
	// The checkbox cell: border, margin, then the marker.
	x, y := m.docRect().x+1+1+1+0, 2 // border, margin, indent; the border, the empty line
	clickAt(m, x, y)
	if got := string(m.doc.buf.Lines[0]); got != "- [x] one" {
		t.Errorf("line %q", got)
	}
}

func TestEmptyPaneHasNoEdit(t *testing.T) {
	m := testModel(t, "")
	m.focus = focusDoc
	press(m, "e", "i")
	if m.mode != modeView {
		t.Fatal("edit mode in a document without a file")
	}
	clickAt(m, 60, 3)
	clickAt(m, 60, 3)
	if m.mode != modeView {
		t.Fatal("double-click opened edit mode")
	}
}

func TestNoSearchPatternMessage(t *testing.T) {
	m := testModel(t, writeTemp(t, "a.md", "x\n", 0o644))
	press(m, "n")
	if m.msg != "no previous regular expression" {
		t.Errorf("message %q", m.msg)
	}
}

func TestDoubleClickOnCheckbox(t *testing.T) {
	p := writeTemp(t, "a.md", "- [ ] one\n- [ ] two\n", 0o644)
	m := testModel(t, p)
	click := func(y int) { clickAt(m, m.docRect().x+3, y+1) } // y+1: the empty line
	click(1)
	click(1)
	if got := m.doc.buf.Text(); got != "- [ ] one\n- [ ] two" || m.doc.buf.Dirty() {
		t.Errorf("text %q dirty %v", got, m.doc.buf.Dirty())
	}
	if m.mode != modeEdit || m.doc.buf.Row != 0 {
		t.Errorf("mode %v row %d", m.mode, m.doc.buf.Row)
	}
	if m.doc.buf.UndoDepth() != 0 || m.doc.buf.RedoDepth() != 0 {
		t.Error("the revert must leave no undo or redo step")
	}
	press(m, "esc")
	// With a change before: only the toggle of the double-click goes back.
	click(2)
	time.Sleep(2 * time.Millisecond)
	m.lastClick = clickInfo{}
	click(1)
	click(1)
	if got := m.doc.buf.Text(); got != "- [ ] one\n- [x] two" || !m.doc.buf.Dirty() {
		t.Errorf("text %q dirty %v", got, m.doc.buf.Dirty())
	}
	if m.mode != modeEdit {
		t.Error("no edit mode")
	}
}

func TestDoubleClickOnLink(t *testing.T) {
	m := testModel(t, "")
	m.nb.Repo.Mu.Lock()
	nb, _ := m.nb.Repo.CreateFolder("", "x")
	b, _ := m.nb.Repo.CreateNote(nb.ID(), "b", "text")
	a, _ := m.nb.Repo.CreateNote(nb.ID(), "a", "")
	m.nb.Repo.Mu.Unlock()
	m.refreshTree()
	m.setDoc(&doc{noteID: a.ID(), buf: buffer.New("[go](:/" + b.ID() + ")")})
	m.focus = focusDoc
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 24})
	x := m.docRect().x + 3
	clickAt(m, x, 2)
	clickAt(m, x, 2)
	if m.doc.noteID != b.ID() || m.mode != modeView {
		t.Errorf("doc %q mode %v", m.doc.noteID, m.mode)
	}
}

func TestVimMouseDrag(t *testing.T) {
	p := writeTemp(t, "a.md", "abcdef\n", 0o644)
	fv := &fakeVim{normal: true}
	m := testModel(t, p)
	m.opts.NewVim = func(int) keymap.Keymap { return fv }
	press(m, "ctrl+g", "e")
	dx := m.docRect().x
	m.Update(tea.MouseClickMsg{X: dx + 4, Y: 2, Button: tea.MouseLeft})
	if fv.visualOn || m.doc.buf.SelOn {
		t.Fatal("a click must not select")
	}
	m.Update(tea.MouseMotionMsg{X: dx + 7, Y: 2, Button: tea.MouseLeft})
	if !fv.visualOn || fv.visual != [2]int{0, m.doc.buf.SelCol} || m.doc.buf.SelCol == m.doc.buf.Col {
		t.Fatalf("visual %v on %v, anchor %d cursor %d", fv.visual, fv.visualOn, m.doc.buf.SelCol, m.doc.buf.Col)
	}
	m.Update(tea.MouseReleaseMsg{X: dx + 7, Y: 2, Button: tea.MouseLeft})
	m.Update(tea.MouseClickMsg{X: dx + 5, Y: 2, Button: tea.MouseLeft})
	if fv.visualOn {
		t.Error("a click must leave visual mode")
	}
}

// onScreen reports whether a text row of a source line is on the screen.
func onScreen(m *Model, line int) bool {
	for _, r := range m.rows {
		if r.Line == line && r.Img == nil {
			return true
		}
	}
	return false
}

// In view mode, tab and shift+tab move the focus to the sidebar, and show it if it is
// hidden. ] and [ select the checkboxes and the links.
func TestViewTabFocusesSidebar(t *testing.T) {
	m := testModel(t, writeTemp(t, "a.md", "- [ ] one\n", 0o644))
	press(m, "tab")
	if !m.showTree || m.focus != focusTree {
		t.Fatalf("tab: show %v focus %v", m.showTree, m.focus)
	}
	press(m, "tab") // in the sidebar, tab goes back to the document
	press(m, "shift+tab")
	if m.focus != focusTree {
		t.Error("shift+tab did not focus the sidebar")
	}
	press(m, "tab", "]")
	if _, ok := m.selectedItem(); !ok || m.focus != focusDoc {
		t.Error("] did not select the checkbox")
	}
	if !strings.Contains(screenText(m), "] links") || !strings.Contains(screenText(m), "tab tree") {
		t.Errorf("hints:\n%s", screenText(m))
	}
}

func TestToggleTree(t *testing.T) {
	m := testModel(t, "")
	press(m, "ctrl+`")
	if m.showTree || m.focus != focusDoc {
		t.Fatalf("hide: show %v focus %v", m.showTree, m.focus)
	}
	if r := m.docRect(); r.x != 0 {
		t.Fatalf("the note pane starts at %d", r.x)
	}
	press(m, "ctrl+e")
	if !m.showTree || m.focus != focusTree {
		t.Fatal("ctrl+e must show the tree")
	}
}
