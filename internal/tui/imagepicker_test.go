package tui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/biomassa/pasaran/internal/keymap"
	"github.com/biomassa/pasaran/internal/keymap/vim"
	"github.com/biomassa/pasaran/internal/kitty"
)

// pickerFixture makes a directory with a document, images, directories, and hidden entries.
func pickerFixture(t *testing.T) (dir, md string) {
	t.Helper()
	dir = t.TempDir()
	for _, d := range []string{"Zeta", "alpha", ".hid", "sub dir"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"b.jpg", "A.GIF", "My Pic.PNG", ".h.png", "c.webp", "n.txt", "d.jpeg"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o644)
	}
	md = filepath.Join(dir, "doc.md")
	os.WriteFile(md, []byte("one\ntwo\nthree"), 0o644)
	return dir, md
}

// openPicker opens the ctrl+p picker in dir, in edit mode.
func openPicker(m *Model, dir string, keys ...string) {
	m.attachDir = dir
	press(m, keys...)
}

func pickerNames(m *Model) []string {
	var out []string
	for _, e := range m.img.rows() {
		out = append(out, e.name)
	}
	return out
}

func equal(a, b []string) bool { return strings.Join(a, "|") == strings.Join(b, "|") }

func TestPickerListing(t *testing.T) {
	dir, md := pickerFixture(t)
	m := testModel(t, md)
	openPicker(m, dir, "e", "ctrl+p")
	if m.img == nil {
		t.Fatal("picker not open")
	}
	want := []string{"../", "alpha", "sub dir", "Zeta", "A.GIF", "b.jpg", "c.webp", "d.jpeg", "My Pic.PNG"}
	if got := pickerNames(m); !equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
	s := screenText(m)
	for _, w := range []string{"Insert file", "↑/↓ move · → open · ← up · type to filter · enter insert · esc cancel"} {
		if !strings.Contains(s, w) {
			t.Errorf("screen lacks %q", w)
		}
	}
	// Filter: case-insensitive substring; the parent row stays first.
	typeText(m, "PIC")
	if got := pickerNames(m); !equal(got, []string{"../", "My Pic.PNG"}) {
		t.Errorf("filtered %v", got)
	}
	press(m, "backspace")
	if string(m.img.filter) != "PI" {
		t.Errorf("filter %q", string(m.img.filter))
	}
	// Entering a directory resets the filter.
	press(m, "backspace", "backspace")
	typeText(m, "zet")
	press(m, "enter")
	if filepath.Base(m.img.dir) != "Zeta" || len(m.img.filter) != 0 {
		t.Errorf("dir %q filter %q", m.img.dir, string(m.img.filter))
	}
	press(m, "left")
	if filepath.Base(m.img.dir) == "Zeta" || m.img.selected().name != "Zeta" {
		t.Errorf("left: dir %q cursor %q", m.img.dir, m.img.selected().name)
	}
	press(m, "esc")
	if m.img != nil {
		t.Error("esc did not close")
	}
}

func TestPickerInsertAndUndo(t *testing.T) {
	dir, md := pickerFixture(t)
	m := testModel(t, md)
	openPicker(m, dir, "e", "down", "ctrl+p") // cursor on line 2
	typeText(m, "my")
	press(m, "enter")
	if m.img != nil {
		t.Fatal("picker still open")
	}
	b := m.doc.buf
	if line := string(b.Lines[2]); !strings.HasPrefix(line, "![My Pic.PNG](:/") || m.msg != "attached My Pic.PNG" {
		t.Errorf("line %q status %q", line, m.msg)
	}
	if b.Row != 1 || m.mode != modeEdit || !b.Dirty() || m.attachDir != dir {
		t.Errorf("row %d mode %v dirty %v", b.Row, m.mode, b.Dirty())
	}
	press(m, "ctrl+z")
	if b.Text() != "one\ntwo\nthree" {
		t.Errorf("undo: %q", b.Text())
	}
	press(m, "ctrl+z")
	if b.Text() != "one\ntwo\nthree" {
		t.Errorf("second undo changed text: %q", b.Text())
	}
}

func TestPickerVimUndo(t *testing.T) {
	dir, md := pickerFixture(t)
	for _, insert := range []bool{false, true} {
		m := newVimModel(t, md)
		press(m, "e")
		if insert {
			press(m, "A")
		}
		openPicker(m, dir, "ctrl+p")
		if m.img == nil {
			t.Fatal("picker not open")
		}
		for i := 0; i < 8; i++ { // down to the last file
			press(m, "down")
		}
		press(m, "enter")
		b := m.doc.buf
		if !strings.HasPrefix(string(b.Lines[1]), "![My Pic.PNG](:/") || b.Row != 0 {
			t.Errorf("insert=%v lines %q row %d", insert, b.Text(), b.Row)
		}
		if got := m.km.ModeLabel(); (got == "INSERT") != insert {
			t.Errorf("mode %s", got)
		}
		if insert {
			press(m, "esc")
		}
		press(m, "u")
		if b.Text() != "one\ntwo\nthree" {
			t.Errorf("insert=%v after u: %q", insert, b.Text())
		}
		press(m, "u")
		if b.Text() != "one\ntwo\nthree" {
			t.Errorf("insert=%v second u: %q", insert, b.Text())
		}
	}
}

func newVimModel(t *testing.T, path string) *Model {
	t.Helper()
	return testModelOpts(t, path, 140, 24, func(o *Options) {
		o.Vim = true
		o.NewVim = func(tw int) keymap.Keymap { return vim.New(tw) }
	})
}

func TestPickerMouse(t *testing.T) {
	dir, md := pickerFixture(t)
	m := testModel(t, md)
	openPicker(m, dir, "e", "ctrl+p")
	r := m.pickerRect()
	if r.w != 140*8/10 || r.h != 24*8/10 {
		t.Errorf("rect %+v", r)
	}
	// Click outside does nothing.
	m.Update(tea.MouseClickMsg{X: 0, Y: 0, Button: tea.MouseLeft})
	if m.img == nil || m.img.cur != 0 {
		t.Error("outside click changed the picker")
	}
	row3 := func() (int, int) { return r.x + 3, r.y + 2 + 3 }
	x, y := row3()
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	if m.img.cur != 3 {
		t.Errorf("click cursor %d", m.img.cur)
	}
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}) // double-click on "Zeta"
	if filepath.Base(m.img.dir) != "Zeta" {
		t.Errorf("double-click dir %q", m.img.dir)
	}
	m.Update(tea.MouseWheelMsg{X: x, Y: y, Button: tea.MouseWheelDown})
	if m.img.off != 0 { // a short list does not scroll
		t.Errorf("off %d", m.img.off)
	}
}

func TestPickerPreviewInfo(t *testing.T) {
	dir, md := pickerFixture(t)
	f, _ := os.Create(filepath.Join(dir, "real.png"))
	png.Encode(f, image.NewRGBA(image.Rect(0, 0, 640, 480)))
	f.Close()
	m := testModel(t, md)
	openPicker(m, dir, "e", "ctrl+p")
	typeText(m, "real")
	s := screenText(m)
	if !strings.Contains(s, "640 × 480") || !strings.Contains(s, " B") && !strings.Contains(s, "KB") {
		t.Errorf("no info:\n%s", s)
	}
	if got := formatSize(12595); got != "12.3 KB" {
		t.Errorf("size %q", got)
	}
}

func TestPickerPreviewImage(t *testing.T) {
	dir, md := pickerFixture(t)
	f, _ := os.Create(filepath.Join(dir, "real.png"))
	png.Encode(f, image.NewRGBA(image.Rect(0, 0, 80, 64)))
	f.Close()
	m := testModelOpts(t, md, 140, 24, func(o *Options) { o.Images = kitty.NewManager(8, 16) })
	if msg := m.opts.Images.Load(filepath.Join(dir, "real.png"))(); msg.(kitty.LoadedMsg).Err != nil {
		t.Fatal(msg)
	}
	openPicker(m, dir, "e", "ctrl+p")
	typeText(m, "real")
	if m.img.prev.id == 0 {
		t.Fatal("no preview image")
	}
	if cols := m.img.prev.cols; cols != 10 { // 80 px / 8 px cells: not scaled up
		t.Errorf("cols %d", cols)
	}
	if !strings.ContainsRune(screenText(m), '\U0010EEEE') {
		t.Error("no placeholder cells")
	}
}

// TestPickerVimMarks checks that the line of the image inserter moves the vim marks, and that
// the vim hooks leave the buffer with the vim keymap.
func TestPickerVimMarks(t *testing.T) {
	dir, md := pickerFixture(t)
	m := newVimModel(t, md)
	openPicker(m, dir, "e", "j", "m", "a", "k", "ctrl+p")
	if m.img == nil {
		t.Fatal("picker not open")
	}
	for i := 0; i < 8; i++ {
		press(m, "down")
	}
	press(m, "enter")
	b := m.doc.buf
	if b.OnShift == nil {
		t.Error("the hook is not in the buffer during the vim session")
	}
	press(m, "G", "'", "a")
	if b.Row != 2 || string(b.Lines[2]) != "two" {
		t.Errorf("mark a: row %d in %q", b.Row, b.Text())
	}
	press(m, "ctrl+g") // conventional flavor
	if b.OnShift != nil || b.OnSnap != nil || b.OnRestore != nil {
		t.Error("the vim hooks stay in the buffer after the flavor switch")
	}
	press(m, "ctrl+g") // vim again
	press(m, "x")
	if b.OnShift == nil {
		t.Error("the hook is not back after the switch to vim")
	}
	press(m, "esc") // view mode
	if b.OnShift != nil {
		t.Error("the hook stays in the buffer in view mode")
	}
}

// TestVimHookLeavesOldDoc checks that a new document in edit mode takes the vim hooks from
// the buffer of the old document.
func TestVimHookLeavesOldDoc(t *testing.T) {
	_, md := pickerFixture(t)
	m := newVimModel(t, md)
	press(m, "e", "x")
	old := m.doc.buf
	if old.OnShift == nil {
		t.Fatal("no hook in edit mode")
	}
	m.setDoc(blankDoc())
	if old.OnShift != nil || old.OnSnap != nil || old.OnRestore != nil {
		t.Error("the old buffer keeps the vim hooks")
	}
}

func TestImagePathAbsoluteOnly(t *testing.T) {
	for ref, want := range map[string]string{
		"/x/y%20z.png": "/x/y z.png",
		"plain.png":    "",
		"https://a/b":  "",
	} {
		got, ok := imagePath(ref)
		if ok != (want != "") || got != want {
			t.Errorf("imagePath(%q) = %q, %v; want %q", ref, got, ok, want)
		}
	}
}
